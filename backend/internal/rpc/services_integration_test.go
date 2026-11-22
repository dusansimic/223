package rpc_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/dusan/wasched/backend/internal/auth"
	"github.com/dusan/wasched/backend/internal/db"
	"github.com/dusan/wasched/backend/internal/db/sqlc"
	wv1 "github.com/dusan/wasched/backend/internal/gen/wasched/v1"
	"github.com/dusan/wasched/backend/internal/gen/wasched/v1/waschedv1connect"
	"github.com/dusan/wasched/backend/internal/rpc"
	"github.com/dusan/wasched/backend/internal/wa"
)

var fixedNow = time.Date(2026, 6, 1, 8, 0, 0, 0, time.UTC) // Monday

type fakeWA struct {
	mu        sync.Mutex
	events    []wa.PairingEvent
	startErr  error
	syncErr   error
	status    string
	unlinked  int
	idCounter int
}

func (f *fakeWA) pairing() (<-chan wa.PairingEvent, error) {
	if f.startErr != nil {
		return nil, f.startErr
	}
	ch := make(chan wa.PairingEvent, len(f.events))
	for _, e := range f.events {
		ch <- e
	}
	close(ch)
	return ch, nil
}

func (f *fakeWA) StartQRPairing(context.Context, int64) (<-chan wa.PairingEvent, error) {
	return f.pairing()
}

func (f *fakeWA) StartPhonePairing(context.Context, int64, string) (<-chan wa.PairingEvent, error) {
	return f.pairing()
}

func (f *fakeWA) Unlink(context.Context, int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.unlinked++
	return nil
}

func (f *fakeWA) SyncGroups(context.Context, int64, string) (int, error) { return 7, f.syncErr }

func (f *fakeWA) Status(int64) (string, string, bool) {
	return f.status, "live", f.status != ""
}

func (f *fakeWA) NewMessageID(int64) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.idCounter++
	return "FAKE" + string(rune('A'+f.idCounter))
}

type kicks struct {
	mu       sync.Mutex
	planner  int
	accounts []int64
}

func (k *kicks) Kick() {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.planner++
}

type senderKick struct{ k *kicks }

func (s senderKick) Kick(id int64) {
	s.k.mu.Lock()
	defer s.k.mu.Unlock()
	s.k.accounts = append(s.k.accounts, id)
}

type app struct {
	pool  *pgxpool.Pool
	q     *sqlc.Queries
	url   string
	wa    *fakeWA
	kicks *kicks
}

func newApp(t *testing.T) *app {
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
	a := &app{pool: pool, q: q, wa: &fakeWA{}, kicks: &kicks{}}
	store := auth.NewStore(q, false)
	val, err := rpc.ValidationInterceptor()
	require.NoError(t, err)
	server := connect.NewServer(val, auth.NewInterceptor(store, "").ServerInterceptor())
	waschedv1connect.RegisterAuthServiceHandler(server, rpc.NewAuthService(q, store, nil))
	waschedv1connect.RegisterWhatsAppServiceHandler(server, rpc.NewWhatsAppService(q, a.wa))
	waschedv1connect.RegisterGroupServiceHandler(server, rpc.NewGroupService(q))
	ms := rpc.NewMessageService(pool, q, a.wa, a.kicks, senderKick{a.kicks})
	ms.SetClock(func() time.Time { return fixedNow })
	waschedv1connect.RegisterMessageServiceHandler(server, ms)
	ds := rpc.NewDeliveryService(q, a.wa, senderKick{a.kicks})
	ds.SetClock(func() time.Time { return fixedNow })
	waschedv1connect.RegisterDeliveryServiceHandler(server, ds)
	mux := http.NewServeMux()
	connecthttp.Mount(mux, server, connecthttp.WithRequireConnectProtocolHeader())
	trust, err := auth.ParseTrustedProxies(nil)
	require.NoError(t, err)
	ts := httptest.NewServer(auth.ClientInfoMiddleware(trust, mux))
	t.Cleanup(ts.Close)
	a.url = ts.URL
	return a
}

