package rpc_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strconv"
	"testing"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/dusansimic/223/backend/internal/auth"
	"github.com/dusansimic/223/backend/internal/db"
	"github.com/dusansimic/223/backend/internal/db/sqlc"
	wv1 "github.com/dusansimic/223/backend/internal/gen/s223/v1"
	"github.com/dusansimic/223/backend/internal/gen/s223/v1/s223v1connect"
	"github.com/dusansimic/223/backend/internal/metrics"
	"github.com/dusansimic/223/backend/internal/rpc"
)

const testPassword = "correct horse battery"

type env struct {
	pool *pgxpool.Pool
	q    *sqlc.Queries
	m    *metrics.Metrics
	url  string
	ts   *httptest.Server
}

type originRT struct{ origin string }

func (o originRT) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Origin", o.origin)
	return http.DefaultTransport.RoundTrip(r)
}

func setup(t *testing.T, publicOrigin string) *env {
	t.Helper()
	return setupWith(t, publicOrigin, rpc.AuthOptions{})
}

func setupWith(t *testing.T, publicOrigin string, opts rpc.AuthOptions) *env {
	t.Helper()
	if testing.Short() {
		t.Skip("integration test (needs docker)")
	}
	ctx := context.Background()
	ctr, err := tcpostgres.Run(ctx, "postgres:18",
		tcpostgres.WithDatabase("s223"), tcpostgres.WithUsername("s223"), tcpostgres.WithPassword("s223"),
		tcpostgres.BasicWaitStrategies())
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)
	url, err := ctr.ConnectionString(ctx, "sslmode=disable")
	require.NoError(t, err)
	sqlDB, err := db.OpenSQL(url)
	require.NoError(t, err)
	require.NoError(t, db.Migrate(ctx, sqlDB))
	require.NoError(t, sqlDB.Close())
	pool, err := db.OpenPool(ctx, url)
	require.NoError(t, err)
	t.Cleanup(pool.Close)

	q := sqlc.New(pool)
	m := metrics.New(metrics.BuildInfo{})
	store := auth.NewStore(q, false)
	val, err := rpc.ValidationInterceptor()
	require.NoError(t, err)
	server := connect.NewServer(m.Interceptor(), val, auth.NewInterceptor(store, publicOrigin).ServerInterceptor())
	s223v1connect.RegisterAuthServiceHandler(server, rpc.NewAuthService(q, store, m.Auth, opts))
	s223v1connect.RegisterAdminServiceHandler(server, rpc.NewAdminService(q))
	mux := http.NewServeMux()
	connecthttp.Mount(mux, server, connecthttp.WithRequireConnectProtocolHeader())
	trust, err := auth.ParseTrustedProxies(nil)
	require.NoError(t, err)
	ts := httptest.NewServer(auth.ClientInfoMiddleware(trust, mux))
	t.Cleanup(ts.Close)
	return &env{pool: pool, q: q, m: m, url: ts.URL, ts: ts}
}

func (e *env) addUser(t *testing.T, name string, admin bool) sqlc.User {
	t.Helper()
	h, err := auth.HashPassword(testPassword)
	require.NoError(t, err)
	u, err := e.q.CreateUser(context.Background(), sqlc.CreateUserParams{Username: name, PasswordHash: h, IsAdmin: admin})
	require.NoError(t, err)
	return u
}

func (e *env) httpClient(t *testing.T, rt http.RoundTripper) *http.Client {
	jar, err := cookiejar.New(nil)
	require.NoError(t, err)
	return &http.Client{Jar: jar, Transport: rt}
}

func (e *env) clients(hc *http.Client) (s223v1connect.AuthServiceClient, s223v1connect.AdminServiceClient) {
	c := connect.NewClient(connecthttp.NewTransport(hc, e.url))
	return s223v1connect.NewAuthServiceClient(c), s223v1connect.NewAdminServiceClient(c)
}

func login(t *testing.T, ac s223v1connect.AuthServiceClient, name string) {
	t.Helper()
	res, err := ac.Login(context.Background(), &wv1.LoginRequest{Username: name, Password: testPassword})
	require.NoError(t, err)
	require.Equal(t, name, res.GetUser().GetUsername())
}

