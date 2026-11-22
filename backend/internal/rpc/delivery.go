package rpc

import (
	"context"
	"encoding/base64"
	"slices"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect/v2"

	"github.com/dusan/wasched/backend/internal/auth"
	"github.com/dusan/wasched/backend/internal/db/sqlc"
	wv1 "github.com/dusan/wasched/backend/internal/gen/wasched/v1"
	"github.com/dusan/wasched/backend/internal/gen/wasched/v1/waschedv1connect"
	"github.com/dusan/wasched/backend/internal/schedule"
)

const (
	maxUpcomingLimit = 500
	maxUpcomingRange = 62 * 24 * time.Hour
	dashboardLimit   = 10
	dashboardWindow  = 30 * 24 * time.Hour
)

// DeliveryService implements wasched.v1.DeliveryService.
type DeliveryService struct {
	q      *sqlc.Queries
	status accountStatusSource
	sender Kicker
	now    func() time.Time
}

var _ waschedv1connect.DeliveryServiceHandler = (*DeliveryService)(nil)

// NewDeliveryService creates the service. status and sender may be nil.
func NewDeliveryService(q *sqlc.Queries, status accountStatusSource, sender Kicker) *DeliveryService {
	return &DeliveryService{q: q, status: status, sender: sender, now: time.Now}
}

// SetClock replaces the clock (tests).
func (s *DeliveryService) SetClock(now func() time.Time) { s.now = now }

func protoDeliveryStatus(st sqlc.DeliveryStatus) wv1.DeliveryStatus {
	switch st {
	case sqlc.DeliveryStatusPending:
		return wv1.DeliveryStatus_DELIVERY_STATUS_PENDING
	case sqlc.DeliveryStatusSending:
		return wv1.DeliveryStatus_DELIVERY_STATUS_SENDING
	case sqlc.DeliveryStatusRetry:
		return wv1.DeliveryStatus_DELIVERY_STATUS_RETRY
	case sqlc.DeliveryStatusSent:
		return wv1.DeliveryStatus_DELIVERY_STATUS_SENT
	case sqlc.DeliveryStatusFailed:
		return wv1.DeliveryStatus_DELIVERY_STATUS_FAILED
	case sqlc.DeliveryStatusSkipped:
		return wv1.DeliveryStatus_DELIVERY_STATUS_SKIPPED
	case sqlc.DeliveryStatusCanceled:
		return wv1.DeliveryStatus_DELIVERY_STATUS_CANCELED
	}
	return wv1.DeliveryStatus_DELIVERY_STATUS_UNSPECIFIED
}

func dbDeliveryStatus(st wv1.DeliveryStatus) (sqlc.DeliveryStatus, bool) {
	switch st {
	case wv1.DeliveryStatus_DELIVERY_STATUS_PENDING:
		return sqlc.DeliveryStatusPending, true
	case wv1.DeliveryStatus_DELIVERY_STATUS_SENDING:
		return sqlc.DeliveryStatusSending, true
	case wv1.DeliveryStatus_DELIVERY_STATUS_RETRY:
		return sqlc.DeliveryStatusRetry, true
	case wv1.DeliveryStatus_DELIVERY_STATUS_SENT:
		return sqlc.DeliveryStatusSent, true
	case wv1.DeliveryStatus_DELIVERY_STATUS_FAILED:
		return sqlc.DeliveryStatusFailed, true
	case wv1.DeliveryStatus_DELIVERY_STATUS_SKIPPED:
		return sqlc.DeliveryStatusSkipped, true
	case wv1.DeliveryStatus_DELIVERY_STATUS_CANCELED:
		return sqlc.DeliveryStatusCanceled, true
	case wv1.DeliveryStatus_DELIVERY_STATUS_UNSPECIFIED:
	}
	return "", false
}

func protoDelivery(r sqlc.ListDeliveriesRow) *wv1.Delivery {
	d := &wv1.Delivery{
		Id: idStr(r.ID), MessageId: idStr(r.MessageID), MessageTitle: r.MessageTitle, GroupJid: r.GroupJid,
		GroupName: deref(r.GroupName), CommunityName: deref(r.CommunityName), ScheduledFor: ts(r.ScheduledFor),
		Status: protoDeliveryStatus(r.Status), Attempts: int32(r.Attempts), LastError: r.LastError, CreatedAt: ts(r.CreatedAt),
	}
	if r.GroupName == nil { // group no longer synced: fall back to the JID
		d.GroupName = r.GroupJid
	}
	d.SentAt = optTS(r.SentAt)
	return d
}

func encodeCursor(createdAt time.Time, id int64) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(createdAt.UnixMicro(), 10) + ":" + strconv.FormatInt(id, 10)))
}

