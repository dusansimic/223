package rpc_test

import (
	"context"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"testing"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/dusan/wasched/backend/internal/auth"
	"github.com/dusan/wasched/backend/internal/db"
	"github.com/dusan/wasched/backend/internal/db/sqlc"
	wv1 "github.com/dusan/wasched/backend/internal/gen/wasched/v1"
	"github.com/dusan/wasched/backend/internal/gen/wasched/v1/waschedv1connect"
	"github.com/dusan/wasched/backend/internal/metrics"
	"github.com/dusan/wasched/backend/internal/rpc"
)

const testPassword = "correct horse battery"

type env struct {
	q   *sqlc.Queries
	m   *metrics.Metrics
	url string
	ts  *httptest.Server
}

type originRT struct{ origin string }

func (o originRT) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Origin", o.origin)
	return http.DefaultTransport.RoundTrip(r)
}

func setup(t *testing.T, publicOrigin string) *env {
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

	q := sqlc.New(pool)
	m := metrics.New(metrics.BuildInfo{})
	store := auth.NewStore(q, false)
	val, err := rpc.ValidationInterceptor()
	require.NoError(t, err)
	server := connect.NewServer(m.Interceptor(), val, auth.NewInterceptor(store, publicOrigin).ServerInterceptor())
	waschedv1connect.RegisterAuthServiceHandler(server, rpc.NewAuthService(q, store, m.Auth))
	waschedv1connect.RegisterAdminServiceHandler(server, rpc.NewAdminService(q))
	mux := http.NewServeMux()
	connecthttp.Mount(mux, server, connecthttp.WithRequireConnectProtocolHeader())
	trust, err := auth.ParseTrustedProxies(nil)
	require.NoError(t, err)
	ts := httptest.NewServer(auth.ClientInfoMiddleware(trust, mux))
	t.Cleanup(ts.Close)
	return &env{q: q, m: m, url: ts.URL, ts: ts}
}

func (e *env) addUser(t *testing.T, name string, admin bool) sqlc.User {
	t.Helper()
	h, err := auth.HashPassword(testPassword)
	require.NoError(t, err)
	u, err := e.q.CreateUser(context.Background(), sqlc.CreateUserParams{Username: name, PasswordHash: h, IsAdmin: admin})
	require.NoError(t, err)
	return u
}

func (e *env) httpClient(t *testing.T, rt http.RoundTripper) *http.Client {
	jar, err := cookiejar.New(nil)
	require.NoError(t, err)
	return &http.Client{Jar: jar, Transport: rt}
}

func (e *env) clients(hc *http.Client) (waschedv1connect.AuthServiceClient, waschedv1connect.AdminServiceClient) {
	c := connect.NewClient(connecthttp.NewTransport(hc, e.url))
	return waschedv1connect.NewAuthServiceClient(c), waschedv1connect.NewAdminServiceClient(c)
}

func login(t *testing.T, ac waschedv1connect.AuthServiceClient, name string) {
	t.Helper()
	res, err := ac.Login(context.Background(), &wv1.LoginRequest{Username: name, Password: testPassword})
	require.NoError(t, err)
	require.Equal(t, name, res.GetUser().GetUsername())
}

