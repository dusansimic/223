// Command 223 is the WhatsApp group scheduler server.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"
	"golang.org/x/term"

	"github.com/dusansimic/223/backend/internal/auth"
	"github.com/dusansimic/223/backend/internal/config"
	"github.com/dusansimic/223/backend/internal/db"
	"github.com/dusansimic/223/backend/internal/db/sqlc"
	"github.com/dusansimic/223/backend/internal/gen/s223/v1/s223v1connect"
	"github.com/dusansimic/223/backend/internal/metrics"
	"github.com/dusansimic/223/backend/internal/planner"
	"github.com/dusansimic/223/backend/internal/rpc"
	"github.com/dusansimic/223/backend/internal/sender"
	"github.com/dusansimic/223/backend/internal/wa"
	"github.com/dusansimic/223/backend/internal/web"
)

// Set via -ldflags at build time.
var (
	version = "dev"
	commit  = "unknown"
)

var usernameRE = regexp.MustCompile(`^[a-z0-9_.-]{3,64}$`)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	log := newLogger()
	var err error
	switch os.Args[1] {
	case "serve":
		err = serve(log)
	case "healthcheck":
		err = healthcheck()
	case "migrate":
		err = migrate(log, os.Args[2:])
	case "user":
		err = userCmd(os.Args[2:])
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		log.Error().Err(err).Msg("fatal")
		os.Exit(1)
	}
}

func usage() { fmt.Fprintln(os.Stderr, "usage: 223 serve|healthcheck|migrate|user create|user unlock") }

func newLogger() zerolog.Logger {
	if os.Getenv("LOG_FORMAT") == "text" {
		return zerolog.New(zerolog.ConsoleWriter{Out: os.Stderr, TimeFormat: time.RFC3339}).With().Timestamp().Logger()
	}
	return zerolog.New(os.Stderr).With().Timestamp().Logger()
}

