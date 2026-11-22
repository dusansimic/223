package rpc

import (
	"context"
	"errors"

	"connectrpc.com/connect/v2"

	"github.com/dusan/wasched/backend/internal/auth"
	"github.com/dusan/wasched/backend/internal/db/sqlc"
	wv1 "github.com/dusan/wasched/backend/internal/gen/wasched/v1"
	"github.com/dusan/wasched/backend/internal/gen/wasched/v1/waschedv1connect"
	"github.com/dusan/wasched/backend/internal/metrics"
	"github.com/dusan/wasched/backend/internal/wa"
)

// WAManager is the part of *wa.Manager the RPC layer depends on.
type WAManager interface {
	StartQRPairing(ctx context.Context, userID int64) (<-chan wa.PairingEvent, error)
	StartPhonePairing(ctx context.Context, userID int64, phone string) (<-chan wa.PairingEvent, error)
	Unlink(ctx context.Context, userID int64) error
	SyncGroups(ctx context.Context, accountID int64, trigger string) (int, error)
	Status(accountID int64) (status, detail string, ok bool)
	NewMessageID(accountID int64) string
}

// WhatsAppService implements wasched.v1.WhatsAppService.
type WhatsAppService struct {
	q  *sqlc.Queries
	wa WAManager
}

var _ waschedv1connect.WhatsAppServiceHandler = (*WhatsAppService)(nil)

// NewWhatsAppService creates the service.
func NewWhatsAppService(q *sqlc.Queries, m WAManager) *WhatsAppService {
	return &WhatsAppService{q: q, wa: m}
}

// accountStatusSource reports the live in-memory status of an account (*wa.Manager).
type accountStatusSource interface {
	Status(accountID int64) (status, detail string, ok bool)
}

func (s *WhatsAppService) account(row sqlc.WaAccount) *wv1.Account { return protoAccount(row, s.wa) }

// protoAccount builds the API account, preferring the live status from src.
func protoAccount(row sqlc.WaAccount, src accountStatusSource) *wv1.Account {
	status, detail := row.Status, deref(row.StatusDetail)
	if st, d, ok := src.Status(row.ID); ok {
		status, detail = sqlc.WaStatus(st), d
	}
	st := status
	a := &wv1.Account{
		Status: accountStatus(&st), StatusDetail: detail, Phone: deref(row.Phone), PushName: deref(row.PushName),
	}
	if row.LinkedAt != nil {
		a.LinkedAt = ts(*row.LinkedAt)
	}
	if row.LastConnectedAt != nil {
		a.LastConnectedAt = ts(*row.LastConnectedAt)
	}
	if row.GroupsSyncedAt != nil {
		a.GroupsSyncedAt = ts(*row.GroupsSyncedAt)
	}
	return a
}

// GetAccount returns the caller's WhatsApp account, creating an unlinked one on demand.
func (s *WhatsAppService) GetAccount(ctx context.Context, _ *wv1.GetAccountRequest) (*wv1.GetAccountResponse, error) {
	row, err := s.q.GetOrCreateAccountForUser(ctx, auth.MustUser(ctx).ID)
	if err != nil {
		return nil, internalErr(err)
	}
	return &wv1.GetAccountResponse{Account: s.account(row)}, nil
}

func mapPairingStart(err error) error {
	switch {
	case errors.Is(err, wa.ErrPairingInProgress):
		return connect.NewError(connect.CodeFailedPrecondition, "pairing already in progress")
	case errors.Is(err, wa.ErrAlreadyLinked):
		return connect.NewError(connect.CodeAlreadyExists, "account is already linked")
	}
	return internalErr(err)
}