func decodeCursor(tok string) (time.Time, int64, error) {
	raw, err := base64.RawURLEncoding.DecodeString(tok)
	if err != nil {
		return time.Time{}, 0, invalid("invalid page_token")
	}
	us, id, ok := strings.Cut(string(raw), ":")
	if !ok {
		return time.Time{}, 0, invalid("invalid page_token")
	}
	micro, err1 := strconv.ParseInt(us, 10, 64)
	did, err2 := strconv.ParseInt(id, 10, 64)
	if err1 != nil || err2 != nil {
		return time.Time{}, 0, invalid("invalid page_token")
	}
	return time.UnixMicro(micro).UTC(), did, nil
}

// ListDeliveries lists the caller's deliveries, newest first, with cursor pagination.
func (s *DeliveryService) ListDeliveries(ctx context.Context, req *wv1.ListDeliveriesRequest) (*wv1.ListDeliveriesResponse, error) {
	p := sqlc.ListDeliveriesParams{UserID: auth.MustUser(ctx).ID, Lim: req.GetPageSize() + 1}
	if req.MessageId != nil {
		id, err := parseID(req.GetMessageId())
		if err != nil {
			return nil, err
		}
		p.MessageID = &id
	}
	for _, st := range req.GetStatuses() {
		db, ok := dbDeliveryStatus(st)
		if !ok {
			return nil, invalid("invalid status filter")
		}
		p.Statuses = append(p.Statuses, string(db))
	}
	if req.From != nil {
		t := req.GetFrom().AsTime()
		p.FromTime = &t
	}
	if req.To != nil {
		t := req.GetTo().AsTime()
		p.ToTime = &t
	}
	if tok := req.GetPageToken(); tok != "" {
		at, id, err := decodeCursor(tok)
		if err != nil {
			return nil, err
		}
		p.CursorCreatedAt, p.CursorID = &at, &id
	}
	rows, err := s.q.ListDeliveries(ctx, p)
	if err != nil {
		return nil, internalErr(err)
	}
	resp := &wv1.ListDeliveriesResponse{}
	if int32(len(rows)) > req.GetPageSize() { //nolint:gosec // bounded by validation
		rows = rows[:req.GetPageSize()]
		last := rows[len(rows)-1]
		resp.NextPageToken = encodeCursor(last.CreatedAt, last.ID)
	}
	resp.Deliveries = make([]*wv1.Delivery, 0, len(rows))
	for _, r := range rows {
		resp.Deliveries = append(resp.Deliveries, protoDelivery(r))
	}
	return resp, nil
}

// upcoming computes occurrences in [from, to] of all active schedules of a user.
func (s *DeliveryService) upcoming(ctx context.Context, userID int64, from, to time.Time, limit int) ([]*wv1.UpcomingSend, error) {
	rows, err := s.q.ListActiveSchedulesForUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	type occ struct {
		at  time.Time
		row sqlc.ListActiveSchedulesForUserRow
	}
	var all []occ
	for _, r := range rows {
		rule, err := schedule.FromRow(sqlc.Schedule{
			ID: r.ID, TargetID: r.TargetID, Kind: r.Kind, Timezone: r.Timezone, OnceAt: r.OnceAt, Times: r.Times,
			Weekdays: r.Weekdays, MonthDays: r.MonthDays, StartsOn: r.StartsOn, EndsOn: r.EndsOn, Enabled: r.Enabled,
			NextRunAt: r.NextRunAt, LastPlannedAt: r.LastPlannedAt, CreatedAt: r.CreatedAt,
		})
		if err != nil {
			return nil, err
		}
		after := from.Add(-time.Nanosecond)
		for range limit {
			t, ok := rule.Next(after)
			if !ok || t.After(to) {
				break
			}
			all = append(all, occ{t, r})
			after = t
		}
	}
	slices.SortStableFunc(all, func(a, b occ) int {
		if c := a.at.Compare(b.at); c != 0 {
			return c
		}
		return strings.Compare(a.row.GroupName, b.row.GroupName)
	})
	if len(all) > limit {
		all = all[:limit]
	}
	out := make([]*wv1.UpcomingSend, 0, len(all))
	for _, o := range all {
		out = append(out, &wv1.UpcomingSend{
			At: ts(o.at), MessageId: idStr(o.row.MessageID), MessageTitle: o.row.MessageTitle,
			TargetId: idStr(o.row.TargetID), GroupName: o.row.GroupName, CommunityName: deref(o.row.CommunityName),
		})
	}
	return out, nil
}

// ListUpcoming computes future sends from the active schedules' rules.
func (s *DeliveryService) ListUpcoming(ctx context.Context, req *wv1.ListUpcomingRequest) (*wv1.ListUpcomingResponse, error) {
	from, to := req.GetFrom().AsTime(), req.GetTo().AsTime()
	if !to.After(from) {
		return nil, invalid("to must be after from")
	}
	if to.Sub(from) > maxUpcomingRange {
		return nil, invalid("range must not exceed 62 days")
	}
	limit := int(min(req.GetLimit(), maxUpcomingLimit))
	if limit < 1 {
		limit = 100
	}
	out, err := s.upcoming(ctx, auth.MustUser(ctx).ID, from, to, limit)
	if err != nil {
		return nil, internalErr(err)
	}
	return &wv1.ListUpcomingResponse{Upcoming: out}, nil
}

