package rpc_test

import (
	"context"
	"fmt"
	"strconv"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	wv1 "github.com/dusan/wasched/backend/internal/gen/wasched/v1"
)

// seedDelivery inserts a delivery for the user's message; createdAt orders pages.
func (a *app) seedDelivery(t *testing.T, u *user, msgID, jid, status string, createdAt time.Time) int64 {
	t.Helper()
	mid, err := strconv.ParseInt(msgID, 10, 64)
	require.NoError(t, err)
	var id int64
	err = a.pool.QueryRow(context.Background(), `INSERT INTO deliveries
		(message_id, account_id, group_jid, scheduled_for, status, next_attempt_at, wa_message_id, created_at, attempts, last_error)
		VALUES ($1, $2, $3, $4, $5::delivery_status, $4, $6, $7, 1, CASE WHEN $5::text = 'failed' THEN 'boom' END) RETURNING id`,
		mid, u.acc.ID, jid, createdAt, status, fmt.Sprintf("W%d%s", createdAt.UnixNano(), jid), createdAt).Scan(&id)
	require.NoError(t, err)
	return id
}

func activeMessage(t *testing.T, a *app, u *user, title string, jids []string, rule *wv1.ScheduleRule, status wv1.MessageStatus) string {
	t.Helper()
	ctx := context.Background()
	cm, err := u.msg.CreateMessage(ctx, &wv1.CreateMessageRequest{Title: title, Body: "b"})
	require.NoError(t, err)
	mid := cm.GetMessage().GetId()
	at, err := u.msg.AddTargets(ctx, &wv1.AddTargetsRequest{MessageId: mid, GroupJids: jids})
	require.NoError(t, err)
	for _, tg := range at.GetTargets() {
		_, err = u.msg.CreateSchedule(ctx, &wv1.CreateScheduleRequest{TargetId: tg.GetId(), Rule: rule})
		require.NoError(t, err)
	}
	_, err = u.msg.SetMessageStatus(ctx, &wv1.SetMessageStatusRequest{Id: mid, Status: wv1.MessageStatus_MESSAGE_STATUS_ACTIVE})
	require.NoError(t, err)
	if status != wv1.MessageStatus_MESSAGE_STATUS_ACTIVE {
		_, err = u.msg.SetMessageStatus(ctx, &wv1.SetMessageStatusRequest{Id: mid, Status: status})
		require.NoError(t, err)
	}
	return mid
}

func TestDeliveryListPagination(t *testing.T) {
	a := newApp(t)
	ctx := context.Background()
	alice, bob := a.newUser(t, "alice"), a.newUser(t, "bob")
	a.group(t, alice.acc.ID, "g1@g.us", "Group One", false, false, false)
	cm, err := alice.msg.CreateMessage(ctx, &wv1.CreateMessageRequest{Title: "Hello", Body: "b"})
	require.NoError(t, err)
	mid := cm.GetMessage().GetId()
	other, err := alice.msg.CreateMessage(ctx, &wv1.CreateMessageRequest{Title: "Other", Body: "b"})
	require.NoError(t, err)

	base := fixedNow.Add(-time.Hour)
	var want []int64 // newest first
	statuses := []string{"sent", "failed", "sent", "pending", "sent"}
	for i, st := range statuses {
		// i=2 and i=3 share created_at to exercise the id tiebreaker.
		at := base.Add(time.Duration(min(i, 3)) * time.Minute)
		id := a.seedDelivery(t, alice, mid, "g1@g.us", st, at)
		want = append([]int64{id}, want...)
	}
	otherID := a.seedDelivery(t, alice, other.GetMessage().GetId(), "g1@g.us", "sent", base.Add(10*time.Minute))
	want = append([]int64{otherID}, want...)

	var got []int64
	tok := ""
	pages := 0
	for {
		resp, err := alice.del.ListDeliveries(ctx, &wv1.ListDeliveriesRequest{PageSize: 2, PageToken: tok})
		require.NoError(t, err)
		pages++
		for _, d := range resp.GetDeliveries() {
			id, _ := strconv.ParseInt(d.GetId(), 10, 64)
			got = append(got, id)
			require.Equal(t, "Group One", d.GetGroupName())
		}
		if resp.GetNextPageToken() == "" {
			break
		}
		tok = resp.GetNextPageToken()
	}
	require.Equal(t, want, got)
	require.Equal(t, 3, pages)

	_, err = alice.del.ListDeliveries(ctx, &wv1.ListDeliveriesRequest{PageSize: 2, PageToken: "garbage!"})
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))

	// Filters.
	f, err := alice.del.ListDeliveries(ctx, &wv1.ListDeliveriesRequest{PageSize: 50, MessageId: &mid})
	require.NoError(t, err)
	require.Len(t, f.GetDeliveries(), 5)
	f, err = alice.del.ListDeliveries(ctx, &wv1.ListDeliveriesRequest{PageSize: 50, Statuses: []wv1.DeliveryStatus{
		wv1.DeliveryStatus_DELIVERY_STATUS_FAILED, wv1.DeliveryStatus_DELIVERY_STATUS_PENDING,
	}})
	require.NoError(t, err)
	require.Len(t, f.GetDeliveries(), 2)
	require.Equal(t, "boom", f.GetDeliveries()[1].GetLastError()) // pending is newer, failed second
	from, to := timestamppb.New(base.Add(time.Minute)), timestamppb.New(base.Add(3*time.Minute))
	f, err = alice.del.ListDeliveries(ctx, &wv1.ListDeliveriesRequest{PageSize: 50, From: from, To: to})
	require.NoError(t, err)
	require.Len(t, f.GetDeliveries(), 2, "[from,to) on scheduled_for")

	// Ownership: bob sees nothing.
	f, err = bob.del.ListDeliveries(ctx, &wv1.ListDeliveriesRequest{PageSize: 50})
	require.NoError(t, err)
	require.Empty(t, f.GetDeliveries())
}

