package metrics

import (
	"context"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/rs/zerolog"

	"github.com/dusan/wasched/backend/internal/db/sqlc"
)

const dbQueryTimeout = 5 * time.Second

var (
	descQueue = prometheus.NewDesc("wasched_delivery_queue",
		"Deliveries in the queue by status.", []string{"status"}, nil)
	descOldest = prometheus.NewDesc("wasched_delivery_oldest_due_age_seconds",
		"Age of the oldest due pending/retry delivery, 0 if none.", nil, nil)
	descSessions = prometheus.NewDesc("wasched_sessions_active",
		"Unexpired sessions.", nil, nil)
	descMessages = prometheus.NewDesc("wasched_messages",
		"Messages by status.", []string{"status"}, nil)
	descSchedules = prometheus.NewDesc("wasched_schedules_active",
		"Active schedules by kind.", []string{"kind"}, nil)
	descPoolConns = prometheus.NewDesc("wasched_db_pool_conns",
		"pgx pool connections by state.", []string{"state"}, nil)
	descPoolAcquire = prometheus.NewDesc("wasched_db_pool_acquire_total",
		"Cumulative successful pool acquires.", nil, nil)
	descPoolWait = prometheus.NewDesc("wasched_db_pool_acquire_wait_seconds_total",
		"Cumulative time spent waiting to acquire a connection.", nil, nil)
	descPoolEmpty = prometheus.NewDesc("wasched_db_pool_empty_acquire_total",
		"Cumulative acquires that had to wait for a connection.", nil, nil)
)

type dbSnapshot struct {
	queue     map[string]int64
	oldest    float64
	sessions  int64
	messages  map[string]int64
	schedules map[string]int64
}

type dbCollector struct {
	pool *pgxpool.Pool
	q    *sqlc.Queries
	ttl  time.Duration
	log  zerolog.Logger

	mu      sync.Mutex // serialises refreshes: concurrent scrapes trigger one
	snap    dbSnapshot
	fetched time.Time
}

// RegisterDBCollector registers the cached DB-state collector and the
// uncached pgxpool stats collector.
func (m *Metrics) RegisterDBCollector(pool *pgxpool.Pool, q *sqlc.Queries, ttl time.Duration, log zerolog.Logger) {
	m.Reg.MustRegister(&dbCollector{pool: pool, q: q, ttl: ttl, log: log})
}

func (c *dbCollector) Describe(ch chan<- *prometheus.Desc) {
	for _, d := range []*prometheus.Desc{
		descQueue, descOldest, descSessions, descMessages, descSchedules,
		descPoolConns, descPoolAcquire, descPoolWait, descPoolEmpty,
	} {
		ch <- d
	}
}

func (c *dbCollector) refresh() dbSnapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.fetched.IsZero() && time.Since(c.fetched) < c.ttl {
		return c.snap
	}
	ctx, cancel := context.WithTimeout(context.Background(), dbQueryTimeout)
	defer cancel()
	snap, err := c.query(ctx)
	if err != nil {
		c.log.Error().Err(err).Msg("metrics: db collector refresh failed, serving last good values")
		// Back off for one TTL so a broken DB isn't hammered by every scrape.
		c.fetched = time.Now()
		return c.snap
	}
	c.snap, c.fetched = snap, time.Now()
	return snap
}

func (c *dbCollector) query(ctx context.Context) (dbSnapshot, error) {
	s := dbSnapshot{queue: map[string]int64{}, messages: map[string]int64{}, schedules: map[string]int64{}}
	dq, err := c.q.CountDeliveriesByStatus(ctx)
	if err != nil {
		return s, err
	}
	for _, r := range dq {
		s.queue[string(r.Status)] = r.Count
	}
	if s.oldest, err = c.q.OldestDueAge(ctx); err != nil {
		return s, err
	}
	if s.sessions, err = c.q.CountActiveSessions(ctx); err != nil {
		return s, err
	}
	ms, err := c.q.CountMessagesByStatus(ctx)
	if err != nil {
		return s, err
	}
	for _, r := range ms {
		s.messages[string(r.Status)] = r.Count
	}
	sc, err := c.q.CountActiveSchedulesByKind(ctx)
	if err != nil {
		return s, err
	}
	for _, r := range sc {
		s.schedules[string(r.Kind)] = r.Count
	}
	return s, nil
}

func (c *dbCollector) Collect(ch chan<- prometheus.Metric) {
	s := c.refresh()
	gauge := func(d *prometheus.Desc, v float64, lv ...string) {
		ch <- prometheus.MustNewConstMetric(d, prometheus.GaugeValue, v, lv...)
	}
	for _, st := range []sqlc.DeliveryStatus{sqlc.DeliveryStatusPending, sqlc.DeliveryStatusRetry, sqlc.DeliveryStatusSending} {
		gauge(descQueue, float64(s.queue[string(st)]), string(st))
	}
	gauge(descOldest, s.oldest)
	gauge(descSessions, float64(s.sessions))
	for _, st := range sqlc.AllMessageStatusValues() {
		gauge(descMessages, float64(s.messages[string(st)]), string(st))
	}
	for _, k := range sqlc.AllScheduleKindValues() {
		gauge(descSchedules, float64(s.schedules[string(k)]), string(k))
	}

	ps := c.pool.Stat()
	gauge(descPoolConns, float64(ps.AcquiredConns()), "acquired")
	gauge(descPoolConns, float64(ps.IdleConns()), "idle")
	gauge(descPoolConns, float64(ps.ConstructingConns()), "constructing")
	gauge(descPoolConns, float64(ps.MaxConns()), "max")
	ch <- prometheus.MustNewConstMetric(descPoolAcquire, prometheus.CounterValue, float64(ps.AcquireCount()))
	ch <- prometheus.MustNewConstMetric(descPoolWait, prometheus.CounterValue, ps.AcquireDuration().Seconds())
	ch <- prometheus.MustNewConstMetric(descPoolEmpty, prometheus.CounterValue, float64(ps.EmptyAcquireCount()))
}