func serve(log zerolog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if cfg.DatabaseURL == "" {
		return errors.New("DATABASE_URL is required")
	}
	trust, err := auth.ParseTrustedProxies(cfg.TrustedProxies)
	if err != nil {
		return fmt.Errorf("TRUSTED_PROXIES: %w", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := runMigrations(ctx, cfg.DatabaseURL, "up"); err != nil {
		return err
	}
	pool, err := db.OpenPool(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	// Single-instance guard: hold a session-level advisory lock on a dedicated
	// connection for the process lifetime (released when the connection closes).
	lockConn, err := acquireInstanceLock(ctx, pool)
	if err != nil {
		return err
	}
	defer func() { _ = lockConn.Close(context.Background()) }()

	// Separate database/sql handle for the whatsmeow store.
	sqlDB, err := db.OpenSQL(cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer func() { _ = sqlDB.Close() }()

	q := sqlc.New(pool)
	m := metrics.New(metrics.BuildInfo{Version: version, Commit: commit})
	m.RegisterDBCollector(pool, q, 15*time.Second, log)

	store := auth.NewStore(q, cfg.CookieSecure)
	authInterceptor := auth.NewInterceptor(store, cfg.PublicOrigin)
	validation, err := rpc.ValidationInterceptor()
	if err != nil {
		return err
	}
	authSvc := rpc.NewAuthService(q, store, m.Auth, rpc.AuthOptions{})

	// Background components run under bg; HTTP stops first, then bg, then the WA manager.
	bg, cancelBg := context.WithCancel(ctx)
	defer cancelBg()

	manager, err := wa.New(bg, sqlDB, pool, q, m.WA, log)
	if err != nil {
		return err
	}
	m.RegisterWACollector(manager)

	var textSender sender.TextSender = manager
	if cfg.FakeSend {
		log.Warn().Msg("S223_FAKE_SEND is enabled: messages are logged, not sent")
		textSender = sender.NewFake(log)
	}
	snd := sender.New(pool, q, textSender, m.Sender, sender.Options{
		GapMin: cfg.SendGapMin, GapMax: cfg.SendGapMax, MaxAttempts: cfg.MaxAttempts, AllAccounts: cfg.FakeSend,
	}, log)
	manager.OnStatusChange(snd.SetAccountStatus)
	plan := planner.New(pool, q, m.Planner, planner.Options{
		MissedGrace:         cfg.MissedGrace,
		NewMessageID:        manager.NewMessageID,
		OnDeliveriesCreated: snd.Kick,
		Deliveries:          m.Sender,
	}, log)

	// Interceptor order (outermost first): metrics, validation, auth.
	server := connect.NewServer(m.Interceptor(), validation, authInterceptor.ServerInterceptor())
	s223v1connect.RegisterAuthServiceHandler(server, authSvc)
	s223v1connect.RegisterAdminServiceHandler(server, rpc.NewAdminService(q))
	s223v1connect.RegisterWhatsAppServiceHandler(server, rpc.NewWhatsAppService(q, manager))
	s223v1connect.RegisterGroupServiceHandler(server, rpc.NewGroupService(q))
	s223v1connect.RegisterMessageServiceHandler(server, rpc.NewMessageService(pool, q, manager, plan, snd))
	s223v1connect.RegisterDeliveryServiceHandler(server, rpc.NewDeliveryService(q, manager, snd))

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		pctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := pool.Ping(pctx); err != nil {
			http.Error(w, "database unavailable", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	connecthttp.Mount(mux, server, connecthttp.WithRequireConnectProtocolHeader())
	mux.Handle("/", web.Handler(web.Dist())) // SPA fallback; the API patterns above are more specific

	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	protocols.SetUnencryptedHTTP2(true)
	srv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           auth.ClientInfoMiddleware(trust, mux),
		ReadHeaderTimeout: 10 * time.Second,
		Protocols:         protocols,
	}

	// Connect the linked accounts, then seed the sender with their statuses.
	if err := manager.Start(bg); err != nil {
		return err
	}
	for id, status := range manager.AccountStatuses() {
		snd.SetAccountStatus(id, status)
	}

	var wg, workers sync.WaitGroup // workers: planner and sender, stopped before the WA manager
	errc := make(chan error, 2)
	wg.Go(func() { authSvc.Run(bg) })
	wg.Go(func() { store.RunCleanup(bg, time.Hour, log) })
	workers.Go(func() { plan.Run(bg) })
	workers.Go(func() {
		if err := snd.Run(bg); err != nil {
			log.Error().Err(err).Msg("sender stopped")
		}
	})
	// The metrics server outlives the other components so shutdown stays observable.
	mctx, cancelMetrics := context.WithCancel(context.Background())
	defer cancelMetrics()
	wg.Go(func() {
		if err := m.Serve(mctx, cfg.MetricsAddr, log); err != nil {
			errc <- fmt.Errorf("metrics server: %w", err)
		}
	})
	go func() { errc <- srv.ListenAndServe() }()
	log.Info().Str("addr", cfg.ListenAddr).Msg("listening")

	var runErr error
	select {
	case runErr = <-errc:
	case <-ctx.Done():
	}
	log.Info().Msg("shutting down")
	sctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := srv.Shutdown(sctx); err != nil && !errors.Is(err, http.ErrServerClosed) && runErr == nil {
		runErr = err
	}
	cancelBg()
	workers.Wait()
	manager.Close()
	cancelMetrics()
	wg.Wait()
	if errors.Is(runErr, http.ErrServerClosed) {
		runErr = nil
	}
	return runErr
}

// acquireInstanceLock takes the process-wide advisory lock on a connection
// detached from the pool. The caller closes the returned connection on exit.
func acquireInstanceLock(ctx context.Context, pool *pgxpool.Pool) (*pgx.Conn, error) {
	pc, err := pool.Acquire(ctx)
	if err != nil {
		return nil, fmt.Errorf("acquire lock connection: %w", err)
	}
	conn := pc.Hijack()
	var ok bool
	if err := conn.QueryRow(ctx, "SELECT pg_try_advisory_lock(hashtext('223'))").Scan(&ok); err != nil {
		_ = conn.Close(context.Background())
		return nil, fmt.Errorf("advisory lock: %w", err)
	}
	if !ok {
		_ = conn.Close(context.Background())
		return nil, errors.New("another 223 instance is already running against this database")
	}
	return conn, nil
}

const userUsage = "usage: 223 user create --username X [--admin]  (password from stdin)\n       223 user unlock --username X"

func userCmd(args []string) error {
	if len(args) == 0 {
		return errors.New(userUsage)
	}
	switch args[0] {
	case "create":
		return userCreate(args[1:])
	case "unlock":
		return userUnlock(args[1:])
	default:
		return errors.New(userUsage)
	}
}

func userCreate(args []string) error {
	fs := flag.NewFlagSet("user create", flag.ContinueOnError)
	username := fs.String("username", "", "username (lowercase letters, digits, _ . -)")
	admin := fs.Bool("admin", false, "create an administrator")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if !usernameRE.MatchString(*username) {
		return errors.New("--username must be 3-64 characters of a-z 0-9 _ . -")
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if cfg.DatabaseURL == "" {
		return errors.New("DATABASE_URL is required")
	}
	password, err := readPassword()
	if err != nil {
		return err
	}
	if len(password) < auth.MinPasswordLength {
		return fmt.Errorf("password must be at least %d characters", auth.MinPasswordLength)
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return err
	}
	ctx := context.Background()
	pool, err := db.OpenPool(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	u, err := sqlc.New(pool).CreateUser(ctx, sqlc.CreateUserParams{Username: *username, PasswordHash: hash, IsAdmin: *admin})
	if err != nil {
		return fmt.Errorf("create user: %w", err)
	}
	fmt.Printf("created user %q (id %d, admin=%t)\n", u.Username, u.ID, u.IsAdmin)
	return nil
}

func userUnlock(args []string) error {
	fs := flag.NewFlagSet("user unlock", flag.ContinueOnError)
	username := fs.String("username", "", "username to unlock")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *username == "" {
		return errors.New("--username is required")
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if cfg.DatabaseURL == "" {
		return errors.New("DATABASE_URL is required")
	}
	ctx := context.Background()
	pool, err := db.OpenPool(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	msg, err := unlockUser(ctx, sqlc.New(pool), *username)
	if err != nil {
		return err
	}
	fmt.Println(msg)
	return nil
}

// unlockUser clears the lock and any backoff of a user and returns the message to print.
func unlockUser(ctx context.Context, q *sqlc.Queries, username string) (string, error) {
	u, err := q.UnlockUserByUsername(ctx, strings.ToLower(strings.TrimSpace(username)))
	if errors.Is(err, pgx.ErrNoRows) {
		return "", fmt.Errorf("user %q not found", username)
	}
	if err != nil {
		return "", fmt.Errorf("unlock user: %w", err)
	}
	return fmt.Sprintf("unlocked user %q (id %d)", u.Username, u.ID), nil
}

func readPassword() (string, error) {
	fd := int(os.Stdin.Fd()) //nolint:gosec // file descriptors are small
	if term.IsTerminal(fd) {
		fmt.Fprint(os.Stderr, "Password: ")
		p1, err := term.ReadPassword(fd)
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return "", err
		}
		fmt.Fprint(os.Stderr, "Repeat password: ")
		p2, err := term.ReadPassword(fd)
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return "", err
		}
		if string(p1) != string(p2) {
			return "", errors.New("passwords do not match")
		}
		return string(p1), nil
	}
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && (!errors.Is(err, io.EOF) || line == "") {
		return "", fmt.Errorf("read password from stdin: %w", err)
	}
	return strings.TrimRight(line, "\r\n"), nil
}

func healthcheck() error {
	c := http.Client{Timeout: 3 * time.Second}
	_, port, err := net.SplitHostPort(os.Getenv("LISTEN_ADDR"))
	if err != nil || port == "" {
		port = "8080"
	}
	resp, err := c.Get("http://127.0.0.1:" + port + "/healthz")
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("healthz status %d", resp.StatusCode)
	}
	return nil
}

func migrate(log zerolog.Logger, args []string) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if cfg.DatabaseURL == "" {
		return errors.New("DATABASE_URL is required")
	}
	cmd := "up"
	if len(args) > 0 {
		cmd = args[0]
	}
	log.Info().Str("command", cmd).Msg("migrate")
	return runMigrations(context.Background(), cfg.DatabaseURL, cmd)
}

func runMigrations(ctx context.Context, url, cmd string) error {
	sqlDB, err := db.OpenSQL(url)
	if err != nil {
		return err
	}
	defer func() { _ = sqlDB.Close() }()
	switch cmd {
	case "up":
		return db.Migrate(ctx, sqlDB)
	case "down":
		return db.MigrateDown(ctx, sqlDB)
	case "status":
		st, err := db.MigrationStatus(ctx, sqlDB)
		if err != nil {
			return err
		}
		for _, s := range st {
			fmt.Printf("%05d %-12s %s\n", s.Source.Version, s.State, filepath.Base(s.Source.Path))
		}
		return nil
	default:
		return fmt.Errorf("unknown migrate command %q (want up|down|status)", cmd)
	}
}
