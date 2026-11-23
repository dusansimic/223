package sender

import (
	"context"
	"errors"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"

	"github.com/dusansimic/223/backend/internal/db/sqlc"
	"github.com/dusansimic/223/backend/internal/metrics"
)

// Defaults applied by New for zero Options fields.
const (
	DefaultGapMin       = 4 * time.Second
	DefaultGapMax       = 12 * time.Second
	DefaultMaxAttempts  = 6
	DefaultPollInterval = 15 * time.Second
	DefaultSendTimeout  = 100 * time.Second

	maxBackoff      = 30 * time.Minute
	baseBackoff     = 30 * time.Second
	maxErrorLen     = 500
	dbTimeout       = 10 * time.Second
	recoverInterval = time.Minute

	reasonMessageGone = "message archived or deleted"
	reasonInterrupted = "interrupted by shutdown or disconnect"
)

const statusConnected = string(sqlc.WaStatusConnected)

// TextSender sends a plain text message to a group (*wa.Manager).
type TextSender interface {
	SendText(ctx context.Context, accountID int64, groupJID, msgID, body string) error
}

// Options configures a Sender. Zero fields take defaults.
type Options struct {
	GapMin, GapMax time.Duration
	MaxAttempts    int
	PollInterval   time.Duration
	SendTimeout    time.Duration
	// AllAccounts runs a worker for every account regardless of its status
	// (used with a fake TextSender).
	AllAccounts bool
	// Now is the clock (default time.Now).
	Now func() time.Time
	// Rand returns a float in [0,1) (default math/rand/v2).
	Rand func() float64
	// Backoff returns the retry delay after the given number of attempts
	// (default 30s*2^(n-1), capped at 30m).
	Backoff func(attempts int) time.Duration
}

// DefaultBackoff is 30s*2^(attempts-1) capped at 30 minutes.
func DefaultBackoff(attempts int) time.Duration {
	d := baseBackoff
	for i := 1; i < attempts && d < maxBackoff; i++ {
		d *= 2
	}
	return min(d, maxBackoff)
}

type worker struct {
	cancel  context.CancelFunc
	done    chan struct{}
	prev    *worker // stopping predecessor whose in-flight send must finish first
	stopped bool
}

// Sender runs one worker per connected account.
type Sender struct {
	pool *pgxpool.Pool
	q    *sqlc.Queries
	ts   TextSender
	m    *metrics.SenderMetrics
	opts Options
	log  zerolog.Logger

	mu      sync.Mutex
	runCtx  context.Context //nolint:containedctx // lifetime context of Run, read by reconcile
	desired map[int64]bool
	workers map[int64]*worker
	kicks   map[int64]chan struct{}
	wg      sync.WaitGroup
}

// New creates a Sender. m may be nil.
func New(pool *pgxpool.Pool, q *sqlc.Queries, ts TextSender, m *metrics.SenderMetrics, opts Options, log zerolog.Logger) *Sender {
	if opts.GapMin <= 0 && opts.GapMax <= 0 {
		opts.GapMin, opts.GapMax = DefaultGapMin, DefaultGapMax
	}
	if opts.GapMax < opts.GapMin {
		opts.GapMax = opts.GapMin
	}
	if opts.MaxAttempts <= 0 {
		opts.MaxAttempts = DefaultMaxAttempts
	}
	if opts.PollInterval <= 0 {
		opts.PollInterval = DefaultPollInterval
	}
	if opts.SendTimeout <= 0 {
		opts.SendTimeout = DefaultSendTimeout
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Rand == nil {
		opts.Rand = rand.Float64
	}
	if opts.Backoff == nil {
		opts.Backoff = DefaultBackoff
	}
	return &Sender{
		pool: pool, q: q, ts: ts, m: m, opts: opts, log: log.With().Str("component", "sender").Logger(),
		desired: map[int64]bool{}, workers: map[int64]*worker{}, kicks: map[int64]chan struct{}{},
	}
}

// SetAccountStatus tells the sender the WhatsApp status of an account; a
// worker runs while it is connected. Safe to call before Run (seeding).
func (s *Sender) SetAccountStatus(accountID int64, status string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.desired[accountID] = status == statusConnected
	s.reconcileLocked(accountID)
	if status == statusConnected {
		s.kickLocked(accountID)
	}
}

// Kick wakes the worker of an account. It never blocks.
func (s *Sender) Kick(accountID int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.opts.AllAccounts && !s.desired[accountID] {
		s.desired[accountID] = true
		s.reconcileLocked(accountID)
	}
	s.kickLocked(accountID)
}

func (s *Sender) kickChanLocked(accountID int64) chan struct{} {
	ch, ok := s.kicks[accountID]
	if !ok {
		ch = make(chan struct{}, 1)
		s.kicks[accountID] = ch
	}
	return ch
}

func (s *Sender) kickLocked(accountID int64) {
	select {
	case s.kickChanLocked(accountID) <- struct{}{}:
	default:
	}
}

// reconcileLocked starts or stops the worker so it matches desired state.
func (s *Sender) reconcileLocked(accountID int64) {
	if s.runCtx == nil || s.runCtx.Err() != nil {
		return
	}
	w := s.workers[accountID]
	running := w != nil && !w.stopped
	switch {
	case s.desired[accountID] && !running:
		ctx, cancel := context.WithCancel(s.runCtx)
		nw := &worker{cancel: cancel, done: make(chan struct{}), prev: w}
		s.workers[accountID] = nw
		kick := s.kickChanLocked(accountID)
		s.wg.Go(func() {
			defer close(nw.done)
			defer s.removeWorker(accountID, nw)
			s.runWorker(ctx, accountID, kick, nw.prev)
		})
	case !s.desired[accountID] && running:
		w.cancel()
		w.stopped = true
	}
}

func (s *Sender) removeWorker(accountID int64, w *worker) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.workers[accountID] == w {
		delete(s.workers, accountID)
	}
}

