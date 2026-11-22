package sender_test

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
	"go.mau.fi/whatsmeow"

	"github.com/dusan/wasched/backend/internal/db"
	"github.com/dusan/wasched/backend/internal/db/sqlc"
	"github.com/dusan/wasched/backend/internal/metrics"
	"github.com/dusan/wasched/backend/internal/sender"
)

type call struct {
	account            int64
	group, msgID, body string
}

// fakeTS is a programmable TextSender that detects overlapping sends per account.
type fakeTS struct {
	mu       sync.Mutex
	calls    []call
	fn       func(n int, c call) error // n is the 1-based call number
	delay    time.Duration
	inflight map[int64]int
	overlap  atomic.Bool
}

func (f *fakeTS) SendText(_ context.Context, accountID int64, groupJID, msgID, body string) error {
	f.mu.Lock()
	if f.inflight == nil {
		f.inflight = map[int64]int{}
	}
	f.inflight[accountID]++
	if f.inflight[accountID] > 1 {
		f.overlap.Store(true)
	}
	f.calls = append(f.calls, call{accountID, groupJID, msgID, body})
	n := len(f.calls)
	c := f.calls[n-1]
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		f.inflight[accountID]--
		f.mu.Unlock()
	}()
	time.Sleep(f.delay)
	if f.fn != nil {
		return f.fn(n, c)
	}
	return nil
}

func (f *fakeTS) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

type fixture struct {
	t    *testing.T
	pool *pgxpool.Pool
	q    *sqlc.Queries
	user sqlc.User
	acc  sqlc.WaAccount
	msg  sqlc.Message
	m    *metrics.Metrics
	n    int
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	if testing.Short() {
		t.Skip("integration test (needs docker)")
	}
	ctx := context.Background()
	ctr, err := tcpostgres.Run(ctx, "postgres:18",
		tcpostgres.WithDatabase("wasched"), tcpostgres.WithUsername("wasched"), tcpostgres.WithPassword("wasched"),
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

	f := &fixture{t: t, pool: pool, q: sqlc.New(pool), m: metrics.New(metrics.BuildInfo{})}
	f.user, err = f.q.CreateUser(ctx, sqlc.CreateUserParams{Username: "u", PasswordHash: "x"})
	require.NoError(t, err)
	f.acc, err = f.q.GetOrCreateAccountForUser(ctx, f.user.ID)
	require.NoError(t, err)
	f.msg, err = f.q.CreateMessage(ctx, sqlc.CreateMessageParams{UserID: f.user.ID, Title: "t", Body: "hello"})
	require.NoError(t, err)
	return f
}

// seed inserts a delivery of the fixture message.
func (f *fixture) seed(status string, lockedUntil *time.Time) int64 {
	f.n++
	var id int64
	err := f.pool.QueryRow(context.Background(), `INSERT INTO deliveries
		(message_id, account_id, group_jid, scheduled_for, status, attempts, next_attempt_at, locked_until, wa_message_id)
		VALUES ($1, $2, $3, now() - interval '1 minute', $4::delivery_status, CASE WHEN $4::text = 'sending' THEN 1 ELSE 0 END,
		        now() - interval '1 minute', $5, $6) RETURNING id`,
		f.msg.ID, f.acc.ID, fmt.Sprintf("%d@g.us", f.n), status, lockedUntil, fmt.Sprintf("WID%03d", f.n)).Scan(&id)
	require.NoError(f.t, err)
	return id
}

func (f *fixture) get(id int64) sqlc.Delivery {
	var d sqlc.Delivery
	err := f.pool.QueryRow(context.Background(), `SELECT id, schedule_id, target_id, message_id, account_id, group_jid,
		scheduled_for, status, attempts, next_attempt_at, locked_until, wa_message_id, body_snapshot, last_error, sent_at, created_at
		FROM deliveries WHERE id = $1`, id).Scan(&d.ID, &d.ScheduleID, &d.TargetID, &d.MessageID, &d.AccountID, &d.GroupJid,
		&d.ScheduledFor, &d.Status, &d.Attempts, &d.NextAttemptAt, &d.LockedUntil, &d.WaMessageID, &d.BodySnapshot,
		&d.LastError, &d.SentAt, &d.CreatedAt)
	require.NoError(f.t, err)
	return d
}

func (f *fixture) waitStatus(id int64, want sqlc.DeliveryStatus) sqlc.Delivery {
	f.t.Helper()
	require.Eventually(f.t, func() bool { return f.get(id).Status == want }, 10*time.Second, 20*time.Millisecond,
		"delivery %d should reach %s (is %s)", id, want, f.get(id).Status)
	return f.get(id)
}

// start launches a sender with fast timings; the returned stop waits for Run.
func (f *fixture) start(ts sender.TextSender, opts sender.Options) (*sender.Sender, func()) {
	opts.GapMin, opts.GapMax = time.Millisecond, 2*time.Millisecond
	opts.PollInterval = 50 * time.Millisecond
	if opts.Backoff == nil {
		opts.Backoff = func(int) time.Duration { return 20 * time.Millisecond }
	}
	s := sender.New(f.pool, f.q, ts, f.m.Sender, opts, zerolog.Nop())
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = s.Run(ctx) }()
	var once sync.Once
	stop := func() { once.Do(func() { cancel(); <-done }) }
	f.t.Cleanup(stop)
	return s, stop
}