func TestAuthFlow(t *testing.T) {
	e := setup(t, "")
	ctx := context.Background()
	e.addUser(t, "alice", false)
	e.addUser(t, "root", true)
	ac, adm := e.clients(e.httpClient(t, nil))

	// Unauthenticated.
	_, err := ac.Me(ctx, &wv1.MeRequest{})
	require.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))

	// Login sets cookie; Me works.
	login(t, ac, "alice")
	me, err := ac.Me(ctx, &wv1.MeRequest{})
	require.NoError(t, err)
	require.Equal(t, "alice", me.GetUser().GetUsername())
	require.Equal(t, 1.0, testutil.ToFloat64(e.m.Auth.Logins.WithLabelValues(metrics.LoginSuccess)))

	// Non-admin on AdminService.
	_, err = adm.ListUsers(ctx, &wv1.ListUsersRequest{})
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))

	// Validation.
	_, err = ac.UpdateSettings(ctx, &wv1.UpdateSettingsRequest{Timezone: ""})
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	_, err = ac.UpdateSettings(ctx, &wv1.UpdateSettingsRequest{Timezone: "Mars/Olympus"})
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	up, err := ac.UpdateSettings(ctx, &wv1.UpdateSettingsRequest{Timezone: "Europe/Berlin"})
	require.NoError(t, err)
	require.Equal(t, "Europe/Berlin", up.GetUser().GetTimezone())

	// Sessions list/revoke.
	ls, err := ac.ListMySessions(ctx, &wv1.ListMySessionsRequest{})
	require.NoError(t, err)
	require.Len(t, ls.GetSessions(), 1)
	require.True(t, ls.GetSessions()[0].GetCurrent())
	_, err = ac.RevokeMySession(ctx, &wv1.RevokeMySessionRequest{Id: "00000000000000000000000000000000"})
	require.Equal(t, connect.CodeNotFound, connect.CodeOf(err))

	// Revoked session -> Unauthenticated.
	prefix, ok := auth.ParsePublicID(ls.GetSessions()[0].GetId())
	require.True(t, ok)
	n, err := e.q.DeleteSessionByPrefix(ctx, prefix)
	require.NoError(t, err)
	require.EqualValues(t, 1, n)
	_, err = ac.Me(ctx, &wv1.MeRequest{})
	require.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))

	// Logout.
	login(t, ac, "alice")
	_, err = ac.Logout(ctx, &wv1.LogoutRequest{})
	require.NoError(t, err)
	_, err = ac.Me(ctx, &wv1.MeRequest{})
	require.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))

	// Admin flows.
	aac, aadm := e.clients(e.httpClient(t, nil))
	login(t, aac, "root")
	users, err := aadm.ListUsers(ctx, &wv1.ListUsersRequest{})
	require.NoError(t, err)
	require.Len(t, users.GetUsers(), 2)
	require.Equal(t, wv1.AccountStatus_ACCOUNT_STATUS_UNLINKED, users.GetUsers()[0].GetWaStatus())
	cu, err := aadm.CreateUser(ctx, &wv1.CreateUserRequest{Username: "carol", Password: testPassword})
	require.NoError(t, err)
	_, err = aadm.CreateUser(ctx, &wv1.CreateUserRequest{Username: "carol", Password: testPassword})
	require.Equal(t, connect.CodeAlreadyExists, connect.CodeOf(err))
	_, err = aadm.CreateUser(ctx, &wv1.CreateUserRequest{Username: "Bad Name", Password: testPassword})
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	_, err = aadm.SetUserDisabled(ctx, &wv1.SetUserDisabledRequest{UserId: "999999", Disabled: true})
	require.Equal(t, connect.CodeNotFound, connect.CodeOf(err))

	// Disabling kills sessions and blocks login.
	cac, _ := e.clients(e.httpClient(t, nil))
	login(t, cac, "carol")
	_, err = aadm.SetUserDisabled(ctx, &wv1.SetUserDisabledRequest{UserId: cu.GetUser().GetId(), Disabled: true})
	require.NoError(t, err)
	_, err = cac.Me(ctx, &wv1.MeRequest{})
	require.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))
	_, err = cac.Login(ctx, &wv1.LoginRequest{Username: "carol", Password: testPassword})
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	require.Equal(t, 1.0, testutil.ToFloat64(e.m.Auth.Logins.WithLabelValues(metrics.LoginDisabled)))

	// Admin cannot disable self.
	rootMe, err := aac.Me(ctx, &wv1.MeRequest{})
	require.NoError(t, err)
	_, err = aadm.SetUserDisabled(ctx, &wv1.SetUserDisabledRequest{UserId: rootMe.GetUser().GetId(), Disabled: true})
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))

	// Admin revokes another user's session by public ID.
	login(t, ac, "alice")
	sl, err := aadm.ListSessions(ctx, &wv1.ListSessionsRequest{})
	require.NoError(t, err)
	var aliceSession string
	for _, s := range sl.GetSessions() {
		if s.GetUsername() == "alice" {
			aliceSession = s.GetId()
		}
	}
	require.NotEmpty(t, aliceSession)
	_, err = aadm.RevokeSession(ctx, &wv1.RevokeSessionRequest{Id: aliceSession})
	require.NoError(t, err)
	_, err = ac.Me(ctx, &wv1.MeRequest{})
	require.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))
}

func TestChangePasswordRevokesOthers(t *testing.T) {
	e := setup(t, "")
	ctx := context.Background()
	e.addUser(t, "alice", false)
	a1, _ := e.clients(e.httpClient(t, nil))
	a2, _ := e.clients(e.httpClient(t, nil))
	login(t, a1, "alice")
	login(t, a2, "alice")

	_, err := a1.ChangePassword(ctx, &wv1.ChangePasswordRequest{OldPassword: "wrong wrong wrong", NewPassword: "another long password"})
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	_, err = a1.ChangePassword(ctx, &wv1.ChangePasswordRequest{OldPassword: testPassword, NewPassword: "short"})
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	_, err = a1.ChangePassword(ctx, &wv1.ChangePasswordRequest{OldPassword: testPassword, NewPassword: "another long password"})
	require.NoError(t, err)

	_, err = a1.Me(ctx, &wv1.MeRequest{})
	require.NoError(t, err)
	_, err = a2.Me(ctx, &wv1.MeRequest{})
	require.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))
}

func TestOriginCheck(t *testing.T) {
	e := setup(t, "https://wasched.example")
	ctx := context.Background()
	e.addUser(t, "alice", false)

	bad, _ := e.clients(e.httpClient(t, originRT{"https://evil.example"}))
	_, err := bad.Login(ctx, &wv1.LoginRequest{Username: "alice", Password: testPassword})
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))

	good, _ := e.clients(e.httpClient(t, originRT{"https://wasched.example"}))
	login(t, good, "alice")
	_, err = good.Me(ctx, &wv1.MeRequest{})
	require.NoError(t, err)

	none, _ := e.clients(e.httpClient(t, nil)) // no Origin header at all
	login(t, none, "alice")
}

func TestLoginRateLimit(t *testing.T) {
	e := setup(t, "")
	ctx := context.Background()
	e.addUser(t, "alice", false)
	ac, _ := e.clients(e.httpClient(t, nil))

	for range 5 {
		_, err := ac.Login(ctx, &wv1.LoginRequest{Username: "alice", Password: "wrong password"})
		require.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))
	}
	// Even the right password is now throttled.
	_, err := ac.Login(ctx, &wv1.LoginRequest{Username: "alice", Password: testPassword})
	require.Equal(t, connect.CodeResourceExhausted, connect.CodeOf(err))
	require.Equal(t, 5.0, testutil.ToFloat64(e.m.Auth.Logins.WithLabelValues(metrics.LoginBadCredentials)))
	require.Equal(t, 1.0, testutil.ToFloat64(e.m.Auth.Logins.WithLabelValues(metrics.LoginRateLimited)))
}

func TestUnknownUserBadCredentials(t *testing.T) {
	e := setup(t, "")
	ac, _ := e.clients(e.httpClient(t, nil))
	_, err := ac.Login(context.Background(), &wv1.LoginRequest{Username: "ghost", Password: "whatever"})
	require.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))
}
