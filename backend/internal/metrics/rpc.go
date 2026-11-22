package metrics

import (
	"context"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/prometheus/client_golang/prometheus"
)

// RPCMetrics instruments the Connect API.
type RPCMetrics struct {
	Requests      *prometheus.CounterVec   // procedure, code
	Duration      *prometheus.HistogramVec // procedure
	StreamsActive *prometheus.GaugeVec     // procedure
}

func newRPCMetrics(reg prometheus.Registerer) *RPCMetrics {
	r := &RPCMetrics{
		Requests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "wasched_rpc_requests_total", Help: "RPCs by procedure and Connect code (ok on success).",
		}, []string{"procedure", "code"}),
		Duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "wasched_rpc_duration_seconds", Help: "Unary RPC duration.", Buckets: prometheus.DefBuckets,
		}, []string{"procedure"}),
		StreamsActive: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "wasched_rpc_streams_active", Help: "Currently open server streams.",
		}, []string{"procedure"}),
	}
	reg.MustRegister(r.Requests, r.Duration, r.StreamsActive)
	return r
}

func codeLabel(err error) string {
	if err == nil {
		return "ok"
	}
	return connect.CodeOf(err).String()
}

// Interceptor returns a server interceptor recording request counts, unary
// durations and active streams. Only registered procedures reach it, so the
// procedure label set is closed.
func (m *Metrics) Interceptor() connect.ServerInterceptor {
	r := m.RPC
	return func(next connect.ServerFunc) connect.ServerFunc {
		return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
			proc := spec.Procedure
			if spec.StreamType == connect.StreamTypeUnary {
				start := time.Now()
				err := next(ctx, spec, stream)
				r.Duration.WithLabelValues(proc).Observe(time.Since(start).Seconds())
				r.Requests.WithLabelValues(proc, codeLabel(err)).Inc()
				return err
			}
			g := r.StreamsActive.WithLabelValues(proc)
			g.Inc()
			defer g.Dec()
			err := next(ctx, spec, stream)
			r.Requests.WithLabelValues(proc, codeLabel(err)).Inc()
			return err
		}
	}
}