func counter(m *metrics.Metrics, result, reason string) float64 {
	return testutil.ToFloat64(m.Sender.Deliveries.WithLabelValues(result, reason))
}

func TestSuccess(t *testing.T) {
	f := newFixture(t)
	id := f.seed("pending", nil)
	ts := &fakeTS{}
	s, _ := f.start(ts, sender.Options{})
	s.SetAccountStatus(f.acc.ID, "connected")
	d := f.waitStatus(id, sqlc.DeliveryStatusSent)
	require.Equal(t, "hello", *d.BodySnapshot)
	require.NotNil(t, d.SentAt)
	require.EqualValues(t, 1, d.Attempts)
	require.Nil(t, d.LastError)
	require.Equal(t, []call{{f.acc.ID, "1@g.us", "WID001", "hello"}}, ts.calls)
	require.InDelta(t, 1, counter(f.m, metrics.ResultSent, metrics.ReasonNone), 0)
	require.EqualValues(t, 1, histCount(t, f.m, "wasched_delivery_lag_seconds"))
	require.EqualValues(t, 1, histCount(t, f.m, "wasched_delivery_attempts"))
	require.EqualValues(t, 1, histCount(t, f.m, "wasched_send_duration_seconds"))
}

func TestRetryThenSuccess(t *testing.T) {
	f := newFixture(t)
	id := f.seed("pending", nil)
	ts := &fakeTS{fn: func(n int, _ call) error {
		if n == 1 {
			return whatsmeow.ErrMessageTimedOut
		}
		return nil
	}}
	s, _ := f.start(ts, sender.Options{})
	s.SetAccountStatus(f.acc.ID, "connected")
	d := f.waitStatus(id, sqlc.DeliveryStatusSent)
	require.EqualValues(t, 2, d.Attempts)
	require.Equal(t, []string{"WID001", "WID001"}, []string{ts.calls[0].msgID, ts.calls[1].msgID}, "same message id on resend")
	require.InDelta(t, 1, counter(f.m, metrics.ResultRetry, metrics.ReasonTimeout), 0)
	require.InDelta(t, 1, counter(f.m, metrics.ResultSent, metrics.ReasonNone), 0)
}

func TestPermanentFailure(t *testing.T) {
	f := newFixture(t)
	id := f.seed("pending", nil)
	ts := &fakeTS{fn: func(int, call) error { return fmt.Errorf("send: %w", whatsmeow.ErrNotInGroup) }}
	s, _ := f.start(ts, sender.Options{})
	s.SetAccountStatus(f.acc.ID, "connected")
	d := f.waitStatus(id, sqlc.DeliveryStatusFailed)
	require.EqualValues(t, 1, d.Attempts)
	require.Contains(t, *d.LastError, "not participating")
	require.Equal(t, 1, ts.count())
	require.InDelta(t, 1, counter(f.m, metrics.ResultFailed, metrics.ReasonNotInGroup), 0)
	require.InDelta(t, 0, counter(f.m, metrics.ResultRetry, metrics.ReasonNotInGroup), 0)
}

func TestMaxAttempts(t *testing.T) {
	f := newFixture(t)
	id := f.seed("pending", nil)
	ts := &fakeTS{fn: func(int, call) error { return whatsmeow.ErrMessageTimedOut }}
	s, _ := f.start(ts, sender.Options{MaxAttempts: 3})
	s.SetAccountStatus(f.acc.ID, "connected")
	d := f.waitStatus(id, sqlc.DeliveryStatusFailed)
	require.EqualValues(t, 3, d.Attempts)
	require.Equal(t, 3, ts.count())
	require.InDelta(t, 2, counter(f.m, metrics.ResultRetry, metrics.ReasonTimeout), 0)
	require.InDelta(t, 1, counter(f.m, metrics.ResultFailed, metrics.ReasonTimeout), 0)
}

