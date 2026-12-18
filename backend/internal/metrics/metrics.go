// Package metrics owns the Prometheus registry and every s223_* metric.
// Components receive small typed structs and never touch label strings.
package metrics

import (
	"runtime"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
)

// BuildInfo is exported as s223_build_info.
type BuildInfo struct{ Version, Commit string }

// Delivery results (s223_deliveries_total{result}).
const (
	ResultSent     = "sent"
	ResultRetry    = "retry"
	ResultFailed   = "failed"
	ResultSkipped  = "skipped"
	ResultCanceled = "canceled"
)

// Delivery reasons (shared with the sender's classify function).
const (
	ReasonNone            = "none"
	ReasonTimeout         = "timeout"
	ReasonDisconnected    = "disconnected"
	ReasonRateLimited     = "rate_limited"
	ReasonServerError     = "server_error"
	ReasonNoPermission    = "no_permission"
	ReasonNotInGroup      = "not_in_group"
	ReasonGroupNotFound   = "group_not_found"
	ReasonNotLoggedIn     = "not_logged_in"
	ReasonForbidden       = "forbidden"
	ReasonMissedWindow    = "missed_window"
	ReasonAccountUnlinked = "account_unlinked"
	ReasonOther           = "other"
)

// Planner delivery statuses.
const (
	PlannedPending = "pending"
	PlannedSkipped = "skipped"
)

// WhatsApp events.
const (
	EventConnected        = "connected"
	EventDisconnected     = "disconnected"
	EventLoggedOut        = "logged_out"
	EventStreamReplaced   = "stream_replaced"
	EventTemporaryBan     = "temporary_ban"
	EventClientOutdated   = "client_outdated"
	EventKeepaliveTimeout = "keepalive_timeout"
)

// Pairing methods and results.
const (
	PairingQR       = "qr"
	PairingPhone    = "phone"
	PairingSuccess  = "success"
	PairingTimeout  = "timeout"
	PairingCanceled = "canceled"
	PairingError    = "error"
)

// Group sync triggers.
const (
	SyncConnect = "connect"
	SyncManual  = "manual"
	SyncEvent   = "event"
)

// Login results.
const (
	LoginSuccess        = "success"
	LoginBadCredentials = "bad_credentials"
	LoginRateLimited    = "rate_limited"
	LoginDisabled       = "disabled"
	LoginBackoff        = "backoff"
	LoginLocked         = "locked"
)

var (
	allReasons = []string{
		ReasonNone, ReasonTimeout, ReasonDisconnected, ReasonRateLimited, ReasonServerError,
		ReasonNoPermission, ReasonNotInGroup, ReasonGroupNotFound, ReasonNotLoggedIn,
		ReasonForbidden, ReasonMissedWindow, ReasonAccountUnlinked, ReasonOther,
	}
	retryableReasons = []string{
		ReasonTimeout, ReasonDisconnected, ReasonRateLimited, ReasonServerError, ReasonNotLoggedIn, ReasonOther,
	}
	allEvents = []string{
		EventConnected, EventDisconnected, EventLoggedOut, EventStreamReplaced,
		EventTemporaryBan, EventClientOutdated, EventKeepaliveTimeout,
	}
	pairingMethods = []string{PairingQR, PairingPhone}
	pairingResults = []string{PairingSuccess, PairingTimeout, PairingCanceled, PairingError}
	syncTriggers   = []string{SyncConnect, SyncManual, SyncEvent}
	loginResults   = []string{LoginSuccess, LoginBadCredentials, LoginRateLimited, LoginDisabled, LoginBackoff, LoginLocked}
)

// Metrics bundles the registry and all push-metric structs.
type Metrics struct {
	Reg     *prometheus.Registry
	Sender  *SenderMetrics
	Planner *PlannerMetrics
	WA      *WAMetrics
	RPC     *RPCMetrics
	Auth    *AuthMetrics
}