// Run recovers stale deliveries, supervises the workers and blocks until ctx
// is canceled and every worker has stopped.
func (s *Sender) Run(ctx context.Context) error {
	s.mu.Lock()
	s.runCtx = ctx
	s.mu.Unlock()

	s.recoverStale(ctx)
	s.syncAll(ctx)

	poll := time.NewTicker(s.opts.PollInterval)
	defer poll.Stop()
	rec := time.NewTicker(recoverInterval)
	defer rec.Stop()
	for {
		select {
		case <-ctx.Done():
			s.wg.Wait()
			return nil
		case <-poll.C:
			s.syncAll(ctx)
		case <-rec.C:
			s.recoverStale(ctx)
		}
	}
}

// syncAll (re)starts workers for all desired accounts and, in AllAccounts
// mode, discovers accounts from the database.
func (s *Sender) syncAll(ctx context.Context) {
	var ids []int64
	if s.opts.AllAccounts {
		accs, err := s.q.ListAccounts(ctx)
		if err != nil {
			if ctx.Err() == nil {
				s.log.Error().Err(err).Msg("list accounts failed")
			}
			return
		}
		for _, a := range accs {
			ids = append(ids, a.ID)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range ids {
		s.desired[id] = true
	}
	for id := range s.desired {
		s.reconcileLocked(id)
	}
}

func (s *Sender) recoverStale(ctx context.Context) {
	n, err := s.q.RecoverStaleSending(ctx)
	if err != nil {
		if ctx.Err() == nil {
			s.log.Error().Err(err).Msg("recover stale deliveries failed")
		}
		return
	}
	if n > 0 {
		s.log.Warn().Int64("recovered", n).Msg("recovered stale sending deliveries")
	}
}

func (s *Sender) runWorker(ctx context.Context, accountID int64, kick <-chan struct{}, prev *worker) {
	log := s.log.With().Int64("account", accountID).Logger()
	log.Debug().Msg("worker started")
	defer log.Debug().Msg("worker stopped")
	// A stopped predecessor may still be finishing a send; sends per account
	// must never overlap.
	if prev != nil {
		select {
		case <-prev.done:
		case <-ctx.Done():
			return
		}
	}
	for ctx.Err() == nil {
		d, err := s.q.ClaimNextDelivery(ctx, accountID)
		switch {
		case err == nil:
			if s.process(ctx, d, log) {
				s.sleep(ctx, s.gap())
			}
			continue
		case errors.Is(err, context.Canceled), ctx.Err() != nil:
			return
		case !isNoRows(err):
			log.Error().Err(err).Msg("claim delivery failed")
		}
		select {
		case <-ctx.Done():
			return
		case <-kick:
		case <-time.After(s.opts.PollInterval):
		}
	}
}

func (s *Sender) gap() time.Duration {
	span := s.opts.GapMax - s.opts.GapMin
	if span <= 0 {
		return s.opts.GapMin
	}
	return s.opts.GapMin + time.Duration(s.opts.Rand()*float64(span))
}

func (s *Sender) sleep(ctx context.Context, d time.Duration) {
	if d <= 0 {
		return
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

func isNoRows(err error) bool { return errors.Is(err, pgx.ErrNoRows) }

func truncate(s string) string {
	if len(s) > maxErrorLen {
		return s[:maxErrorLen]
	}
	return s
}