type user struct {
	u      sqlc.User
	acc    sqlc.WaAccount
	msg    waschedv1connect.MessageServiceClient
	groups waschedv1connect.GroupServiceClient
	wa     waschedv1connect.WhatsAppServiceClient
	del    waschedv1connect.DeliveryServiceClient
}

func (a *app) newUser(t *testing.T, name string) *user {
	t.Helper()
	ctx := context.Background()
	h, err := auth.HashPassword(testPassword)
	require.NoError(t, err)
	u, err := a.q.CreateUser(ctx, sqlc.CreateUserParams{Username: name, PasswordHash: h})
	require.NoError(t, err)
	acc, err := a.q.GetOrCreateAccountForUser(ctx, u.ID)
	require.NoError(t, err)
	jar, err := cookiejar.New(nil)
	require.NoError(t, err)
	c := connect.NewClient(connecthttp.NewTransport(&http.Client{Jar: jar}, a.url))
	login(t, waschedv1connect.NewAuthServiceClient(c), name)
	return &user{
		u: u, acc: acc,
		msg: waschedv1connect.NewMessageServiceClient(c), groups: waschedv1connect.NewGroupServiceClient(c),
		wa: waschedv1connect.NewWhatsAppServiceClient(c), del: waschedv1connect.NewDeliveryServiceClient(c),
	}
}

func (a *app) group(t *testing.T, acc int64, jid, name string, announce, admin bool, left bool) {
	t.Helper()
	ctx := context.Background()
	require.NoError(t, a.q.UpsertGroup(ctx, sqlc.UpsertGroupParams{
		AccountID: acc, Jid: jid, Name: name, IsAnnounce: announce, SelfIsAdmin: admin,
	}))
	if left {
		require.NoError(t, a.q.MarkGroupLeft(ctx, sqlc.MarkGroupLeftParams{AccountID: acc, Jid: jid}))
	}
}

func weeklyRule() *wv1.ScheduleRule {
	return &wv1.ScheduleRule{
		Kind: wv1.ScheduleKind_SCHEDULE_KIND_WEEKLY, Timezone: "Europe/Belgrade",
		Times:    []*wv1.LocalTime{{Hour: 9, Minute: 30}},
		Weekdays: []int32{1, 4},
	}
}

