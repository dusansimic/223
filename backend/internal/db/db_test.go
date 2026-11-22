package db_test

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/dusan/wasched/backend/internal/db"
	"github.com/dusan/wasched/backend/internal/db/sqlc"
)

func startPostgres(t *testing.T) (*pgxpool.Pool, *sql.DB) {
	t.Helper()
	if testing.Short() {
		t.Skip("integration test (needs docker)")
	}
	ctx := context.Background()
	ctr, err := tcpostgres.Run(ctx, "postgres:18",
		tcpostgres.WithDatabase("wasched"),
		tcpostgres.WithUsername("wasched"),
		tcpostgres.WithPassword("wasched"),
		tcpostgres.BasicWaitStrategies(),
	)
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
	return pool, sqlDB
}

func TestMigrateUpDownUp(t *testing.T) {
	_, sqlDB := startPostgres(t)
	ctx := context.Background()
	require.NoError(t, db.MigrateDown(ctx, sqlDB))
	var n int
	require.NoError(t, sqlDB.QueryRowContext(ctx,
		`SELECT count(*) FROM information_schema.tables WHERE table_schema='public' AND table_name IN ('users','deliveries')`).Scan(&n))
	require.Zero(t, n)
	require.NoError(t, db.Migrate(ctx, sqlDB))
	require.NoError(t, sqlDB.QueryRowContext(ctx,
		`SELECT count(*) FROM information_schema.tables WHERE table_schema='public' AND table_name IN ('users','deliveries')`).Scan(&n))
	require.Equal(t, 2, n)
}

func ptr[T any](v T) *T { return &v }