func TestAuthFlow(t *testing.T) {
	e := setup(t, "")
	ctx := context.Background()
	e.addUser(t, "alice", false)
	e.addUser(t, "root", true)
	ac, adm := e.clients(e.httpClient(t, nil))

	// Unauthenticated.
	_, err := ac.Me(ctx, &wv1.MeRequest{})
	require.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))

	// Login sets cookie; Me works.
	login(t, ac, "alice")
	me, err := ac.Me(ctx, &wv1.MeRequest{})
	require.NoError(t, err)
	require.Equal(t, "alice", me.GetUser().GetUsername())
	require.Equal(t, 1.0, testutil.ToFloat64(e.m.Auth.Logins.WithLabelValues(metrics.LoginSuccess)))

	// Non-admin on AdminService.
	_, err = adm.ListUsers(ctx, &wv1.ListUsersRequest{})
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))

	// Validation.
	_, err = ac.UpdateSettings(ctx, &wv1.UpdateSettingsRequest{Timezone: ""})
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	_, err = ac.UpdateSettings(ctx, &wv1.UpdateSettingsRequest{Timezone: "Mars/Olympus"})
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	up, err := ac.UpdateSettings(ctx, &wv1.UpdateSettingsRequest{Timezone: "Europe/Berlin"})
	require.NoError(t, err)
	require.Equal(t, "Europe/Berlin", up.GetUser().GetTimezone())

	// Sessions list/revoke.
	ls, err := ac.ListMySessions(ctx, &wv1.ListMySessionsRequest{})
	require.NoError(t, err)
	require.Len(t, ls.GetSessions(), 1)
	require.True(t, ls.GetSessions()[0].GetCurrent())
	_, err = ac.RevokeMySession(ctx, &wv1.RevokeMySessionRequest{Id: "00000000000000000000000000000000"})
	require.Equal(t, connect.CodeNotFound, connect.CodeOf(err))

	// Revoked session -> Unauthenticated.
	prefix, ok := auth.ParsePublicID(ls.GetSessions()[0].GetId())
	require.True(t, ok)
	n, err := e.q.DeleteSessionByPrefix(ctx, prefix)
	require.NoError(t, err)
	require.EqualValues(t, 1, n)
	_, err = ac.Me(ctx, &wv1.MeRequest{})
	require.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))

	// Logout.
	login(t, ac, "alice")
	_, err = ac.Logout(ctx, &wv1.LogoutRequest{})
	require.NoError(t, err)
	_, err = ac.Me(ctx, &wv1.MeRequest{})
	require.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))

	// Admin flows.
	aac, aadm := e.clients(e.httpClient(t, nil))
	login(t, aac, "root")
	users, err := aadm.ListUsers(ctx, &wv1.ListUsersRequest{})
	require.NoError(t, err)
	require.Len(t, users.GetUsers(), 2)
	require.Equal(t, wv1.AccountStatus_ACCOUNT_STATUS_UNLINKED, users.GetUsers()[0].GetWaStatus())
	cu, err := aadm.CreateUser(ctx, &wv1.CreateUserRequest{Username: "carol", Password: testPassword})
	require.NoError(t, err)
	_, err = aadm.CreateUser(ctx, &wv1.CreateUserRequest{Username: "carol", Password: testPassword})
	require.Equal(t, connect.CodeAlreadyExists, connect.CodeOf(err))
	_, err = aadm.CreateUser(ctx, &wv1.CreateUserRequest{Username: "Bad Name", Password: testPassword})
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	_, err = aadm.SetUserDisabled(ctx, &wv1.SetUserDisabledRequest{UserId: "999999", Disabled: true})
	require.Equal(t, connect.CodeNotFound, connect.CodeOf(err))

	// Disabling kills sessions and blocks login.
	cac, _ := e.clients(e.httpClient(t, nil))
	login(t, cac, "carol")
	_, err = aadm.SetUserDisabled(ctx, &wv1.SetUserDisabledRequest{UserId: cu.GetUser().GetId(), Disabled: true})
	require.NoError(t, err)
	_, err = cac.Me(ctx, &wv1.MeRequest{})
	require.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))
	_, err = cac.Login(ctx, &wv1.LoginRequest{Username: "carol", Password: testPassword})
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	require.Equal(t, 1.0, testutil.ToFloat64(e.m.Auth.Logins.WithLabelValues(metrics.LoginDisabled)))

	// Admin cannot disable self.
	rootMe, err := aac.Me(ctx, &wv1.MeRequest{})
	require.NoError(t, err)
	_, err = aadm.SetUserDisabled(ctx, &wv1.SetUserDisabledRequest{UserId: rootMe.GetUser().GetId(), Disabled: true})
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))

	// Admin revokes another user's session by public ID.
	login(t, ac, "alice")
	sl, err := aadm.ListSessions(ctx, &wv1.ListSessionsRequest{})
	require.NoError(t, err)
	var aliceSession string
	for _, s := range sl.GetSessions() {
		if s.GetUsername() == "alice" {
			aliceSession = s.GetId()
		}
	}
	require.NotEmpty(t, aliceSession)
	_, err = aadm.RevokeSession(ctx, &wv1.RevokeSessionRequest{Id: aliceSession})
	require.NoError(t, err)
	_, err = ac.Me(ctx, &wv1.MeRequest{})
	require.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))
}