// New creates a dedicated registry with Go/process collectors, build info and
// every push metric, with all closed label sets pre-initialised.
func New(b BuildInfo) *Metrics {
	reg := prometheus.NewRegistry()
	reg.MustRegister(collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))

	info := prometheus.NewGauge(prometheus.GaugeOpts{
		Name:        "s223_build_info",
		Help:        "Build information; always 1.",
		ConstLabels: prometheus.Labels{"version": b.Version, "commit": b.Commit, "go": runtime.Version()},
	})
	info.Set(1)
	reg.MustRegister(info)

	return &Metrics{
		Reg:     reg,
		Sender:  newSenderMetrics(reg),
		Planner: newPlannerMetrics(reg),
		WA:      newWAMetrics(reg),
		RPC:     newRPCMetrics(reg),
		Auth:    newAuthMetrics(reg),
	}
}

func sec(d time.Duration) float64 { return d.Seconds() }

func okErr(ok bool) string {
	if ok {
		return "ok"
	}
	return "error"
}

// SenderMetrics instruments the delivery sender.
type SenderMetrics struct {
	Deliveries   *prometheus.CounterVec   // result, reason
	SendDuration *prometheus.HistogramVec // result
	Lag          prometheus.Histogram
	Attempts     prometheus.Histogram
}

func newSenderMetrics(reg prometheus.Registerer) *SenderMetrics {
	s := &SenderMetrics{
		Deliveries: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "s223_deliveries_total", Help: "Delivery outcomes by result and reason.",
		}, []string{"result", "reason"}),
		SendDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "s223_send_duration_seconds", Help: "Duration of the WhatsApp send call.",
			Buckets: []float64{0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60, 90},
		}, []string{"result"}),
		Lag: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name: "s223_delivery_lag_seconds", Help: "sent_at minus scheduled_for for sent deliveries.",
			Buckets: []float64{1, 5, 15, 30, 60, 120, 300, 600, 1800},
		}),
		Attempts: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name: "s223_delivery_attempts", Help: "Attempts used by a delivery at terminal state.",
			Buckets: []float64{1, 2, 3, 4, 5, 6},
		}),
	}
	reg.MustRegister(s.Deliveries, s.SendDuration, s.Lag, s.Attempts)

	s.Deliveries.WithLabelValues(ResultSent, ReasonNone)
	for _, r := range retryableReasons {
		s.Deliveries.WithLabelValues(ResultRetry, r)
	}
	for _, r := range allReasons {
		s.Deliveries.WithLabelValues(ResultFailed, r)
	}
	s.Deliveries.WithLabelValues(ResultSkipped, ReasonMissedWindow)
	s.Deliveries.WithLabelValues(ResultCanceled, ReasonAccountUnlinked)
	s.Deliveries.WithLabelValues(ResultCanceled, ReasonNone)
	s.SendDuration.WithLabelValues("ok")
	s.SendDuration.WithLabelValues("error")
	return s
}

// Observe counts one delivery outcome.
func (s *SenderMetrics) Observe(result, reason string) {
	s.Deliveries.WithLabelValues(result, reason).Inc()
}

// ObserveSend records the duration of a send call.
func (s *SenderMetrics) ObserveSend(ok bool, d time.Duration) {
	s.SendDuration.WithLabelValues(okErr(ok)).Observe(sec(d))
}

// ObserveLag records sent_at - scheduled_for.
func (s *SenderMetrics) ObserveLag(d time.Duration) { s.Lag.Observe(sec(d)) }

// ObserveAttempts records the attempts used at terminal state.
func (s *SenderMetrics) ObserveAttempts(n int) { s.Attempts.Observe(float64(n)) }

// PlannerMetrics instruments the planner loop.
type PlannerMetrics struct {
	Runs         *prometheus.CounterVec // result
	Duration     prometheus.Histogram
	CreatedTotal *prometheus.CounterVec // status
	LastSuccess  prometheus.Gauge
}

func newPlannerMetrics(reg prometheus.Registerer) *PlannerMetrics {
	p := &PlannerMetrics{
		Runs: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "s223_planner_runs_total", Help: "Planner loop iterations by result.",
		}, []string{"result"}),
		Duration: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name: "s223_planner_duration_seconds", Help: "Planner iteration duration.",
			Buckets: prometheus.DefBuckets,
		}),
		CreatedTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "s223_planner_deliveries_created_total", Help: "Deliveries inserted by the planner.",
		}, []string{"status"}),
		LastSuccess: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "s223_planner_last_success_timestamp_seconds", Help: "Unix time of the last successful planner commit.",
		}),
	}
	reg.MustRegister(p.Runs, p.Duration, p.CreatedTotal, p.LastSuccess)
	p.Runs.WithLabelValues("ok")
	p.Runs.WithLabelValues("error")
	p.CreatedTotal.WithLabelValues(PlannedPending)
	p.CreatedTotal.WithLabelValues(PlannedSkipped)
	return p
}

