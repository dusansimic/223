package planner_test

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/dusan/wasched/backend/internal/db"
	"github.com/dusan/wasched/backend/internal/db/sqlc"
	"github.com/dusan/wasched/backend/internal/metrics"
	"github.com/dusan/wasched/backend/internal/planner"
	"github.com/dusan/wasched/backend/internal/recur"
	"github.com/dusan/wasched/backend/internal/schedule"
)

type fixture struct {
	t    *testing.T
	pool *pgxpool.Pool
	q    *sqlc.Queries
	acc  sqlc.WaAccount
	n    int

	mu      sync.Mutex
	clock   time.Time
	kicked  []int64
	idCount int
	m       *metrics.Metrics
	p       *planner.Planner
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

	f := &fixture{t: t, pool: pool, q: sqlc.New(pool), clock: time.Date(2026, 6, 1, 8, 0, 0, 0, time.UTC)}
	u, err := f.q.CreateUser(ctx, sqlc.CreateUserParams{Username: "u", PasswordHash: "x"})
	require.NoError(t, err)
	f.acc, err = f.q.GetOrCreateAccountForUser(ctx, u.ID)
	require.NoError(t, err)
	f.m = metrics.New(metrics.BuildInfo{})
	f.p = planner.New(pool, f.q, f.m.Planner, planner.Options{
		MissedGrace: 30 * time.Minute,
		Now:         f.now,
		NewMessageID: func(int64) string {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.idCount++
			return fmt.Sprintf("ID%04d", f.idCount)
		},
		OnDeliveriesCreated: func(id int64) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.kicked = append(f.kicked, id)
		},
		Deliveries: f.m.Sender,
	}, zerolog.Nop())
	return f
}

func (f *fixture) now() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.clock
}

func (f *fixture) set(t time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.clock = t
}

// seed creates a message with one target and one schedule; returns the schedule.
func (f *fixture) seed(status sqlc.MessageStatus, rule recur.Rule, next *time.Time) sqlc.Schedule {
	ctx := context.Background()
	f.n++
	jid := fmt.Sprintf("%d@g.us", f.n)
	require.NoError(f.t, f.q.UpsertGroup(ctx, sqlc.UpsertGroupParams{AccountID: f.acc.ID, Jid: jid, Name: jid}))
	msg, err := f.q.CreateMessage(ctx, sqlc.CreateMessageParams{UserID: f.acc.UserID, Title: "t", Body: "b"})
	require.NoError(f.t, err)
	_, err = f.q.SetMessageStatus(ctx, sqlc.SetMessageStatusParams{ID: msg.ID, UserID: f.acc.UserID, Status: status})
	require.NoError(f.t, err)
	tg, err := f.q.AddTarget(ctx, sqlc.AddTargetParams{MessageID: msg.ID, UserID: f.acc.UserID, GroupJid: jid})
	require.NoError(f.t, err)
	sc, err := f.q.CreateSchedule(ctx, schedule.ToParams(rule).Create(tg.ID, f.acc.UserID, true, next))
	require.NoError(f.t, err)
	return sc
}

func (f *fixture) deliveries(scheduleID int64) []sqlc.Delivery {
	rows, err := f.pool.Query(context.Background(), `SELECT id, schedule_id, target_id, message_id, account_id, group_jid,
		scheduled_for, status, attempts, next_attempt_at, locked_until, wa_message_id, body_snapshot, last_error, sent_at, created_at
		FROM deliveries WHERE schedule_id = $1 ORDER BY scheduled_for`, scheduleID)
	require.NoError(f.t, err)
	defer rows.Close()
	var out []sqlc.Delivery
	for rows.Next() {
		var d sqlc.Delivery
		require.NoError(f.t, rows.Scan(&d.ID, &d.ScheduleID, &d.TargetID, &d.MessageID, &d.AccountID, &d.GroupJid,
			&d.ScheduledFor, &d.Status, &d.Attempts, &d.NextAttemptAt, &d.LockedUntil, &d.WaMessageID, &d.BodySnapshot,
			&d.LastError, &d.SentAt, &d.CreatedAt))
		out = append(out, d)
	}
	require.NoError(f.t, rows.Err())
	return out
}

func (f *fixture) nextRun(id int64) *time.Time {
	s, err := f.q.GetScheduleForUser(context.Background(), sqlc.GetScheduleForUserParams{ID: id, UserID: f.acc.UserID})
	require.NoError(f.t, err)
	return s.NextRunAt
}

// reset removes all messages (and with them targets, schedules, deliveries).
func (f *fixture) reset() {
	_, err := f.pool.Exec(context.Background(), `DELETE FROM messages`)
	require.NoError(f.t, err)
}

func (f *fixture) run() int {
	n, err := f.p.RunOnce(context.Background())
	require.NoError(f.t, err)
	return n
}

