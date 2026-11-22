package rpc

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/dusan/wasched/backend/internal/auth"
	"github.com/dusan/wasched/backend/internal/db/sqlc"
	wv1 "github.com/dusan/wasched/backend/internal/gen/wasched/v1"
	"github.com/dusan/wasched/backend/internal/gen/wasched/v1/waschedv1connect"
	"github.com/dusan/wasched/backend/internal/recur"
	"github.com/dusan/wasched/backend/internal/schedule"
)

// PlannerKicker wakes the planner after schedule writes (*planner.Planner).
type PlannerKicker interface{ Kick() }

// Kicker wakes the sender of an account (may be nil in MessageService).
type Kicker interface{ Kick(accountID int64) }

// MessageIDGenerator allocates WhatsApp message IDs (*wa.Manager).
type MessageIDGenerator interface{ NewMessageID(accountID int64) string }

// MessageService implements wasched.v1.MessageService.
type MessageService struct {
	pool    *pgxpool.Pool
	q       *sqlc.Queries
	ids     MessageIDGenerator
	planner PlannerKicker
	sender  Kicker
	now     func() time.Time
}

var _ waschedv1connect.MessageServiceHandler = (*MessageService)(nil)

// NewMessageService creates the service. planner and sender may be nil
// (beware of typed-nil pointers wrapped in the interfaces).
func NewMessageService(pool *pgxpool.Pool, q *sqlc.Queries, ids MessageIDGenerator, planner PlannerKicker, sender Kicker) *MessageService {
	return &MessageService{pool: pool, q: q, ids: ids, planner: planner, sender: sender, now: time.Now}
}

// SetClock replaces the clock (tests).
func (s *MessageService) SetClock(now func() time.Time) { s.now = now }

func (s *MessageService) kickPlanner() {
	if s.planner != nil {
		s.planner.Kick()
	}
}

// rpcErr passes Connect errors through and hides everything else as internal.
func rpcErr(err error) error {
	if err == nil {
		return nil
	}
	if ce, ok := errors.AsType[*connect.Error](err); ok {
		return ce
	}
	return internalErr(err)
}

func invalid(msg string) error { return connect.NewError(connect.CodeInvalidArgument, msg) }

// ruleErr maps recur/schedule validation errors to InvalidArgument with the field name.
func ruleErr(err error) error {
	if ve, ok := errors.AsType[*recur.ValidationError](err); ok {
		return connect.NewError(connect.CodeInvalidArgument, "rule."+ve.Field+": "+ve.Msg).WithCause(err)
	}
	return internalErr(err)
}

// parseRule converts and validates a protobuf rule.
func (s *MessageService) parseRule(p *wv1.ScheduleRule, now time.Time) (recur.Rule, error) {
	r, err := schedule.FromProto(p)
	if err != nil {
		return recur.Rule{}, ruleErr(err)
	}
	if err := r.Validate(now); err != nil {
		return recur.Rule{}, ruleErr(err)
	}
	return r, nil
}