func TestMessageService(t *testing.T) {
	a := newApp(t)
	ctx := context.Background()
	alice, bob := a.newUser(t, "alice"), a.newUser(t, "bob")
	a.group(t, alice.acc.ID, "g1@g.us", "Group One", false, false, false)
	a.group(t, alice.acc.ID, "g2@g.us", "Group Two", false, false, false)
	a.group(t, alice.acc.ID, "ann@g.us", "Announce", true, false, false)
	a.group(t, alice.acc.ID, "adm@g.us", "Announce Admin", true, true, false)
	a.group(t, alice.acc.ID, "left@g.us", "Left", false, false, true)

	cm, err := alice.msg.CreateMessage(ctx, &wv1.CreateMessageRequest{Title: "Hello", Body: "Body"})
	require.NoError(t, err)
	mid := cm.GetMessage().GetId()
	require.Equal(t, wv1.MessageStatus_MESSAGE_STATUS_DRAFT, cm.GetMessage().GetStatus(), "draft")

	// Targets: only joined, sendable groups.
	for _, jid := range []string{"ann@g.us", "left@g.us", "nope@g.us"} {
		_, err = alice.msg.AddTargets(ctx, &wv1.AddTargetsRequest{MessageId: mid, GroupJids: []string{jid}})
		require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err), jid)
		require.Contains(t, err.Error(), jid)
	}
	at, err := alice.msg.AddTargets(ctx, &wv1.AddTargetsRequest{MessageId: mid, GroupJids: []string{"g1@g.us", "g2@g.us", "adm@g.us"}})
	require.NoError(t, err)
	require.Len(t, at.GetTargets(), 3)
	again, err := alice.msg.AddTargets(ctx, &wv1.AddTargetsRequest{MessageId: mid, GroupJids: []string{"g1@g.us"}})
	require.NoError(t, err)
	require.Len(t, again.GetTargets(), 1)
	require.Equal(t, "g1@g.us", again.GetTargets()[0].GetGroup().GetJid())
	var t1, t2 string
	for _, tg := range at.GetTargets() {
		switch tg.GetGroup().GetJid() {
		case "g1@g.us":
			t1 = tg.GetId()
		case "g2@g.us":
			t2 = tg.GetId()
		}
	}

	_, err = alice.msg.SetMessageStatus(ctx, &wv1.SetMessageStatusRequest{Id: mid, Status: wv1.MessageStatus_MESSAGE_STATUS_DRAFT})
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err), "cannot set draft")

	// Activation precondition.
	_, err = alice.msg.SetMessageStatus(ctx, &wv1.SetMessageStatusRequest{Id: mid, Status: wv1.MessageStatus_MESSAGE_STATUS_ACTIVE})
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))

	// Rule validation.
	bad := weeklyRule()
	bad.Weekdays = nil
	_, err = alice.msg.CreateSchedule(ctx, &wv1.CreateScheduleRequest{TargetId: t1, Rule: bad})
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	require.Contains(t, err.Error(), "weekdays")
	bad = weeklyRule()
	bad.Timezone = "Mars/Olympus"
	_, err = alice.msg.CreateSchedule(ctx, &wv1.CreateScheduleRequest{TargetId: t1, Rule: bad})
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	_, err = alice.msg.CreateSchedule(ctx, &wv1.CreateScheduleRequest{TargetId: t1, Rule: &wv1.ScheduleRule{
		Kind: wv1.ScheduleKind_SCHEDULE_KIND_ONCE, Timezone: "UTC", OnceAt: timestamppb.New(fixedNow.Add(-time.Hour)),
	}})
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))

	// Create schedule: next_run_at = Mon 09:30 Belgrade (CEST, UTC+2) = 07:30 UTC, already past 08:00 -> Thu.
	cs, err := alice.msg.CreateSchedule(ctx, &wv1.CreateScheduleRequest{TargetId: t1, Rule: weeklyRule()})
	require.NoError(t, err)
	require.True(t, cs.GetSchedule().GetEnabled())
	require.Equal(t, time.Date(2026, 6, 4, 7, 30, 0, 0, time.UTC), cs.GetSchedule().GetNextRunAt().AsTime())
	require.Positive(t, a.kicks.planner)

	// Preview.
	pv, err := alice.msg.PreviewOccurrences(ctx, &wv1.PreviewOccurrencesRequest{Rule: weeklyRule(), Count: 5})
	require.NoError(t, err)
	require.Len(t, pv.GetOccurrences(), 5)
	for i := 1; i < 5; i++ {
		require.True(t, pv.GetOccurrences()[i].AsTime().After(pv.GetOccurrences()[i-1].AsTime()))
	}
	after := timestamppb.New(time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC))
	pv, err = alice.msg.PreviewOccurrences(ctx, &wv1.PreviewOccurrencesRequest{Rule: weeklyRule(), Count: 2, After: after})
	require.NoError(t, err)
	require.True(t, pv.GetOccurrences()[0].AsTime().After(after.AsTime()))

	// Update: disable clears next_run_at.
	us, err := alice.msg.UpdateSchedule(ctx, &wv1.UpdateScheduleRequest{ScheduleId: cs.GetSchedule().GetId(), Rule: weeklyRule(), Enabled: false})
	require.NoError(t, err)
	require.Nil(t, us.GetSchedule().GetNextRunAt())
	us, err = alice.msg.UpdateSchedule(ctx, &wv1.UpdateScheduleRequest{ScheduleId: cs.GetSchedule().GetId(), Rule: weeklyRule(), Enabled: true})
	require.NoError(t, err)
	require.NotNil(t, us.GetSchedule().GetNextRunAt())

	// Activate; then stale next_run_at is recomputed on resume (no backfill).
	act, err := alice.msg.SetMessageStatus(ctx, &wv1.SetMessageStatusRequest{Id: mid, Status: wv1.MessageStatus_MESSAGE_STATUS_ACTIVE})
	require.NoError(t, err)
	require.Equal(t, wv1.MessageStatus_MESSAGE_STATUS_ACTIVE, act.GetMessage().GetStatus())
	_, err = alice.msg.SetMessageStatus(ctx, &wv1.SetMessageStatusRequest{Id: mid, Status: wv1.MessageStatus_MESSAGE_STATUS_PAUSED})
	require.NoError(t, err)
	_, err = a.pool.Exec(ctx, `UPDATE schedules SET next_run_at = $1`, fixedNow.AddDate(0, -1, 0))
	require.NoError(t, err)
	_, err = alice.msg.SetMessageStatus(ctx, &wv1.SetMessageStatusRequest{Id: mid, Status: wv1.MessageStatus_MESSAGE_STATUS_ACTIVE})
	require.NoError(t, err)
	gm, err := alice.msg.GetMessage(ctx, &wv1.GetMessageRequest{Id: mid})
	require.NoError(t, err)
	var gotT1 *wv1.Target
	for _, tg := range gm.GetDetail().GetTargets() {
		if tg.GetId() == t1 {
			gotT1 = tg
		}
	}
	require.NotNil(t, gotT1)
	require.Len(t, gotT1.GetSchedules(), 1)
	require.Equal(t, time.Date(2026, 6, 4, 7, 30, 0, 0, time.UTC), gotT1.GetSchedules()[0].GetNextRunAt().AsTime())
	require.True(t, gotT1.GetGroup().GetCanSend())

	ls, err := alice.msg.ListMessages(ctx, &wv1.ListMessagesRequest{})
	require.NoError(t, err)
	require.Len(t, ls.GetMessages(), 1)
	require.EqualValues(t, 3, ls.GetMessages()[0].GetTargetCount())
	require.NotNil(t, ls.GetMessages()[0].GetNextSendAt())

	// Copy.
	cp, err := alice.msg.CopySchedules(ctx, &wv1.CopySchedulesRequest{FromTargetId: t1, ToTargetIds: []string{t2, t1}})
	require.NoError(t, err)
	require.EqualValues(t, 1, cp.GetCount())
	var n int
	require.NoError(t, a.pool.QueryRow(ctx, `SELECT count(*) FROM schedules WHERE target_id::text = $1 AND next_run_at IS NOT NULL`, t2).Scan(&n))
	require.Equal(t, 1, n)

	// SendNow.
	sn, err := alice.msg.SendNow(ctx, &wv1.SendNowRequest{TargetIds: []string{t1, t2}})
	require.NoError(t, err)
	require.EqualValues(t, 2, sn.GetCount())
	require.NoError(t, a.pool.QueryRow(ctx, `SELECT count(*) FROM deliveries WHERE schedule_id IS NULL AND status = 'pending' AND scheduled_for = $1`, fixedNow).Scan(&n))
	require.Equal(t, 2, n)
	require.Equal(t, []int64{alice.acc.ID}, uniq(a.kicks.accounts))

	// Isolation: bob sees nothing of alice's.
	_, err = bob.msg.GetMessage(ctx, &wv1.GetMessageRequest{Id: mid})
	require.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
	_, err = bob.msg.SetMessageStatus(ctx, &wv1.SetMessageStatusRequest{Id: mid, Status: wv1.MessageStatus_MESSAGE_STATUS_PAUSED})
	require.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
	_, err = bob.msg.UpdateMessage(ctx, &wv1.UpdateMessageRequest{Id: mid, Title: "x", Body: "y"})
	require.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
	_, err = bob.msg.CreateSchedule(ctx, &wv1.CreateScheduleRequest{TargetId: t1, Rule: weeklyRule()})
	require.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
	_, err = bob.msg.UpdateSchedule(ctx, &wv1.UpdateScheduleRequest{ScheduleId: cs.GetSchedule().GetId(), Rule: weeklyRule(), Enabled: true})
	require.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
	_, err = bob.msg.DeleteSchedule(ctx, &wv1.DeleteScheduleRequest{ScheduleId: cs.GetSchedule().GetId()})
	require.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
	_, err = bob.msg.RemoveTarget(ctx, &wv1.RemoveTargetRequest{TargetId: t1})
	require.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
	_, err = bob.msg.SendNow(ctx, &wv1.SendNowRequest{TargetIds: []string{t1}})
	require.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
	_, err = bob.msg.CopySchedules(ctx, &wv1.CopySchedulesRequest{FromTargetId: t1, ToTargetIds: []string{t2}})
	require.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
	_, err = bob.msg.DeleteMessage(ctx, &wv1.DeleteMessageRequest{Id: mid})
	require.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
	_, err = bob.msg.AddTargets(ctx, &wv1.AddTargetsRequest{MessageId: mid, GroupJids: []string{"g1@g.us"}})
	require.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
	bl, err := bob.msg.ListMessages(ctx, &wv1.ListMessagesRequest{})
	require.NoError(t, err)
	require.Empty(t, bl.GetMessages())

	// Cleanup RPCs.
	_, err = alice.msg.DeleteSchedule(ctx, &wv1.DeleteScheduleRequest{ScheduleId: cs.GetSchedule().GetId()})
	require.NoError(t, err)
	_, err = alice.msg.RemoveTarget(ctx, &wv1.RemoveTargetRequest{TargetId: t2})
	require.NoError(t, err)
	_, err = alice.msg.DeleteMessage(ctx, &wv1.DeleteMessageRequest{Id: mid})
	require.NoError(t, err)
}