func TestChangePasswordRevokesOthers(t *testing.T) {
	e := setup(t, "")
	ctx := context.Background()
	e.addUser(t, "alice", false)
	a1, _ := e.clients(e.httpClient(t, nil))
	a2, _ := e.clients(e.httpClient(t, nil))
	login(t, a1, "alice")
	login(t, a2, "alice")

	_, err := a1.ChangePassword(ctx, &wv1.ChangePasswordRequest{OldPassword: "wrong wrong wrong", NewPassword: "another long password"})
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	_, err = a1.ChangePassword(ctx, &wv1.ChangePasswordRequest{OldPassword: testPassword, NewPassword: "short"})
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	_, err = a1.ChangePassword(ctx, &wv1.ChangePasswordRequest{OldPassword: testPassword, NewPassword: "another long password"})
	require.NoError(t, err)

	_, err = a1.Me(ctx, &wv1.MeRequest{})
	require.NoError(t, err)
	_, err = a2.Me(ctx, &wv1.MeRequest{})
	require.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))
}

func TestOriginCheck(t *testing.T) {
	e := setup(t, "https://223.example")
	ctx := context.Background()
	e.addUser(t, "alice", false)

	bad, _ := e.clients(e.httpClient(t, originRT{"https://evil.example"}))
	_, err := bad.Login(ctx, &wv1.LoginRequest{Username: "alice", Password: testPassword})
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))

	good, _ := e.clients(e.httpClient(t, originRT{"https://223.example"}))
	login(t, good, "alice")
	_, err = good.Me(ctx, &wv1.MeRequest{})
	require.NoError(t, err)

	none, _ := e.clients(e.httpClient(t, nil)) // no Origin header at all
	login(t, none, "alice")
}

func TestLoginRateLimit(t *testing.T) {
	e := setup(t, "")
	ctx := context.Background()
	e.addUser(t, "alice", false)
	ac, _ := e.clients(e.httpClient(t, nil))

	// Unknown usernames hit only the in-memory limiter (no per-user backoff).
	for i := range 5 {
		_, err := ac.Login(ctx, &wv1.LoginRequest{Username: fmt.Sprintf("ghost%d", i), Password: "wrong password"})
		require.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))
	}
	// Even the right password is now throttled.
	_, err := ac.Login(ctx, &wv1.LoginRequest{Username: "alice", Password: testPassword})
	require.Equal(t, connect.CodeResourceExhausted, connect.CodeOf(err))
	require.Equal(t, 5.0, testutil.ToFloat64(e.m.Auth.Logins.WithLabelValues(metrics.LoginBadCredentials)))
	require.Equal(t, 1.0, testutil.ToFloat64(e.m.Auth.Logins.WithLabelValues(metrics.LoginRateLimited)))
}

func TestUnknownUserBadCredentials(t *testing.T) {
	e := setup(t, "")
	ac, _ := e.clients(e.httpClient(t, nil))
	_, err := ac.Login(context.Background(), &wv1.LoginRequest{Username: "ghost", Password: "whatever"})
	require.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))
}

func (e *env) wrongLogin(t *testing.T, ac s223v1connect.AuthServiceClient, name string) connect.Code {
	t.Helper()
	_, err := ac.Login(context.Background(), &wv1.LoginRequest{Username: name, Password: "wrong password"})
	require.Error(t, err)
	return connect.CodeOf(err)
}

func (e *env) endBackoff(t *testing.T, id int64) {
	t.Helper()
	_, err := e.pool.Exec(context.Background(), "UPDATE users SET login_backoff_until = now() - interval '1 second' WHERE id = $1", id)
	require.NoError(t, err)
}

