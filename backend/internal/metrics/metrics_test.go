package metrics_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"

	wasv1 "github.com/dusan/wasched/backend/internal/gen/wasched/v1"
	"github.com/dusan/wasched/backend/internal/gen/wasched/v1/waschedv1connect"
	"github.com/dusan/wasched/backend/internal/metrics"
)

func newM() *metrics.Metrics { return metrics.New(metrics.BuildInfo{Version: "v1", Commit: "abc"}) }

func TestLint(t *testing.T) {
	m := newM()
	m.RegisterWACollector(fakeSource{})
	problems, err := testutil.GatherAndLint(m.Reg)
	require.NoError(t, err)
	require.Empty(t, problems)
}

func TestSenderHelpers(t *testing.T) {
	m := newM()
	s := m.Sender
	require.Zero(t, testutil.ToFloat64(s.Deliveries.WithLabelValues("sent", "none")))
	s.Observe(metrics.ResultSent, metrics.ReasonNone)
	s.Observe(metrics.ResultRetry, metrics.ReasonTimeout)
	require.Equal(t, 1.0, testutil.ToFloat64(s.Deliveries.WithLabelValues("sent", "none")))
	s.ObserveSend(true, time.Second)
	s.ObserveLag(2 * time.Second)
	s.ObserveAttempts(2)
	require.NoError(t, testutil.CollectAndCompare(s.Attempts, strings.NewReader(`
# HELP wasched_delivery_attempts Attempts used by a delivery at terminal state.
# TYPE wasched_delivery_attempts histogram
wasched_delivery_attempts_bucket{le="1"} 0
wasched_delivery_attempts_bucket{le="2"} 1
wasched_delivery_attempts_bucket{le="3"} 1
wasched_delivery_attempts_bucket{le="4"} 1
wasched_delivery_attempts_bucket{le="5"} 1
wasched_delivery_attempts_bucket{le="6"} 1
wasched_delivery_attempts_bucket{le="+Inf"} 1
wasched_delivery_attempts_sum 2
wasched_delivery_attempts_count 1
`)))
	require.Equal(t, 1, testutil.CollectAndCount(s.Lag))
	require.Equal(t, 2, testutil.CollectAndCount(s.SendDuration))
}

func TestPlannerWAAuthHelpers(t *testing.T) {
	m := newM()
	m.Planner.ObserveRun(true, time.Millisecond)
	m.Planner.ObserveRun(false, time.Millisecond)
	m.Planner.Created(metrics.PlannedSkipped)
	now := time.Unix(1700000000, 0)
	m.Planner.MarkSuccess(now)
	require.Equal(t, 1.0, testutil.ToFloat64(m.Planner.Runs.WithLabelValues("error")))
	require.Equal(t, 1.0, testutil.ToFloat64(m.Planner.CreatedTotal.WithLabelValues("skipped")))
	require.Equal(t, 1700000000.0, testutil.ToFloat64(m.Planner.LastSuccess))

	m.WA.Event(metrics.EventLoggedOut)
	m.WA.Pairing(metrics.PairingQR, metrics.PairingSuccess)
	m.WA.GroupSync(metrics.SyncManual, true, time.Second)
	require.Equal(t, 1.0, testutil.ToFloat64(m.WA.Events.WithLabelValues("logged_out")))
	require.Equal(t, 1.0, testutil.ToFloat64(m.WA.PairingTotal.WithLabelValues("qr", "success")))
	require.Equal(t, 1.0, testutil.ToFloat64(m.WA.GroupSyncTotal.WithLabelValues("ok", "manual")))

	m.Auth.Login(metrics.LoginBadCredentials)
	require.Equal(t, 1.0, testutil.ToFloat64(m.Auth.Logins.WithLabelValues("bad_credentials")))
}

func TestPreinitSeries(t *testing.T) {
	m := newM()
	// 1 sent + 6 retry + 13 failed + 1 skipped + 2 canceled
	require.Equal(t, 23, testutil.CollectAndCount(m.Sender.Deliveries))
	require.Equal(t, 7, testutil.CollectAndCount(m.WA.Events))
	require.Equal(t, 8, testutil.CollectAndCount(m.WA.PairingTotal))
	require.Equal(t, 4, testutil.CollectAndCount(m.Auth.Logins))
}

type fakeSource struct{}

func (fakeSource) StatusCounts() map[string]int { return map[string]int{"connected": 3, "banned": 1} }

func TestWACollector(t *testing.T) {
	m := newM()
	m.RegisterWACollector(fakeSource{})
	require.NoError(t, testutil.GatherAndCompare(m.Reg, strings.NewReader(`
# HELP wasched_wa_accounts WhatsApp accounts by status.
# TYPE wasched_wa_accounts gauge
wasched_wa_accounts{status="banned"} 1
wasched_wa_accounts{status="connected"} 3
wasched_wa_accounts{status="connecting"} 0
wasched_wa_accounts{status="disconnected"} 0
wasched_wa_accounts{status="logged_out"} 0
wasched_wa_accounts{status="pairing"} 0
wasched_wa_accounts{status="unlinked"} 0
`), "wasched_wa_accounts"))
}

type authSvc struct {
	waschedv1connect.UnimplementedAuthServiceHandler
}

func TestInterceptor(t *testing.T) {
	m := newM()
	server := connect.NewServer(m.Interceptor())
	waschedv1connect.RegisterAuthServiceHandler(server, authSvc{})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, server)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)

	client := waschedv1connect.NewAuthServiceClient(connect.NewClient(connecthttp.NewTransport(ts.Client(), ts.URL)))
	_, err := client.Me(context.Background(), &wasv1.MeRequest{})
	require.Equal(t, connect.CodeUnimplemented, connect.CodeOf(err))

	require.Equal(t, 1.0, testutil.ToFloat64(m.RPC.Requests.WithLabelValues(waschedv1connect.AuthServiceMeProcedure, "unimplemented")))
	require.Equal(t, 1, testutil.CollectAndCount(m.RPC.Duration))
}

func TestServe(t *testing.T) {
	m := newM()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- m.Serve(ctx, "127.0.0.1:19090", zerolog.Nop()) }()
	var body string
	require.Eventually(t, func() bool {
		resp, err := http.Get("http://127.0.0.1:19090/metrics") //nolint:noctx // test
		if err != nil {
			return false
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		body = string(b)
		return resp.StatusCode == 200
	}, 3*time.Second, 50*time.Millisecond)
	require.Contains(t, body, "wasched_build_info")
	cancel()
	require.NoError(t, <-done)
}
