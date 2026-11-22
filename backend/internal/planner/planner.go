package planner

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"

	"github.com/dusan/wasched/backend/internal/db/sqlc"
	"github.com/dusan/wasched/backend/internal/metrics"
	"github.com/dusan/wasched/backend/internal/schedule"
)

// Defaults applied by New for zero Options fields.
const (
	DefaultInterval    = 10 * time.Second
	DefaultMissedGrace = 30 * time.Minute
	DefaultBatchSize   = 200

	missedError = "missed (server offline)"
)

// Options configures a Planner. Zero fields take defaults.
type Options struct {
	Interval    time.Duration
	MissedGrace time.Duration
	BatchSize   int
	// Now is the clock (default time.Now); tests inject a fake one.
	Now func() time.Time
	// NewMessageID generates the pre-allocated WhatsApp message ID of a delivery.
	NewMessageID func(accountID int64) string
	// OnDeliveriesCreated is called after commit once per account that got
	// pending deliveries (typically kicks the sender).
	OnDeliveriesCreated func(accountID int64)
	// Deliveries, when set, counts planner-skipped rows in wasched_deliveries_total.
	Deliveries *metrics.SenderMetrics
}

// Planner turns due schedules into delivery rows.
type Planner struct {
	pool *pgxpool.Pool
	q    *sqlc.Queries
	m    *metrics.PlannerMetrics
	opts Options
	log  zerolog.Logger
	kick chan struct{}
}

// New creates a Planner. m may be nil.
func New(pool *pgxpool.Pool, q *sqlc.Queries, m *metrics.PlannerMetrics, opts Options, log zerolog.Logger) *Planner {
	if opts.Interval <= 0 {
		opts.Interval = DefaultInterval
	}
	if opts.MissedGrace <= 0 {
		opts.MissedGrace = DefaultMissedGrace
	}
	if opts.BatchSize <= 0 {
		opts.BatchSize = DefaultBatchSize
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.NewMessageID == nil {
		opts.NewMessageID = func(int64) string { return fmt.Sprintf("WASCHED%X", time.Now().UnixNano()) }
	}
	return &Planner{pool: pool, q: q, m: m, opts: opts, log: log, kick: make(chan struct{}, 1)}
}

// Kick requests an immediate planning pass. It never blocks.
func (p *Planner) Kick() {
	select {
	case p.kick <- struct{}{}:
	default:
	}
}

// Run plans on every tick and kick until ctx is cancelled.
func (p *Planner) Run(ctx context.Context) {
	t := time.NewTicker(p.opts.Interval)
	defer t.Stop()
	for {
		start := time.Now()
		_, err := p.RunOnce(ctx)
		if ctx.Err() != nil {
			return
		}
		if p.m != nil {
			p.m.ObserveRun(err == nil, time.Since(start))
		}
		if err != nil {
			p.log.Error().Err(err).Msg("planner run failed")
		} else if p.m != nil {
			p.m.MarkSuccess(p.opts.Now())
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-p.kick:
		}
	}
}

// RunOnce plans until no full batch of due schedules remains and returns the
// number of deliveries inserted.
func (p *Planner) RunOnce(ctx context.Context) (int, error) {
	total := 0
	for {
		n, claimed, err := p.batch(ctx)
		total += n
		if err != nil {
			return total, err
		}
		if claimed < p.opts.BatchSize {
			return total, nil
		}
	}
}

type created struct {
	accountID int64
	pending   bool
}

// batch plans one transaction's worth of schedules; it returns the number of
// inserted deliveries and the number of claimed schedules.
func (p *Planner) batch(ctx context.Context) (inserted, claimed int, err error) {
	now := p.opts.Now()
	tx, err := p.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return 0, 0, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := p.q.WithTx(tx)

	rows, err := q.ClaimDueSchedules(ctx, sqlc.ClaimDueSchedulesParams{Now: now, Lim: int32(p.opts.BatchSize)}) //nolint:gosec // small config value
	if err != nil {
		return 0, 0, fmt.Errorf("claim: %w", err)
	}
	var out []created
	for _, row := range rows {
		c, err := p.planRow(ctx, q, now, row)
		if err != nil {
			return 0, 0, err
		}
		if c != nil {
			out = append(out, *c)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, 0, fmt.Errorf("commit: %w", err)
	}

	accounts := map[int64]struct{}{}
	for _, c := range out {
		status := metrics.PlannedSkipped
		if c.pending {
			status = metrics.PlannedPending
			accounts[c.accountID] = struct{}{}
		} else if p.opts.Deliveries != nil {
			p.opts.Deliveries.Observe(metrics.ResultSkipped, metrics.ReasonMissedWindow)
		}
		if p.m != nil {
			p.m.Created(status)
		}
	}
	if p.opts.OnDeliveriesCreated != nil {
		for id := range accounts {
			p.opts.OnDeliveriesCreated(id)
		}
	}
	return len(out), len(rows), nil
}

func (p *Planner) planRow(ctx context.Context, q *sqlc.Queries, now time.Time, row sqlc.ClaimDueSchedulesRow) (*created, error) {
	rule, err := schedule.FromRow(sqlc.Schedule{
		ID: row.ID, TargetID: row.TargetID, Kind: row.Kind, Timezone: row.Timezone, OnceAt: row.OnceAt,
		Times: row.Times, Weekdays: row.Weekdays, MonthDays: row.MonthDays, StartsOn: row.StartsOn,
		EndsOn: row.EndsOn, Enabled: row.Enabled, NextRunAt: row.NextRunAt, LastPlannedAt: row.LastPlannedAt,
		CreatedAt: row.CreatedAt,
	})
	if err != nil || row.NextRunAt == nil {
		// Poison row: stop reclaiming it on every tick.
		p.log.Error().Err(err).Int64("schedule", row.ID).Msg("unplannable schedule, disabling next run")
		if e := q.SetScheduleNextRun(ctx, sqlc.SetScheduleNextRunParams{ID: row.ID}); e != nil {
			return nil, fmt.Errorf("clear next run: %w", e)
		}
		return nil, nil //nolint:nilerr // handled above
	}
	due := *row.NextRunAt

	ins := sqlc.InsertDeliveryParams{
		ScheduleID: &row.ID, TargetID: &row.TargetID, MessageID: row.MessageID, AccountID: row.AccountID,
		GroupJid: row.GroupJid, ScheduledFor: due, NextAttemptAt: due,
	}
	pending := now.Sub(due) <= p.opts.MissedGrace
	if pending {
		ins.Status = sqlc.DeliveryStatusPending
		ins.WaMessageID = p.opts.NewMessageID(row.AccountID)
	} else {
		msg := missedError
		ins.Status = sqlc.DeliveryStatusSkipped
		ins.WaMessageID = p.opts.NewMessageID(row.AccountID)
		ins.LastError = &msg
	}
	_, err = q.InsertDelivery(ctx, ins)
	inserted := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) { // ErrNoRows: ON CONFLICT DO NOTHING
		return nil, fmt.Errorf("insert delivery: %w", err)
	}

	from := now
	if due.After(from) {
		from = due
	}
	next, ok := rule.Next(from)
	params := sqlc.SetScheduleNextRunParams{ID: row.ID, LastPlannedAt: &now}
	if ok {
		params.NextRunAt = &next
	}
	if err := q.SetScheduleNextRun(ctx, params); err != nil {
		return nil, fmt.Errorf("set next run: %w", err)
	}
	if !inserted {
		return nil, nil
	}
	return &created{accountID: row.AccountID, pending: pending}, nil
}