func uniq(in []int64) []int64 {
	seen := map[int64]bool{}
	var out []int64
	for _, v := range in {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

func TestGroupSearch(t *testing.T) {
	a := newApp(t)
	ctx := context.Background()
	alice, bob := a.newUser(t, "alice"), a.newUser(t, "bob")
	a.group(t, alice.acc.ID, "1@g.us", "Čačak friends", false, false, false)
	a.group(t, alice.acc.ID, "2@g.us", "100% sure_thing", true, false, false)
	a.group(t, alice.acc.ID, "3@g.us", "Plain", true, true, false)
	a.group(t, bob.acc.ID, "4@g.us", "Bob Čačak", false, false, false)

	names := func(q string) []string {
		res, err := alice.groups.SearchGroups(ctx, &wv1.SearchGroupsRequest{Query: q, Limit: 50})
		require.NoError(t, err)
		var out []string
		for _, g := range res.GetGroups() {
			out = append(out, g.GetName())
		}
		return out
	}
	require.Equal(t, []string{"Čačak friends"}, names("cacak"))
	require.Equal(t, []string{"100% sure_thing"}, names("%"))
	require.Equal(t, []string{"100% sure_thing"}, names("_"))
	require.Len(t, names(""), 3)

	res, err := alice.groups.SearchGroups(ctx, &wv1.SearchGroupsRequest{Query: "", Limit: 50})
	require.NoError(t, err)
	can := map[string]bool{}
	for _, g := range res.GetGroups() {
		can[g.GetJid()] = g.GetCanSend()
	}
	require.Equal(t, map[string]bool{"1@g.us": true, "2@g.us": false, "3@g.us": true}, can)
}

func TestWhatsAppService(t *testing.T) {
	a := newApp(t)
	ctx := context.Background()
	alice := a.newUser(t, "alice")

	// GetAccount: DB status, then live manager status.
	got, err := alice.wa.GetAccount(ctx, &wv1.GetAccountRequest{})
	require.NoError(t, err)
	require.Equal(t, wv1.AccountStatus_ACCOUNT_STATUS_UNLINKED, got.GetAccount().GetStatus())
	a.wa.status = "connected"
	got, err = alice.wa.GetAccount(ctx, &wv1.GetAccountRequest{})
	require.NoError(t, err)
	require.Equal(t, wv1.AccountStatus_ACCOUNT_STATUS_CONNECTED, got.GetAccount().GetStatus())
	require.Equal(t, "live", got.GetAccount().GetStatusDetail())

	// QR stream.
	a.wa.events = []wa.PairingEvent{
		{Type: wa.PairingQR, Code: "qr-1", Timeout: 60 * time.Second},
		{Type: wa.PairingHeartbeat},
		{Type: wa.PairingSuccess},
	}
	st, err := alice.wa.StartPairing(ctx, &wv1.StartPairingRequest{})
	require.NoError(t, err)
	var evs []*wv1.PairingEvent
	for {
		m, err := st.Receive()
		if errors.Is(err, io.EOF) {
			break
		}
		require.NoError(t, err)
		evs = append(evs, m.GetEvent())
	}
	require.Len(t, evs, 3)
	require.Equal(t, "qr-1", evs[0].GetQr().GetCode())
	require.EqualValues(t, 60, evs[0].GetQr().GetTimeoutSeconds())
	require.NotNil(t, evs[1].GetHeartbeat())
	require.Equal(t, wv1.AccountStatus_ACCOUNT_STATUS_CONNECTED, evs[2].GetSuccess().GetAccount().GetStatus())

	// Phone stream.
	a.wa.events = []wa.PairingEvent{{Type: wa.PairingPhoneCode, Code: "ABCD1234"}, {Type: wa.PairingError, Err: "boom"}}
	ps, err := alice.wa.StartPhonePairing(ctx, &wv1.StartPhonePairingRequest{Phone: "381601234567"})
	require.NoError(t, err)
	m, err := ps.Receive()
	require.NoError(t, err)
	require.Equal(t, "ABCD1234", m.GetEvent().GetPhoneCode().GetCode())
	m, err = ps.Receive()
	require.NoError(t, err)
	require.Equal(t, "boom", m.GetEvent().GetError().GetMessage())
	bs, err := alice.wa.StartPhonePairing(ctx, &wv1.StartPhonePairingRequest{Phone: "+0123"})
	if err == nil {
		_, err = bs.Receive() // streaming errors surface on first Receive
	}
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))

	// Start errors.
	for _, tc := range []struct {
		err  error
		code connect.Code
	}{
		{wa.ErrPairingInProgress, connect.CodeFailedPrecondition},
		{wa.ErrAlreadyLinked, connect.CodeAlreadyExists},
	} {
		a.wa.startErr = tc.err
		s, err := alice.wa.StartPairing(ctx, &wv1.StartPairingRequest{})
		if err == nil {
			_, err = s.Receive()
		}
		require.Equal(t, tc.code, connect.CodeOf(err), tc.err)
	}
	a.wa.startErr = nil

	// Sync.
	sy, err := alice.wa.SyncGroups(ctx, &wv1.SyncGroupsRequest{})
	require.NoError(t, err)
	require.EqualValues(t, 7, sy.GetCount())
	a.wa.syncErr = wa.ErrSyncRateLimited
	_, err = alice.wa.SyncGroups(ctx, &wv1.SyncGroupsRequest{})
	require.Equal(t, connect.CodeResourceExhausted, connect.CodeOf(err))
	a.wa.syncErr = wa.ErrNotConnected
	_, err = alice.wa.SyncGroups(ctx, &wv1.SyncGroupsRequest{})
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))

	// Unlink.
	_, err = alice.wa.Unlink(ctx, &wv1.UnlinkRequest{})
	require.NoError(t, err)
	require.Equal(t, 1, a.wa.unlinked)
}