func TestLoginBackoffAndLock(t *testing.T) {
	e := setupWith(t, "", rpc.AuthOptions{FailuresPerMinute: 100})
	ctx := context.Background()
	u := e.addUser(t, "alice", false)
	ac, _ := e.clients(e.httpClient(t, nil))

	require.Equal(t, connect.CodeUnauthenticated, e.wrongLogin(t, ac, "alice"))
	require.Equal(t, connect.CodeUnauthenticated, e.wrongLogin(t, ac, "alice"))
	// The 3rd wrong password starts the backoff.
	_, err := ac.Login(ctx, &wv1.LoginRequest{Username: "alice", Password: "wrong password"})
	require.Equal(t, connect.CodeResourceExhausted, connect.CodeOf(err))
	require.Contains(t, err.Error(), "try again in 60 s")
	// The right password is refused during the backoff.
	_, err = ac.Login(ctx, &wv1.LoginRequest{Username: "alice", Password: testPassword})
	require.Equal(t, connect.CodeResourceExhausted, connect.CodeOf(err))

	e.endBackoff(t, u.ID)
	require.Equal(t, connect.CodeUnauthenticated, e.wrongLogin(t, ac, "alice"))
	require.Equal(t, connect.CodeUnauthenticated, e.wrongLogin(t, ac, "alice"))
	// The 3rd wrong password of the 2nd backoff locks the account.
	require.Equal(t, connect.CodePermissionDenied, e.wrongLogin(t, ac, "alice"))
	_, err = ac.Login(ctx, &wv1.LoginRequest{Username: "alice", Password: testPassword})
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	require.Contains(t, err.Error(), "locked")

	count := func(r string) float64 { return testutil.ToFloat64(e.m.Auth.Logins.WithLabelValues(r)) }
	require.Equal(t, 6.0, count(metrics.LoginBadCredentials))
	require.Equal(t, 1.0, count(metrics.LoginBackoff))
	require.Equal(t, 1.0, count(metrics.LoginLocked))
	require.Equal(t, 1.0, testutil.ToFloat64(e.m.Auth.Lockouts))

	// The CLI query unlocks the account.
	got, err := e.q.UnlockUserByUsername(ctx, "alice")
	require.NoError(t, err)
	require.Nil(t, got.LockedAt)
	login(t, ac, "alice")
}

func TestLoginSuccessResetsFailures(t *testing.T) {
	e := setupWith(t, "", rpc.AuthOptions{FailuresPerMinute: 100})
	u := e.addUser(t, "alice", false)
	ac, _ := e.clients(e.httpClient(t, nil))

	require.Equal(t, connect.CodeUnauthenticated, e.wrongLogin(t, ac, "alice"))
	require.Equal(t, connect.CodeUnauthenticated, e.wrongLogin(t, ac, "alice"))
	login(t, ac, "alice")
	require.Equal(t, connect.CodeUnauthenticated, e.wrongLogin(t, ac, "alice"))
	require.Equal(t, connect.CodeUnauthenticated, e.wrongLogin(t, ac, "alice"))

	// One backoff, waited out, then a success resets the strikes.
	require.Equal(t, connect.CodeResourceExhausted, e.wrongLogin(t, ac, "alice"))
	e.endBackoff(t, u.ID)
	login(t, ac, "alice")
	for range 2 {
		require.Equal(t, connect.CodeUnauthenticated, e.wrongLogin(t, ac, "alice"))
	}
	require.Equal(t, connect.CodeResourceExhausted, e.wrongLogin(t, ac, "alice"), "backoff again, not a lock")
}

func TestAdminUnlockUser(t *testing.T) {
	e := setupWith(t, "", rpc.AuthOptions{FailuresPerMinute: 100})
	ctx := context.Background()
	u := e.addUser(t, "alice", false)
	e.addUser(t, "root", true)
	_, err := e.pool.Exec(ctx, "UPDATE users SET locked_at = now(), login_strikes = 2 WHERE id = $1", u.ID)
	require.NoError(t, err)

	aac, aadm := e.clients(e.httpClient(t, nil))
	login(t, aac, "root")
	list := func() *wv1.AdminUser {
		res, err := aadm.ListUsers(ctx, &wv1.ListUsersRequest{})
		require.NoError(t, err)
		for _, x := range res.GetUsers() {
			if x.GetUsername() == "alice" {
				return x
			}
		}
		t.Fatal("alice not listed")
		return nil
	}
	require.True(t, list().GetLocked())
	require.NotNil(t, list().GetLockedAt())

	res, err := aadm.UnlockUser(ctx, &wv1.UnlockUserRequest{UserId: strconv.FormatInt(u.ID, 10)})
	require.NoError(t, err)
	require.False(t, res.GetUser().GetLocked())
	require.False(t, list().GetLocked())

	uac, uadm := e.clients(e.httpClient(t, nil))
	login(t, uac, "alice")

	_, err = aadm.UnlockUser(ctx, &wv1.UnlockUserRequest{UserId: "999999"})
	require.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
	_, err = uadm.UnlockUser(ctx, &wv1.UnlockUserRequest{UserId: strconv.FormatInt(u.ID, 10)})
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
}