func TestDeliveryUpcoming(t *testing.T) {
	a := newApp(t)
	ctx := context.Background()
	alice, bob := a.newUser(t, "alice"), a.newUser(t, "bob")
	a.group(t, alice.acc.ID, "g1@g.us", "Group One", false, false, false)
	a.group(t, alice.acc.ID, "g2@g.us", "Group Two", false, false, false)
	daily := func(h, m int32) *wv1.ScheduleRule {
		return &wv1.ScheduleRule{Kind: wv1.ScheduleKind_SCHEDULE_KIND_DAILY, Timezone: "UTC", Times: []*wv1.LocalTime{{Hour: h, Minute: m}}}
	}
	activeMessage(t, a, alice, "A", []string{"g1@g.us"}, daily(10, 0), wv1.MessageStatus_MESSAGE_STATUS_ACTIVE)
	activeMessage(t, a, alice, "B", []string{"g1@g.us", "g2@g.us"}, daily(9, 30), wv1.MessageStatus_MESSAGE_STATUS_ACTIVE)
	activeMessage(t, a, alice, "Paused", []string{"g2@g.us"}, daily(9, 0), wv1.MessageStatus_MESSAGE_STATUS_PAUSED)

	from := fixedNow // Mon 08:00 UTC
	resp, err := alice.del.ListUpcoming(ctx, &wv1.ListUpcomingRequest{From: timestamppb.New(from), To: timestamppb.New(from.Add(48 * time.Hour)), Limit: 100})
	require.NoError(t, err)
	up := resp.GetUpcoming()
	require.Len(t, up, 6, "B on 2 groups + A, over Mon and Tue")
	for i := 1; i < len(up); i++ {
		require.False(t, up[i].GetAt().AsTime().Before(up[i-1].GetAt().AsTime()), "ordered ascending")
	}
	require.Equal(t, time.Date(2026, 6, 1, 9, 30, 0, 0, time.UTC), up[0].GetAt().AsTime())
	require.Equal(t, "B", up[0].GetMessageTitle())
	require.Equal(t, "Group One", up[0].GetGroupName())
	require.Equal(t, "A", up[2].GetMessageTitle())

	// Inclusive start; limit caps the merged list.
	resp, err = alice.del.ListUpcoming(ctx, &wv1.ListUpcomingRequest{
		From: timestamppb.New(time.Date(2026, 6, 1, 9, 30, 0, 0, time.UTC)), To: timestamppb.New(from.Add(48 * time.Hour)), Limit: 4,
	})
	require.NoError(t, err)
	require.Len(t, resp.GetUpcoming(), 4)
	require.Equal(t, time.Date(2026, 6, 1, 9, 30, 0, 0, time.UTC), resp.GetUpcoming()[0].GetAt().AsTime())

	// Range limits.
	_, err = alice.del.ListUpcoming(ctx, &wv1.ListUpcomingRequest{From: timestamppb.New(from), To: timestamppb.New(from.AddDate(0, 0, 63)), Limit: 10})
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	_, err = alice.del.ListUpcoming(ctx, &wv1.ListUpcomingRequest{From: timestamppb.New(from), To: timestamppb.New(from), Limit: 10})
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))

	// Ownership.
	resp, err = bob.del.ListUpcoming(ctx, &wv1.ListUpcomingRequest{From: timestamppb.New(from), To: timestamppb.New(from.Add(48 * time.Hour)), Limit: 100})
	require.NoError(t, err)
	require.Empty(t, resp.GetUpcoming())
}

