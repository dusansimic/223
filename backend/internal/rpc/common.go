package rpc

import (
	"context"
	"errors"
	"net/netip"
	"strconv"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/dusan/wasched/backend/internal/db/sqlc"
	wv1 "github.com/dusan/wasched/backend/internal/gen/wasched/v1"
)

func internalErr(err error) error {
	return connect.NewError(connect.CodeInternal, "internal error").WithCause(err)
}

func notFound(what string) error { return connect.NewError(connect.CodeNotFound, what+" not found") }

func parseID(s string) (int64, error) {
	id, err := strconv.ParseInt(s, 10, 64)
	if err != nil || id <= 0 {
		return 0, connect.NewError(connect.CodeInvalidArgument, "invalid id")
	}
	return id, nil
}

func isUniqueViolation(err error) bool {
	pgErr, ok := errors.AsType[*pgconn.PgError](err)
	return ok && pgErr.Code == "23505"
}

func isNoRows(err error) bool { return errors.Is(err, pgx.ErrNoRows) }

func ts(t time.Time) *timestamppb.Timestamp { return timestamppb.New(t) }

func ipString(a *netip.Addr) string {
	if a == nil {
		return ""
	}
	return a.String()
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func protoUser(u sqlc.User) *wv1.User {
	return &wv1.User{Id: strconv.FormatInt(u.ID, 10), Username: u.Username, IsAdmin: u.IsAdmin, Timezone: u.Timezone}
}

// accountStatus maps a (possibly missing) wa_accounts status to the proto enum.
func accountStatus(s *sqlc.WaStatus) wv1.AccountStatus {
	if s == nil {
		return wv1.AccountStatus_ACCOUNT_STATUS_UNLINKED
	}
	switch *s {
	case sqlc.WaStatusUnlinked:
		return wv1.AccountStatus_ACCOUNT_STATUS_UNLINKED
	case sqlc.WaStatusPairing:
		return wv1.AccountStatus_ACCOUNT_STATUS_PAIRING
	case sqlc.WaStatusConnecting:
		return wv1.AccountStatus_ACCOUNT_STATUS_CONNECTING
	case sqlc.WaStatusConnected:
		return wv1.AccountStatus_ACCOUNT_STATUS_CONNECTED
	case sqlc.WaStatusDisconnected:
		return wv1.AccountStatus_ACCOUNT_STATUS_DISCONNECTED
	case sqlc.WaStatusLoggedOut:
		return wv1.AccountStatus_ACCOUNT_STATUS_LOGGED_OUT
	case sqlc.WaStatusBanned:
		return wv1.AccountStatus_ACCOUNT_STATUS_BANNED
	}
	return wv1.AccountStatus_ACCOUNT_STATUS_UNSPECIFIED
}

func callInfo(ctx context.Context) (*connect.CallInfo, error) {
	info, ok := connect.CallInfoForServerContext(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeInternal, "missing call info")
	}
	return info, nil
}