func (s *MessageService) inTx(ctx context.Context, fn func(q *sqlc.Queries) error) error {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := fn(s.q.WithTx(tx)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func idStr(id int64) string { return strconv.FormatInt(id, 10) }

func protoMsgStatus(st sqlc.MessageStatus) wv1.MessageStatus {
	switch st {
	case sqlc.MessageStatusActive:
		return wv1.MessageStatus_MESSAGE_STATUS_ACTIVE
	case sqlc.MessageStatusPaused:
		return wv1.MessageStatus_MESSAGE_STATUS_PAUSED
	case sqlc.MessageStatusArchived:
		return wv1.MessageStatus_MESSAGE_STATUS_ARCHIVED
	case sqlc.MessageStatusDraft:
		return wv1.MessageStatus_MESSAGE_STATUS_DRAFT
	}
	return wv1.MessageStatus_MESSAGE_STATUS_UNSPECIFIED
}

func dbMsgStatus(st wv1.MessageStatus) (sqlc.MessageStatus, bool) {
	switch st {
	case wv1.MessageStatus_MESSAGE_STATUS_ACTIVE:
		return sqlc.MessageStatusActive, true
	case wv1.MessageStatus_MESSAGE_STATUS_PAUSED:
		return sqlc.MessageStatusPaused, true
	case wv1.MessageStatus_MESSAGE_STATUS_ARCHIVED:
		return sqlc.MessageStatusArchived, true
	case wv1.MessageStatus_MESSAGE_STATUS_DRAFT:
		return sqlc.MessageStatusDraft, true
	case wv1.MessageStatus_MESSAGE_STATUS_UNSPECIFIED:
	}
	return "", false
}

func protoMessage(m sqlc.Message) *wv1.Message {
	return &wv1.Message{
		Id: idStr(m.ID), Title: m.Title, Body: m.Body, Status: protoMsgStatus(m.Status),
		CreatedAt: ts(m.CreatedAt), UpdatedAt: ts(m.UpdatedAt),
	}
}

func optTS(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return ts(*t)
}

func protoSchedule(sc sqlc.Schedule) (*wv1.Schedule, error) {
	r, err := schedule.FromRow(sc)
	if err != nil {
		return nil, err
	}
	return &wv1.Schedule{Id: idStr(sc.ID), Rule: schedule.ToProto(r), Enabled: sc.Enabled, NextRunAt: optTS(sc.NextRunAt)}, nil
}

// getMessage loads a message owned by the caller.
func getMessage(ctx context.Context, q *sqlc.Queries, userID int64, rawID string) (sqlc.Message, error) {
	id, err := parseID(rawID)
	if err != nil {
		return sqlc.Message{}, err
	}
	m, err := q.GetMessage(ctx, sqlc.GetMessageParams{ID: id, UserID: userID})
	if isNoRows(err) {
		return sqlc.Message{}, notFound("message")
	}
	if err != nil {
		return sqlc.Message{}, err
	}
	return m, nil
}

// ListMessages lists the caller's messages.
func (s *MessageService) ListMessages(ctx context.Context, req *wv1.ListMessagesRequest) (*wv1.ListMessagesResponse, error) {
	p := sqlc.ListMessagesParams{UserID: auth.MustUser(ctx).ID}
	if req.Status != nil {
		st, ok := dbMsgStatus(req.GetStatus())
		if !ok {
			return nil, invalid("status filter must be draft, active, paused or archived")
		}
		p.Status = &st
	}
	rows, err := s.q.ListMessages(ctx, p)
	if err != nil {
		return nil, internalErr(err)
	}
	out := make([]*wv1.MessageSummary, 0, len(rows))
	for _, r := range rows {
		out = append(out, &wv1.MessageSummary{
			Id: idStr(r.ID), Title: r.Title, Status: protoMsgStatus(r.Status),
			TargetCount: int32(r.TargetCount), NextSendAt: optTS(r.NextSendAt), //nolint:gosec // small count
		})
	}
	return &wv1.ListMessagesResponse{Messages: out}, nil
}

// buildTargets assembles targets (with schedules) of a message; keep filters by group JID when non-nil.
func buildTargets(ctx context.Context, q *sqlc.Queries, userID, messageID int64, keep func(jid string) bool) ([]*wv1.Target, error) {
	trows, err := q.ListTargetsForMessage(ctx, sqlc.ListTargetsForMessageParams{MessageID: messageID, UserID: userID})
	if err != nil {
		return nil, err
	}
	srows, err := q.ListSchedulesForMessage(ctx, sqlc.ListSchedulesForMessageParams{MessageID: messageID, UserID: userID})
	if err != nil {
		return nil, err
	}
	byTarget := map[int64][]*wv1.Schedule{}
	for _, sr := range srows {
		ps, err := protoSchedule(sr)
		if err != nil {
			return nil, err
		}
		byTarget[sr.TargetID] = append(byTarget[sr.TargetID], ps)
	}
	out := make([]*wv1.Target, 0, len(trows))
	for _, t := range trows {
		if keep != nil && !keep(t.GroupJid) {
			continue
		}
		g := &wv1.Group{
			Jid: t.GroupJid, Name: t.Name, CommunityJid: deref(t.CommunityJid), CommunityName: deref(t.CommunityName),
			IsAnnounce: t.IsAnnounce, SelfIsAdmin: t.SelfIsAdmin, CanSend: canSend(t.IsAnnounce, t.SelfIsAdmin),
		}
		if t.ParticipantCount != nil {
			g.ParticipantCount = *t.ParticipantCount
		}
		out = append(out, &wv1.Target{Id: idStr(t.ID), Group: g, Schedules: byTarget[t.ID]})
	}
	return out, nil
}

// GetMessage returns a message with its targets and schedules.
func (s *MessageService) GetMessage(ctx context.Context, req *wv1.GetMessageRequest) (*wv1.GetMessageResponse, error) {
	uid := auth.MustUser(ctx).ID
	m, err := getMessage(ctx, s.q, uid, req.GetId())
	if err != nil {
		return nil, rpcErr(err)
	}
	targets, err := buildTargets(ctx, s.q, uid, m.ID, nil)
	if err != nil {
		return nil, internalErr(err)
	}
	return &wv1.GetMessageResponse{Detail: &wv1.MessageDetail{Message: protoMessage(m), Targets: targets}}, nil
}

// CreateMessage creates a draft message.
func (s *MessageService) CreateMessage(ctx context.Context, req *wv1.CreateMessageRequest) (*wv1.CreateMessageResponse, error) {
	m, err := s.q.CreateMessage(ctx, sqlc.CreateMessageParams{UserID: auth.MustUser(ctx).ID, Title: req.GetTitle(), Body: req.GetBody()})
	if err != nil {
		return nil, internalErr(err)
	}
	return &wv1.CreateMessageResponse{Message: protoMessage(m)}, nil
}

// UpdateMessage edits title and body.
func (s *MessageService) UpdateMessage(ctx context.Context, req *wv1.UpdateMessageRequest) (*wv1.UpdateMessageResponse, error) {
	id, err := parseID(req.GetId())
	if err != nil {
		return nil, err
	}
	m, err := s.q.UpdateMessage(ctx, sqlc.UpdateMessageParams{ID: id, UserID: auth.MustUser(ctx).ID, Title: req.GetTitle(), Body: req.GetBody()})
	if isNoRows(err) {
		return nil, notFound("message")
	}
	if err != nil {
		return nil, internalErr(err)
	}
	return &wv1.UpdateMessageResponse{Message: protoMessage(m)}, nil
}

// DeleteMessage deletes a message with its targets and schedules.
func (s *MessageService) DeleteMessage(ctx context.Context, req *wv1.DeleteMessageRequest) (*wv1.DeleteMessageResponse, error) {
	id, err := parseID(req.GetId())
	if err != nil {
		return nil, err
	}
	n, err := s.q.DeleteMessage(ctx, sqlc.DeleteMessageParams{ID: id, UserID: auth.MustUser(ctx).ID})
	if err != nil {
		return nil, internalErr(err)
	}
	if n == 0 {
		return nil, notFound("message")
	}
	return &wv1.DeleteMessageResponse{}, nil
}

// SetMessageStatus activates, pauses or archives a message. Activating or
// resuming recomputes next_run_at from now so missed runs are never back-filled.
func (s *MessageService) SetMessageStatus(ctx context.Context, req *wv1.SetMessageStatusRequest) (*wv1.SetMessageStatusResponse, error) {
	uid := auth.MustUser(ctx).ID
	target, ok := dbMsgStatus(req.GetStatus())
	if !ok || target == sqlc.MessageStatusDraft {
		return nil, invalid("status must be active, paused or archived")
	}
	var out sqlc.Message
	err := s.inTx(ctx, func(q *sqlc.Queries) error {
		cur, err := getMessage(ctx, q, uid, req.GetId())
		if err != nil {
			return err
		}
		var schedules []sqlc.Schedule
		if target == sqlc.MessageStatusActive && cur.Status != sqlc.MessageStatusActive {
			if schedules, err = q.ListSchedulesForMessageRecompute(ctx, cur.ID); err != nil {
				return err
			}
			if cur.Status == sqlc.MessageStatusDraft && len(schedules) == 0 {
				return connect.NewError(connect.CodeFailedPrecondition, "add at least one target with a schedule before activating")
			}
		}
		if out, err = q.SetMessageStatus(ctx, sqlc.SetMessageStatusParams{ID: cur.ID, UserID: uid, Status: target}); err != nil {
			return err
		}
		now := s.now()
		for _, sc := range schedules {
			rule, err := schedule.FromRow(sc)
			if err != nil {
				return err
			}
			if err := q.SetScheduleNextRun(ctx, sqlc.SetScheduleNextRunParams{ID: sc.ID, NextRunAt: schedule.NextRun(rule, sc.Enabled, now)}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, rpcErr(err)
	}
	if target == sqlc.MessageStatusActive {
		s.kickPlanner()
	}
	return &wv1.SetMessageStatusResponse{Message: protoMessage(out)}, nil
}

// AddTargets adds groups of the caller's account the caller can send to.
func (s *MessageService) AddTargets(ctx context.Context, req *wv1.AddTargetsRequest) (*wv1.AddTargetsResponse, error) {
	uid := auth.MustUser(ctx).ID
	var out []*wv1.Target
	err := s.inTx(ctx, func(q *sqlc.Queries) error {
		m, err := getMessage(ctx, q, uid, req.GetMessageId())
		if err != nil {
			return err
		}
		acc, err := q.GetAccountByUser(ctx, uid)
		if isNoRows(err) {
			return invalid("no WhatsApp account linked")
		}
		if err != nil {
			return err
		}
		groups, err := q.GetGroupsByJIDs(ctx, sqlc.GetGroupsByJIDsParams{UserID: uid, AccountID: acc.ID, Jids: req.GetGroupJids()})
		if err != nil {
			return err
		}
		ok := map[string]bool{}
		for _, g := range groups {
			if g.LeftAt == nil && canSend(g.IsAnnounce, g.SelfIsAdmin) {
				ok[g.Jid] = true
			}
		}
		var bad []string
		for _, j := range req.GetGroupJids() {
			if !ok[j] {
				bad = append(bad, j)
			}
		}
		if len(bad) > 0 {
			return invalid("groups not available (unknown, left or announce-only without admin rights): " + strings.Join(bad, ", "))
		}
		for _, j := range req.GetGroupJids() {
			// No row returned means the target already exists.
			if _, err := q.AddTarget(ctx, sqlc.AddTargetParams{MessageID: m.ID, UserID: uid, GroupJid: j}); err != nil && !isNoRows(err) {
				return err
			}
		}
		out, err = buildTargets(ctx, q, uid, m.ID, func(jid string) bool { return slices.Contains(req.GetGroupJids(), jid) })
		return err
	})
	if err != nil {
		return nil, rpcErr(err)
	}
	return &wv1.AddTargetsResponse{Targets: out}, nil
}

// RemoveTarget removes a target and its schedules.
func (s *MessageService) RemoveTarget(ctx context.Context, req *wv1.RemoveTargetRequest) (*wv1.RemoveTargetResponse, error) {
	id, err := parseID(req.GetTargetId())
	if err != nil {
		return nil, err
	}
	n, err := s.q.DeleteTarget(ctx, sqlc.DeleteTargetParams{ID: id, UserID: auth.MustUser(ctx).ID})
	if err != nil {
		return nil, internalErr(err)
	}
	if n == 0 {
		return nil, notFound("target")
	}
	return &wv1.RemoveTargetResponse{}, nil
}

func (s *MessageService) getTarget(ctx context.Context, q *sqlc.Queries, uid int64, raw string) (sqlc.Target, error) {
	id, err := parseID(raw)
	if err != nil {
		return sqlc.Target{}, err
	}
	t, err := q.GetTargetForUser(ctx, sqlc.GetTargetForUserParams{TargetID: id, UserID: uid})
	if isNoRows(err) {
		return sqlc.Target{}, notFound("target")
	}
	return t, err
}

// CreateSchedule adds an enabled schedule to a target.
func (s *MessageService) CreateSchedule(ctx context.Context, req *wv1.CreateScheduleRequest) (*wv1.CreateScheduleResponse, error) {
	uid := auth.MustUser(ctx).ID
	now := s.now()
	rule, err := s.parseRule(req.GetRule(), now)
	if err != nil {
		return nil, err
	}
	t, err := s.getTarget(ctx, s.q, uid, req.GetTargetId())
	if err != nil {
		return nil, rpcErr(err)
	}
	sc, err := s.q.CreateSchedule(ctx, schedule.ToParams(rule).Create(t.ID, uid, true, schedule.NextRun(rule, true, now)))
	if isNoRows(err) {
		return nil, notFound("target")
	}
	if err != nil {
		return nil, internalErr(err)
	}
	ps, err := protoSchedule(sc)
	if err != nil {
		return nil, internalErr(err)
	}
	s.kickPlanner()
	return &wv1.CreateScheduleResponse{Schedule: ps}, nil
}

// UpdateSchedule replaces a schedule's rule and enabled flag.
func (s *MessageService) UpdateSchedule(ctx context.Context, req *wv1.UpdateScheduleRequest) (*wv1.UpdateScheduleResponse, error) {
	uid := auth.MustUser(ctx).ID
	id, err := parseID(req.GetScheduleId())
	if err != nil {
		return nil, err
	}
	now := s.now()
	rule, err := s.parseRule(req.GetRule(), now)
	if err != nil {
		return nil, err
	}
	sc, err := s.q.UpdateSchedule(ctx, schedule.ToParams(rule).Update(id, uid, req.GetEnabled(), schedule.NextRun(rule, req.GetEnabled(), now)))
	if isNoRows(err) {
		return nil, notFound("schedule")
	}
	if err != nil {
		return nil, internalErr(err)
	}
	ps, err := protoSchedule(sc)
	if err != nil {
		return nil, internalErr(err)
	}
	s.kickPlanner()
	return &wv1.UpdateScheduleResponse{Schedule: ps}, nil
}

// DeleteSchedule deletes a schedule.
func (s *MessageService) DeleteSchedule(ctx context.Context, req *wv1.DeleteScheduleRequest) (*wv1.DeleteScheduleResponse, error) {
	id, err := parseID(req.GetScheduleId())
	if err != nil {
		return nil, err
	}
	n, err := s.q.DeleteSchedule(ctx, sqlc.DeleteScheduleParams{ID: id, UserID: auth.MustUser(ctx).ID})
	if err != nil {
		return nil, internalErr(err)
	}
	if n == 0 {
		return nil, notFound("schedule")
	}
	s.kickPlanner()
	return &wv1.DeleteScheduleResponse{}, nil
}

// CopySchedules copies every schedule of one target onto other targets of the same message.
func (s *MessageService) CopySchedules(ctx context.Context, req *wv1.CopySchedulesRequest) (*wv1.CopySchedulesResponse, error) {
	uid := auth.MustUser(ctx).ID
	count := 0
	err := s.inTx(ctx, func(q *sqlc.Queries) error {
		from, err := s.getTarget(ctx, q, uid, req.GetFromTargetId())
		if err != nil {
			return err
		}
		tos := make([]sqlc.Target, 0, len(req.GetToTargetIds()))
		for _, raw := range req.GetToTargetIds() {
			t, err := s.getTarget(ctx, q, uid, raw)
			if err != nil {
				return err
			}
			if t.MessageID != from.MessageID {
				return invalid("targets belong to different messages")
			}
			if t.ID != from.ID {
				tos = append(tos, t)
			}
		}
		src, err := q.ListSchedulesForTarget(ctx, sqlc.ListSchedulesForTargetParams{TargetID: from.ID, UserID: uid})
		if err != nil {
			return err
		}
		now := s.now()
		for _, t := range tos {
			for _, sc := range src {
				rule, err := schedule.FromRow(sc)
				if err != nil {
					return err
				}
				if _, err := q.CreateSchedule(ctx, schedule.ToParams(rule).Create(t.ID, uid, sc.Enabled, schedule.NextRun(rule, sc.Enabled, now))); err != nil {
					return err
				}
				count++
			}
		}
		return nil
	})
	if err != nil {
		return nil, rpcErr(err)
	}
	s.kickPlanner()
	return &wv1.CopySchedulesResponse{Count: int32(count)}, nil //nolint:gosec // bounded by request limits
}

// PreviewOccurrences lists upcoming occurrences of a rule without saving it.
func (s *MessageService) PreviewOccurrences(_ context.Context, req *wv1.PreviewOccurrencesRequest) (*wv1.PreviewOccurrencesResponse, error) {
	now := s.now()
	rule, err := s.parseRule(req.GetRule(), now)
	if err != nil {
		return nil, err
	}
	after := now
	if req.After != nil {
		after = req.GetAfter().AsTime()
	}
	occ := rule.Preview(after, int(req.GetCount()))
	out := make([]*timestamppb.Timestamp, 0, len(occ))
	for _, t := range occ {
		out = append(out, ts(t))
	}
	return &wv1.PreviewOccurrencesResponse{Occurrences: out}, nil
}

// SendNow enqueues an immediate delivery for each target.
func (s *MessageService) SendNow(ctx context.Context, req *wv1.SendNowRequest) (*wv1.SendNowResponse, error) {
	uid := auth.MustUser(ctx).ID
	now := s.now()
	accounts := map[int64]struct{}{}
	count := 0
	err := s.inTx(ctx, func(q *sqlc.Queries) error {
		for _, raw := range req.GetTargetIds() {
			t, err := s.getTarget(ctx, q, uid, raw)
			if err != nil {
				return err
			}
			if _, err := q.InsertDelivery(ctx, sqlc.InsertDeliveryParams{
				TargetID: &t.ID, MessageID: t.MessageID, AccountID: t.AccountID, GroupJid: t.GroupJid,
				ScheduledFor: now, Status: sqlc.DeliveryStatusPending, NextAttemptAt: now,
				WaMessageID: s.ids.NewMessageID(t.AccountID),
			}); err != nil {
				return err
			}
			accounts[t.AccountID] = struct{}{}
			count++
		}
		return nil
	})
	if err != nil {
		return nil, rpcErr(err)
	}
	if s.sender != nil {
		for id := range accounts {
			s.sender.Kick(id)
		}
	}
	return &wv1.SendNowResponse{Count: int32(count)}, nil //nolint:gosec // bounded by request limits
}