func TestQueries(t *testing.T) {
	pool, _ := startPostgres(t)
	ctx := context.Background()
	q := sqlc.New(pool)

	user, err := q.CreateUser(ctx, sqlc.CreateUserParams{Username: "ana", PasswordHash: "x"})
	require.NoError(t, err)
	other, err := q.CreateUser(ctx, sqlc.CreateUserParams{Username: "bob", PasswordHash: "x"})
	require.NoError(t, err)
	acc, err := q.GetOrCreateAccountForUser(ctx, user.ID)
	require.NoError(t, err)
	acc2, err := q.GetOrCreateAccountForUser(ctx, user.ID)
	require.NoError(t, err)
	require.Equal(t, acc.ID, acc2.ID)

	require.NoError(t, q.UpsertGroup(ctx, sqlc.UpsertGroupParams{
		AccountID: acc.ID, Jid: "1@g.us", Name: "Čačak", CommunityName: ptr("Zajednica Šabac"),
	}))
	require.NoError(t, q.UpsertGroup(ctx, sqlc.UpsertGroupParams{AccountID: acc.ID, Jid: "2@g.us", Name: "Beograd"}))

	search := func(uid int64, s string) []sqlc.SearchGroupsRow {
		rows, err := q.SearchGroups(ctx, sqlc.SearchGroupsParams{UserID: uid, AccountID: acc.ID, Q: s, Lim: 50})
		require.NoError(t, err)
		return rows
	}
	rows := search(user.ID, "cacak")
	require.Len(t, rows, 1)
	require.Equal(t, "Čačak", rows[0].Name)
	rows = search(user.ID, "sabac")
	require.Len(t, rows, 1)
	require.Equal(t, "Čačak", rows[0].Name)
	require.Len(t, search(user.ID, ""), 2)
	require.Empty(t, search(other.ID, ""), "other user must not see groups")

	msg, err := q.CreateMessage(ctx, sqlc.CreateMessageParams{UserID: user.ID, Title: "t", Body: "hello"})
	require.NoError(t, err)
	_, err = q.SetMessageStatus(ctx, sqlc.SetMessageStatusParams{ID: msg.ID, UserID: user.ID, Status: sqlc.MessageStatusActive})
	require.NoError(t, err)
	tg, err := q.AddTarget(ctx, sqlc.AddTargetParams{MessageID: msg.ID, UserID: user.ID, GroupJid: "1@g.us"})
	require.NoError(t, err)
	_, err = q.AddTarget(ctx, sqlc.AddTargetParams{MessageID: msg.ID, UserID: other.ID, GroupJid: "2@g.us"})
	require.Error(t, err, "other user cannot add targets to foreign message")

	past := time.Now().Add(-time.Minute).UTC()
	sch, err := q.CreateSchedule(ctx, sqlc.CreateScheduleParams{
		TargetID: tg.ID, UserID: user.ID, Kind: sqlc.ScheduleKindOnce, Timezone: "Europe/Belgrade",
		OnceAt: &past, NextRunAt: &past, Enabled: true,
	})
	require.NoError(t, err)

	list, err := q.ListMessages(ctx, sqlc.ListMessagesParams{UserID: user.ID})
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.EqualValues(t, 1, list[0].TargetCount)
	require.NotNil(t, list[0].NextSendAt)

	// Skip-locked: a second transaction must not see rows locked by the first.
	tx1, err := pool.Begin(ctx)
	require.NoError(t, err)
	defer func() { _ = tx1.Rollback(ctx) }()
	due, err := q.WithTx(tx1).ClaimDueSchedules(ctx, sqlc.ClaimDueSchedulesParams{Now: time.Now(), Lim: 10})
	require.NoError(t, err)
	require.Len(t, due, 1)
	require.Equal(t, sch.ID, due[0].ID)
	tx2, err := pool.Begin(ctx)
	require.NoError(t, err)
	due2, err := q.WithTx(tx2).ClaimDueSchedules(ctx, sqlc.ClaimDueSchedulesParams{Now: time.Now(), Lim: 10})
	require.NoError(t, err)
	require.Empty(t, due2)
	require.NoError(t, tx2.Rollback(ctx))

	ins := sqlc.InsertDeliveryParams{
		ScheduleID: &sch.ID, TargetID: &tg.ID, MessageID: msg.ID, AccountID: acc.ID, GroupJid: "1@g.us",
		ScheduledFor: past, Status: sqlc.DeliveryStatusPending, NextAttemptAt: past, WaMessageID: "ABC",
	}
	id, err := q.WithTx(tx1).InsertDelivery(ctx, ins)
	require.NoError(t, err)
	require.NotZero(t, id)
	_, err = q.WithTx(tx1).InsertDelivery(ctx, ins)
	require.ErrorIs(t, err, pgxNoRows(), "duplicate must return no row")
	require.NoError(t, tx1.Commit(ctx))

	d, err := q.ClaimNextDelivery(ctx, acc.ID)
	require.NoError(t, err)
	require.Equal(t, id, d.ID)
	require.Equal(t, sqlc.DeliveryStatusSending, d.Status)
	require.EqualValues(t, 1, d.Attempts)

	require.NoError(t, q.MarkDeliveryFailed(ctx, sqlc.MarkDeliveryFailedParams{ID: id, LastError: ptr("boom")}))
	_, err = q.RetryDelivery(ctx, sqlc.RetryDeliveryParams{ID: id, UserID: other.ID})
	require.Error(t, err, "other user cannot retry")
	r, err := q.RetryDelivery(ctx, sqlc.RetryDeliveryParams{ID: id, UserID: user.ID})
	require.NoError(t, err)
	require.Equal(t, sqlc.DeliveryStatusRetry, r.Status)

	dl, err := q.ListDeliveries(ctx, sqlc.ListDeliveriesParams{UserID: user.ID, Lim: 10})
	require.NoError(t, err)
	require.Len(t, dl, 1)
	dl, err = q.ListDeliveries(ctx, sqlc.ListDeliveriesParams{UserID: other.ID, Lim: 10})
	require.NoError(t, err)
	require.Empty(t, dl)

	age, err := q.OldestDueAge(ctx)
	require.NoError(t, err)
	require.Positive(t, age)
	n, err := q.CancelPendingForAccount(ctx, sqlc.CancelPendingForAccountParams{AccountID: acc.ID, Reason: ptr("logout")})
	require.NoError(t, err)
	require.EqualValues(t, 1, n)
}

func pgxNoRows() error { return pgx.ErrNoRows }