func TestDeliveryRetryCancelOwnership(t *testing.T) {
	a := newApp(t)
	ctx := context.Background()
	alice, bob := a.newUser(t, "alice"), a.newUser(t, "bob")
	a.group(t, alice.acc.ID, "g1@g.us", "Group One", false, false, false)
	cm, err := alice.msg.CreateMessage(ctx, &wv1.CreateMessageRequest{Title: "Hello", Body: "b"})
	require.NoError(t, err)
	mid := cm.GetMessage().GetId()
	failed := a.seedDelivery(t, alice, mid, "g1@g.us", "failed", fixedNow)
	pending := a.seedDelivery(t, alice, mid, "g1@g.us", "pending", fixedNow.Add(time.Second))
	sent := a.seedDelivery(t, alice, mid, "g1@g.us", "sent", fixedNow.Add(2*time.Second))
	id := func(i int64) string { return strconv.FormatInt(i, 10) }

	// Ownership: bob gets NotFound.
	_, err = bob.del.RetryDelivery(ctx, &wv1.RetryDeliveryRequest{Id: id(failed)})
	require.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
	_, err = bob.del.CancelDelivery(ctx, &wv1.CancelDeliveryRequest{Id: id(pending)})
	require.Equal(t, connect.CodeNotFound, connect.CodeOf(err))

	// Wrong state.
	_, err = alice.del.RetryDelivery(ctx, &wv1.RetryDeliveryRequest{Id: id(sent)})
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
	_, err = alice.del.CancelDelivery(ctx, &wv1.CancelDeliveryRequest{Id: id(sent)})
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
	_, err = alice.del.CancelDelivery(ctx, &wv1.CancelDeliveryRequest{Id: "999999"})
	require.Equal(t, connect.CodeNotFound, connect.CodeOf(err))

	r, err := alice.del.RetryDelivery(ctx, &wv1.RetryDeliveryRequest{Id: id(failed)})
	require.NoError(t, err)
	require.Equal(t, wv1.DeliveryStatus_DELIVERY_STATUS_RETRY, r.GetDelivery().GetStatus())
	require.Equal(t, "Hello", r.GetDelivery().GetMessageTitle())
	require.Equal(t, []int64{alice.acc.ID}, a.kicks.accounts[len(a.kicks.accounts)-1:], "sender kicked")

	c, err := alice.del.CancelDelivery(ctx, &wv1.CancelDeliveryRequest{Id: id(pending)})
	require.NoError(t, err)
	require.Equal(t, wv1.DeliveryStatus_DELIVERY_STATUS_CANCELED, c.GetDelivery().GetStatus())
}

func TestDashboard(t *testing.T) {
	a := newApp(t)
	ctx := context.Background()
	alice, bob := a.newUser(t, "alice"), a.newUser(t, "bob")
	a.wa.status = "connected"
	a.group(t, alice.acc.ID, "g1@g.us", "Group One", false, false, false)
	rule := &wv1.ScheduleRule{Kind: wv1.ScheduleKind_SCHEDULE_KIND_DAILY, Timezone: "UTC", Times: []*wv1.LocalTime{{Hour: 12}}}
	mid := activeMessage(t, a, alice, "A", []string{"g1@g.us"}, rule, wv1.MessageStatus_MESSAGE_STATUS_ACTIVE)
	// created_at must fall in the last 24h of the real clock (SQL now()).
	now := time.Now()
	a.seedDelivery(t, alice, mid, "g1@g.us", "sent", now.Add(-time.Minute))
	a.seedDelivery(t, alice, mid, "g1@g.us", "sent", now.Add(-2*time.Minute))
	a.seedDelivery(t, alice, mid, "g1@g.us", "failed", now.Add(-3*time.Minute))
	a.seedDelivery(t, alice, mid, "g1@g.us", "skipped", now.Add(-4*time.Minute))
	a.seedDelivery(t, alice, mid, "g1@g.us", "sent", now.Add(-48*time.Hour))

	d, err := alice.del.GetDashboard(ctx, &wv1.GetDashboardRequest{})
	require.NoError(t, err)
	require.Equal(t, wv1.AccountStatus_ACCOUNT_STATUS_CONNECTED, d.GetAccount().GetStatus())
	require.EqualValues(t, 2, d.GetSent_24H())
	require.EqualValues(t, 1, d.GetFailed_24H())
	require.EqualValues(t, 1, d.GetSkipped_24H())
	require.Len(t, d.GetUpcoming(), 10)
	require.Equal(t, time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC), d.GetUpcoming()[0].GetAt().AsTime())
	require.Len(t, d.GetRecentFailures(), 1)
	require.Equal(t, "A", d.GetRecentFailures()[0].GetMessageTitle())

	bd, err := bob.del.GetDashboard(ctx, &wv1.GetDashboardRequest{})
	require.NoError(t, err)
	require.Zero(t, bd.GetSent_24H())
	require.Empty(t, bd.GetUpcoming())
	require.Empty(t, bd.GetRecentFailures())
}