// ObserveRun records one planner iteration.
func (p *PlannerMetrics) ObserveRun(ok bool, d time.Duration) {
	p.Runs.WithLabelValues(okErr(ok)).Inc()
	p.Duration.Observe(sec(d))
}

// Created counts one inserted delivery row (PlannedPending or PlannedSkipped).
func (p *PlannerMetrics) Created(status string) { p.CreatedTotal.WithLabelValues(status).Inc() }

// MarkSuccess sets the dead-man-switch timestamp.
func (p *PlannerMetrics) MarkSuccess(t time.Time) { p.LastSuccess.Set(float64(t.UnixNano()) / 1e9) }

// WAMetrics instruments the WhatsApp manager.
type WAMetrics struct {
	Events         *prometheus.CounterVec // event
	PairingTotal   *prometheus.CounterVec // method, result
	GroupSyncTotal *prometheus.CounterVec // result, trigger
	SyncDuration   prometheus.Histogram
}

func newWAMetrics(reg prometheus.Registerer) *WAMetrics {
	w := &WAMetrics{
		Events: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "s223_wa_events_total", Help: "WhatsApp connection events.",
		}, []string{"event"}),
		PairingTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "s223_wa_pairing_total", Help: "Pairing attempts by method and result.",
		}, []string{"method", "result"}),
		GroupSyncTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "s223_wa_group_sync_total", Help: "Group syncs by result and trigger.",
		}, []string{"result", "trigger"}),
		SyncDuration: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name: "s223_wa_group_sync_duration_seconds", Help: "Group sync duration.",
			Buckets: prometheus.DefBuckets,
		}),
	}
	reg.MustRegister(w.Events, w.PairingTotal, w.GroupSyncTotal, w.SyncDuration)
	for _, e := range allEvents {
		w.Events.WithLabelValues(e)
	}
	for _, m := range pairingMethods {
		for _, r := range pairingResults {
			w.PairingTotal.WithLabelValues(m, r)
		}
	}
	for _, t := range syncTriggers {
		w.GroupSyncTotal.WithLabelValues("ok", t)
		w.GroupSyncTotal.WithLabelValues("error", t)
	}
	return w
}

// Event counts a WhatsApp event.
func (w *WAMetrics) Event(name string) { w.Events.WithLabelValues(name).Inc() }

// Pairing counts a pairing outcome.
func (w *WAMetrics) Pairing(method, result string) {
	w.PairingTotal.WithLabelValues(method, result).Inc()
}

// GroupSync records a finished group sync.
func (w *WAMetrics) GroupSync(trigger string, ok bool, d time.Duration) {
	w.GroupSyncTotal.WithLabelValues(okErr(ok), trigger).Inc()
	w.SyncDuration.Observe(sec(d))
}

// AuthMetrics instruments authentication.
type AuthMetrics struct {
	Logins   *prometheus.CounterVec // result
	Lockouts prometheus.Counter
}

func newAuthMetrics(reg prometheus.Registerer) *AuthMetrics {
	a := &AuthMetrics{Logins: prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "s223_auth_logins_total", Help: "Login attempts by result.",
	}, []string{"result"})}
	a.Lockouts = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "s223_auth_lockouts_total", Help: "Accounts locked after too many failed logins.",
	})
	reg.MustRegister(a.Logins, a.Lockouts)
	for _, r := range loginResults {
		a.Logins.WithLabelValues(r)
	}
	return a
}

// Login counts a login attempt.
func (a *AuthMetrics) Login(result string) { a.Logins.WithLabelValues(result).Inc() }

// Lockout counts an account that was just locked.
func (a *AuthMetrics) Lockout() { a.Lockouts.Inc() }