func weekly(t *testing.T) recur.Rule {
	return recur.Rule{Kind: recur.KindWeekly, Loc: time.UTC, Times: []recur.LocalTime{{Hour: 9}}, Weekdays: []time.Weekday{time.Monday}}
}

func TestPlanner(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	t.Run("weekly produces one delivery per occurrence and is idempotent", func(t *testing.T) {
		f.reset()
		f.set(time.Date(2026, 6, 1, 8, 0, 0, 0, time.UTC)) // Monday
		r := weekly(t)
		first, _ := r.Next(f.now())
		sc := f.seed(sqlc.MessageStatusActive, r, &first)

		require.Zero(t, f.run()) // 09:00 not reached
		for i := range 3 {
			at := first.AddDate(0, 0, 7*i)
			f.set(at.Add(5 * time.Second))
			require.Equal(t, 1, f.run())
			require.Zero(t, f.run(), "second run must not duplicate")
			ds := f.deliveries(sc.ID)
			require.Len(t, ds, i+1)
			require.True(t, ds[i].ScheduledFor.Equal(at))
			require.Equal(t, sqlc.DeliveryStatusPending, ds[i].Status)
			require.True(t, ds[i].NextAttemptAt.Equal(at))
			require.NotEmpty(t, ds[i].WaMessageID)
			require.True(t, f.nextRun(sc.ID).Equal(at.AddDate(0, 0, 7)))
		}
		require.Equal(t, 3.0, testutil.ToFloat64(f.m.Planner.CreatedTotal.WithLabelValues(metrics.PlannedPending)))
		f.mu.Lock()
		require.Len(t, f.kicked, 3)
		require.Equal(t, f.acc.ID, f.kicked[0])
		f.mu.Unlock()
	})

	t.Run("paused message produces nothing", func(t *testing.T) {
		f.reset()
		f.set(time.Date(2026, 7, 6, 9, 0, 10, 0, time.UTC))
		due := f.now().Add(-time.Minute)
		sc := f.seed(sqlc.MessageStatusPaused, weekly(t), &due)
		require.Zero(t, f.run())
		require.Empty(t, f.deliveries(sc.ID))
		require.True(t, f.nextRun(sc.ID).Equal(due), "next_run_at left untouched")
	})

	t.Run("older than grace is skipped", func(t *testing.T) {
		f.reset()
		f.set(time.Date(2026, 8, 3, 12, 0, 0, 0, time.UTC)) // Monday
		due := time.Date(2026, 8, 3, 9, 0, 0, 0, time.UTC)
		sc := f.seed(sqlc.MessageStatusActive, weekly(t), &due)
		before := f.kickedCount()
		require.Equal(t, 1, f.run())
		ds := f.deliveries(sc.ID)
		require.Len(t, ds, 1)
		require.Equal(t, sqlc.DeliveryStatusSkipped, ds[0].Status)
		require.NotNil(t, ds[0].LastError)
		require.Equal(t, "missed (server offline)", *ds[0].LastError)
		require.True(t, f.nextRun(sc.ID).Equal(time.Date(2026, 8, 10, 9, 0, 0, 0, time.UTC)))
		require.Equal(t, before, f.kickedCount(), "skipped rows do not kick the sender")
		require.Equal(t, 1.0, testutil.ToFloat64(f.m.Planner.CreatedTotal.WithLabelValues(metrics.PlannedSkipped)))
		require.Equal(t, 1.0, testutil.ToFloat64(f.m.Sender.Deliveries.WithLabelValues(metrics.ResultSkipped, metrics.ReasonMissedWindow)))
	})

	t.Run("once schedule exhausts", func(t *testing.T) {
		f.reset()
		f.set(time.Date(2026, 9, 1, 8, 0, 0, 0, time.UTC))
		at := f.now().Add(time.Minute)
		r := recur.Rule{Kind: recur.KindOnce, Loc: time.UTC, OnceAt: at}
		sc := f.seed(sqlc.MessageStatusActive, r, &at)
		require.Zero(t, f.run())
		f.set(at.Add(time.Second))
		require.Equal(t, 1, f.run())
		require.Len(t, f.deliveries(sc.ID), 1)
		require.Nil(t, f.nextRun(sc.ID))
		require.Zero(t, f.run())
	})

	t.Run("run loop plans on kick", func(t *testing.T) {
		f.reset()
		f.set(time.Date(2026, 10, 5, 9, 0, 1, 0, time.UTC))
		due := f.now().Add(-time.Second)
		sc := f.seed(sqlc.MessageStatusActive, weekly(t), &due)
		rctx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() { f.p.Run(rctx); close(done) }()
		require.Eventually(t, func() bool { return len(f.deliveries(sc.ID)) == 1 }, 5*time.Second, 20*time.Millisecond)
		cancel()
		<-done
		require.Positive(t, testutil.ToFloat64(f.m.Planner.LastSuccess))
	})
}

func (f *fixture) kickedCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.kicked)
}