func TestStaleSendingRecoveredOnStart(t *testing.T) {
	f := newFixture(t)
	past := time.Now().Add(-time.Minute)
	future := time.Now().Add(time.Hour)
	stale := f.seed("sending", &past)
	live := f.seed("sending", &future)
	// No worker runs (account not connected), so only recovery acts.
	f.start(&fakeTS{}, sender.Options{})
	require.Eventually(t, func() bool { return f.get(stale).Status == sqlc.DeliveryStatusRetry }, 5*time.Second, 20*time.Millisecond)
	require.Nil(t, f.get(stale).LockedUntil)
	require.Equal(t, sqlc.DeliveryStatusSending, f.get(live).Status)
}

func TestStaleSendingIsResent(t *testing.T) {
	f := newFixture(t)
	past := time.Now().Add(-time.Minute)
	id := f.seed("sending", &past)
	s, _ := f.start(&fakeTS{}, sender.Options{})
	s.SetAccountStatus(f.acc.ID, "connected")
	d := f.waitStatus(id, sqlc.DeliveryStatusSent)
	require.EqualValues(t, 2, d.Attempts)
}

func TestDisconnectedAccountDoesNotSend(t *testing.T) {
	f := newFixture(t)
	id := f.seed("pending", nil)
	ts := &fakeTS{}
	s, _ := f.start(ts, sender.Options{})
	s.SetAccountStatus(f.acc.ID, "disconnected")
	s.Kick(f.acc.ID)
	time.Sleep(300 * time.Millisecond)
	require.Equal(t, 0, ts.count())
	require.Equal(t, sqlc.DeliveryStatusPending, f.get(id).Status)
	s.SetAccountStatus(f.acc.ID, "connected")
	f.waitStatus(id, sqlc.DeliveryStatusSent)
}

func TestArchivedMessageCanceled(t *testing.T) {
	f := newFixture(t)
	id := f.seed("pending", nil)
	_, err := f.q.SetMessageStatus(context.Background(), sqlc.SetMessageStatusParams{ID: f.msg.ID, UserID: f.user.ID, Status: sqlc.MessageStatusArchived})
	require.NoError(t, err)
	ts := &fakeTS{}
	s, _ := f.start(ts, sender.Options{})
	s.SetAccountStatus(f.acc.ID, "connected")
	f.waitStatus(id, sqlc.DeliveryStatusCanceled)
	require.Equal(t, 0, ts.count())
	require.InDelta(t, 1, counter(f.m, metrics.ResultCanceled, metrics.ReasonNone), 0)
}

func TestNoConcurrentSendsPerAccount(t *testing.T) {
	f := newFixture(t)
	var ids []int64
	for range 6 {
		ids = append(ids, f.seed("pending", nil))
	}
	ts := &fakeTS{delay: 40 * time.Millisecond}
	s, _ := f.start(ts, sender.Options{})
	// Flap the status and kick aggressively while sends are in flight.
	for range 5 {
		s.SetAccountStatus(f.acc.ID, "connected")
		s.Kick(f.acc.ID)
		time.Sleep(30 * time.Millisecond)
		s.SetAccountStatus(f.acc.ID, "disconnected")
		time.Sleep(10 * time.Millisecond)
	}
	s.SetAccountStatus(f.acc.ID, "connected")
	for _, id := range ids {
		f.waitStatus(id, sqlc.DeliveryStatusSent)
	}
	require.False(t, ts.overlap.Load(), "overlapping sends for one account")
}

func TestAllAccountsMode(t *testing.T) {
	f := newFixture(t)
	id := f.seed("pending", nil)
	f.start(&fakeTS{}, sender.Options{AllAccounts: true})
	f.waitStatus(id, sqlc.DeliveryStatusSent)
}

// histCount sums the sample counts of all series of a histogram family.
func histCount(t *testing.T, m *metrics.Metrics, name string) uint64 {
	t.Helper()
	fams, err := m.Reg.Gather()
	require.NoError(t, err)
	var n uint64
	for _, fam := range fams {
		if fam.GetName() == name {
			for _, mt := range fam.GetMetric() {
				n += mt.GetHistogram().GetSampleCount()
			}
		}
	}
	return n
}