func (s *DeliveryService) getView(ctx context.Context, userID, id int64) (*wv1.Delivery, error) {
	r, err := s.q.GetDeliveryForUser(ctx, sqlc.GetDeliveryForUserParams{ID: id, UserID: userID})
	if isNoRows(err) {
		return nil, notFound("delivery")
	}
	if err != nil {
		return nil, internalErr(err)
	}
	return protoDelivery(sqlc.ListDeliveriesRow(r)), nil
}

// RetryDelivery re-queues a failed delivery.
func (s *DeliveryService) RetryDelivery(ctx context.Context, req *wv1.RetryDeliveryRequest) (*wv1.RetryDeliveryResponse, error) {
	uid := auth.MustUser(ctx).ID
	id, err := parseID(req.GetId())
	if err != nil {
		return nil, err
	}
	d, err := s.q.RetryDelivery(ctx, sqlc.RetryDeliveryParams{ID: id, UserID: uid})
	if isNoRows(err) {
		return nil, s.notActionable(ctx, uid, id, "only failed deliveries can be retried")
	}
	if err != nil {
		return nil, internalErr(err)
	}
	if s.sender != nil {
		s.sender.Kick(d.AccountID)
	}
	out, err := s.getView(ctx, uid, id)
	if err != nil {
		return nil, err
	}
	return &wv1.RetryDeliveryResponse{Delivery: out}, nil
}

// CancelDelivery cancels a pending or retrying delivery.
func (s *DeliveryService) CancelDelivery(ctx context.Context, req *wv1.CancelDeliveryRequest) (*wv1.CancelDeliveryResponse, error) {
	uid := auth.MustUser(ctx).ID
	id, err := parseID(req.GetId())
	if err != nil {
		return nil, err
	}
	if _, err := s.q.CancelDelivery(ctx, sqlc.CancelDeliveryParams{ID: id, UserID: uid}); err != nil {
		if isNoRows(err) {
			return nil, s.notActionable(ctx, uid, id, "only pending or retrying deliveries can be canceled")
		}
		return nil, internalErr(err)
	}
	out, err := s.getView(ctx, uid, id)
	if err != nil {
		return nil, err
	}
	return &wv1.CancelDeliveryResponse{Delivery: out}, nil
}

// notActionable distinguishes a missing/foreign delivery from a wrong state.
func (s *DeliveryService) notActionable(ctx context.Context, uid, id int64, msg string) error {
	if _, err := s.getView(ctx, uid, id); err != nil {
		return err
	}
	return connect.NewError(connect.CodeFailedPrecondition, msg)
}

// GetDashboard returns account status, 24h counters, next sends and recent failures.
func (s *DeliveryService) GetDashboard(ctx context.Context, _ *wv1.GetDashboardRequest) (*wv1.GetDashboardResponse, error) {
	uid := auth.MustUser(ctx).ID
	resp := &wv1.GetDashboardResponse{}
	acc, err := s.q.GetOrCreateAccountForUser(ctx, uid)
	if err != nil {
		return nil, internalErr(err)
	}
	if s.status != nil {
		resp.Account = protoAccount(acc, s.status)
	} else {
		resp.Account = protoAccount(acc, noStatus{})
	}
	counts, err := s.q.DeliveryCounts24h(ctx, uid)
	if err != nil {
		return nil, internalErr(err)
	}
	for _, c := range counts {
		n := int32(c.Count) //nolint:gosec // counts fit
		switch c.Status {
		case sqlc.DeliveryStatusSent:
			resp.Sent_24H = n
		case sqlc.DeliveryStatusFailed:
			resp.Failed_24H = n
		case sqlc.DeliveryStatusSkipped:
			resp.Skipped_24H = n
		case sqlc.DeliveryStatusPending, sqlc.DeliveryStatusSending, sqlc.DeliveryStatusRetry, sqlc.DeliveryStatusCanceled:
		}
	}
	now := s.now()
	if resp.Upcoming, err = s.upcoming(ctx, uid, now, now.Add(dashboardWindow), dashboardLimit); err != nil {
		return nil, internalErr(err)
	}
	fails, err := s.q.ListRecentFailures(ctx, sqlc.ListRecentFailuresParams{UserID: uid, Lim: dashboardLimit})
	if err != nil {
		return nil, internalErr(err)
	}
	for _, f := range fails {
		resp.RecentFailures = append(resp.RecentFailures, protoDelivery(sqlc.ListDeliveriesRow(f)))
	}
	return resp, nil
}

type noStatus struct{}

func (noStatus) Status(int64) (string, string, bool) { return "", "", false }