// pairingEvents forwards manager events to send until the channel closes.
func (s *WhatsAppService) pairingEvents(ctx context.Context, ch <-chan wa.PairingEvent, send func(*wv1.PairingEvent) error) error {
	for ev := range ch {
		pe := &wv1.PairingEvent{}
		switch ev.Type {
		case wa.PairingQR:
			pe.Event = &wv1.PairingEvent_Qr{Qr: &wv1.PairingQR{Code: ev.Code, TimeoutSeconds: int32(ev.Timeout.Seconds())}} //nolint:gosec // short duration
		case wa.PairingPhoneCode:
			pe.Event = &wv1.PairingEvent_PhoneCode{PhoneCode: &wv1.PairingPhoneCode{Code: ev.Code}}
		case wa.PairingHeartbeat:
			pe.Event = &wv1.PairingEvent_Heartbeat{Heartbeat: &wv1.PairingHeartbeat{}}
		case wa.PairingSuccess:
			row, err := s.q.GetAccountByUser(ctx, auth.MustUser(ctx).ID)
			if err != nil {
				return internalErr(err)
			}
			pe.Event = &wv1.PairingEvent_Success{Success: &wv1.PairingSuccess{Account: s.account(row)}}
		case wa.PairingTimeout:
			pe.Event = &wv1.PairingEvent_Timeout{Timeout: &wv1.PairingTimeout{}}
		case wa.PairingError:
			pe.Event = &wv1.PairingEvent_Error{Error: &wv1.PairingError{Message: ev.Err}}
		default:
			continue
		}
		if err := send(pe); err != nil {
			return err
		}
	}
	return nil
}

// StartPairing streams QR codes until the device is linked, times out or fails.
func (s *WhatsAppService) StartPairing(ctx context.Context, _ *wv1.StartPairingRequest, stream waschedv1connect.WhatsAppServiceStartPairingServerStream) error {
	ch, err := s.wa.StartQRPairing(ctx, auth.MustUser(ctx).ID)
	if err != nil {
		return mapPairingStart(err)
	}
	return s.pairingEvents(ctx, ch, func(e *wv1.PairingEvent) error {
		return stream.Send(&wv1.StartPairingResponse{Event: e})
	})
}

// StartPhonePairing streams a phone-link code, then the outcome.
func (s *WhatsAppService) StartPhonePairing(ctx context.Context, req *wv1.StartPhonePairingRequest, stream waschedv1connect.WhatsAppServiceStartPhonePairingServerStream) error {
	ch, err := s.wa.StartPhonePairing(ctx, auth.MustUser(ctx).ID, req.GetPhone())
	if err != nil {
		return mapPairingStart(err)
	}
	return s.pairingEvents(ctx, ch, func(e *wv1.PairingEvent) error {
		return stream.Send(&wv1.StartPhonePairingResponse{Event: e})
	})
}

// Unlink logs the account out of WhatsApp.
func (s *WhatsAppService) Unlink(ctx context.Context, _ *wv1.UnlinkRequest) (*wv1.UnlinkResponse, error) {
	if err := s.wa.Unlink(ctx, auth.MustUser(ctx).ID); err != nil {
		if errors.Is(err, wa.ErrNotLinked) {
			return nil, connect.NewError(connect.CodeFailedPrecondition, "account is not linked")
		}
		return nil, internalErr(err)
	}
	return &wv1.UnlinkResponse{}, nil
}

// SyncGroups refreshes the group list from WhatsApp.
func (s *WhatsAppService) SyncGroups(ctx context.Context, _ *wv1.SyncGroupsRequest) (*wv1.SyncGroupsResponse, error) {
	row, err := s.q.GetOrCreateAccountForUser(ctx, auth.MustUser(ctx).ID)
	if err != nil {
		return nil, internalErr(err)
	}
	n, err := s.wa.SyncGroups(ctx, row.ID, metrics.SyncManual)
	switch {
	case errors.Is(err, wa.ErrSyncRateLimited):
		return nil, connect.NewError(connect.CodeResourceExhausted, "groups were synced recently, try again in a minute")
	case errors.Is(err, wa.ErrNotConnected), errors.Is(err, wa.ErrNotLinked):
		return nil, connect.NewError(connect.CodeFailedPrecondition, "WhatsApp account is not connected")
	case err != nil:
		return nil, internalErr(err)
	}
	return &wv1.SyncGroupsResponse{Count: int32(n)}, nil //nolint:gosec // group count
}
