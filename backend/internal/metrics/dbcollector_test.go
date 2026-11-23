package metrics_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/dusansimic/223/backend/internal/db"
	"github.com/dusansimic/223/backend/internal/db/sqlc"
	"github.com/dusansimic/223/backend/internal/metrics"
)

func TestDBCollector(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test (needs docker)")
	}
	ctx := context.Background()
	ctr, err := tcpostgres.Run(ctx, "postgres:18",
		tcpostgres.WithDatabase("s223"), tcpostgres.WithUsername("s223"),
		tcpostgres.WithPassword("s223"), tcpostgres.BasicWaitStrategies())
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)
	url, err := ctr.ConnectionString(ctx, "sslmode=disable")
	require.NoError(t, err)
	sqlDB, err := db.OpenSQL(url)
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.Migrate(ctx, sqlDB))
	pool, err := db.OpenPool(ctx, url)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	q := sqlc.New(pool)

	m := newM()
	m.RegisterDBCollector(pool, q, 100*time.Millisecond, zerolog.Nop())

	// Empty database: all series exist at zero.
	require.NoError(t, testutil.GatherAndCompare(m.Reg, strings.NewReader(`
# HELP s223_delivery_queue Deliveries in the queue by status.
# TYPE s223_delivery_queue gauge
s223_delivery_queue{status="pending"} 0
s223_delivery_queue{status="retry"} 0
s223_delivery_queue{status="sending"} 0
# HELP s223_schedules_active Active schedules by kind.
# TYPE s223_schedules_active gauge
s223_schedules_active{kind="daily"} 0
s223_schedules_active{kind="monthly"} 0
s223_schedules_active{kind="once"} 0
s223_schedules_active{kind="weekly"} 0
# HELP s223_sessions_active Unexpired sessions.
# TYPE s223_sessions_active gauge
s223_sessions_active 0
`), "s223_delivery_queue", "s223_schedules_active", "s223_sessions_active"))
	require.Equal(t, 4, testutil.CollectAndCount(m.Reg, "s223_messages"))
	require.Equal(t, 4, testutil.CollectAndCount(m.Reg, "s223_db_pool_conns"))

	user, err := q.CreateUser(ctx, sqlc.CreateUserParams{Username: "ana", PasswordHash: "x"})
	require.NoError(t, err)
	acc, err := q.GetOrCreateAccountForUser(ctx, user.ID)
	require.NoError(t, err)
	msg, err := q.CreateMessage(ctx, sqlc.CreateMessageParams{UserID: user.ID, Title: "t", Body: "b"})
	require.NoError(t, err)
	past := time.Now().Add(-time.Minute)
	_, err = q.InsertDelivery(ctx, sqlc.InsertDeliveryParams{
		MessageID: msg.ID, AccountID: acc.ID, GroupJid: "1@g.us", ScheduledFor: past,
		Status: sqlc.DeliveryStatusPending, NextAttemptAt: past, WaMessageID: "ABC",
	})
	require.NoError(t, err)

	time.Sleep(150 * time.Millisecond) // let the cache expire
	require.Equal(t, 1.0, queueGauge(t, m, "pending"))
	require.Equal(t, 1, testutil.CollectAndCount(m.Reg, "s223_delivery_oldest_due_age_seconds"))
}

func queueGauge(t *testing.T, m *metrics.Metrics, status string) float64 {
	t.Helper()
	mfs, err := m.Reg.Gather()
	require.NoError(t, err)
	for _, mf := range mfs {
		if mf.GetName() != "s223_delivery_queue" {
			continue
		}
		for _, mt := range mf.GetMetric() {
			if mt.GetLabel()[0].GetValue() == status {
				return mt.GetGauge().GetValue()
			}
		}
	}
	t.Fatalf("series %q not found", status)
	return 0
}
