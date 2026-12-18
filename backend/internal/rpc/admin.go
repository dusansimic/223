package rpc

import (
	"context"
	"strconv"

	"connectrpc.com/connect/v2"

	"github.com/dusansimic/223/backend/internal/auth"
	"github.com/dusansimic/223/backend/internal/db/sqlc"
	wv1 "github.com/dusansimic/223/backend/internal/gen/s223/v1"
)

// AdminService implements s223.v1.AdminService. The auth interceptor
// guarantees the caller is an admin.
type AdminService struct{ q *sqlc.Queries }

// NewAdminService creates the service.
func NewAdminService(q *sqlc.Queries) *AdminService { return &AdminService{q: q} }

func adminUser(u sqlc.User, st *sqlc.WaStatus) *wv1.AdminUser {
	au := &wv1.AdminUser{
		Id: strconv.FormatInt(u.ID, 10), Username: u.Username, IsAdmin: u.IsAdmin, Timezone: u.Timezone,
		Disabled: u.Disabled, CreatedAt: ts(u.CreatedAt), WaStatus: accountStatus(st),
		Locked: u.LockedAt != nil,
	}
	if u.LockedAt != nil {
		au.LockedAt = ts(*u.LockedAt)
	}
	return au
}

func userFromWARow(r sqlc.ListUsersWithWAStatusRow) sqlc.User {
	return sqlc.User{
		ID: r.ID, Username: r.Username, PasswordHash: r.PasswordHash, IsAdmin: r.IsAdmin,
		Disabled: r.Disabled, Timezone: r.Timezone, CreatedAt: r.CreatedAt,
		FailedLoginCount: r.FailedLoginCount, LoginStrikes: r.LoginStrikes,
		LoginBackoffUntil: r.LoginBackoffUntil, LockedAt: r.LockedAt,
	}
}

// ListUsers lists all users with their WhatsApp status.
func (s *AdminService) ListUsers(ctx context.Context, _ *wv1.ListUsersRequest) (*wv1.ListUsersResponse, error) {
	rows, err := s.q.ListUsersWithWAStatus(ctx)
	if err != nil {
		return nil, internalErr(err)
	}
	out := make([]*wv1.AdminUser, 0, len(rows))
	for _, r := range rows {
		out = append(out, adminUser(userFromWARow(r), r.WaStatus))
	}
	return &wv1.ListUsersResponse{Users: out}, nil
}

// CreateUser creates a user.
func (s *AdminService) CreateUser(ctx context.Context, req *wv1.CreateUserRequest) (*wv1.CreateUserResponse, error) {
	hash, err := auth.HashPassword(req.GetPassword())
	if err != nil {
		return nil, internalErr(err)
	}
	u, err := s.q.CreateUser(ctx, sqlc.CreateUserParams{Username: req.GetUsername(), PasswordHash: hash, IsAdmin: req.GetIsAdmin()})
	if isUniqueViolation(err) {
		return nil, connect.NewError(connect.CodeAlreadyExists, "username already taken")
	}
	if err != nil {
		return nil, internalErr(err)
	}
	return &wv1.CreateUserResponse{User: adminUser(u, nil)}, nil
}

// SetUserDisabled enables or disables a user; disabling revokes their sessions.
func (s *AdminService) SetUserDisabled(ctx context.Context, req *wv1.SetUserDisabledRequest) (*wv1.SetUserDisabledResponse, error) {
	id, err := parseID(req.GetUserId())
	if err != nil {
		return nil, err
	}
	if req.GetDisabled() && id == auth.MustUser(ctx).ID {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "you cannot disable yourself")
	}
	if _, err := s.q.SetUserDisabled(ctx, sqlc.SetUserDisabledParams{Disabled: req.GetDisabled(), ID: id}); err != nil {
		if isNoRows(err) {
			return nil, notFound("user")
		}
		return nil, internalErr(err)
	}
	if req.GetDisabled() {
		if _, err := s.q.DeleteSessionsForUser(ctx, id); err != nil {
			return nil, internalErr(err)
		}
	}
	r, err := s.q.GetUserWithWAStatus(ctx, id)
	if err != nil {
		return nil, internalErr(err)
	}
	return &wv1.SetUserDisabledResponse{User: adminUser(userFromWARow(sqlc.ListUsersWithWAStatusRow(r)), r.WaStatus)}, nil
}

// UnlockUser clears the lock and any backoff of a user.
func (s *AdminService) UnlockUser(ctx context.Context, req *wv1.UnlockUserRequest) (*wv1.UnlockUserResponse, error) {
	id, err := parseID(req.GetUserId())
	if err != nil {
		return nil, err
	}
	if _, err := s.q.UnlockUser(ctx, id); err != nil {
		if isNoRows(err) {
			return nil, notFound("user")
		}
		return nil, internalErr(err)
	}
	r, err := s.q.GetUserWithWAStatus(ctx, id)
	if err != nil {
		return nil, internalErr(err)
	}
	return &wv1.UnlockUserResponse{User: adminUser(userFromWARow(sqlc.ListUsersWithWAStatusRow(r)), r.WaStatus)}, nil
}

// ResetPassword sets a new password for a user and revokes their sessions.
func (s *AdminService) ResetPassword(ctx context.Context, req *wv1.ResetPasswordRequest) (*wv1.ResetPasswordResponse, error) {
	id, err := parseID(req.GetUserId())
	if err != nil {
		return nil, err
	}
	hash, err := auth.HashPassword(req.GetNewPassword())
	if err != nil {
		return nil, internalErr(err)
	}
	n, err := s.q.UpdatePassword(ctx, sqlc.UpdatePasswordParams{PasswordHash: hash, ID: id})
	if err != nil {
		return nil, internalErr(err)
	}
	if n == 0 {
		return nil, notFound("user")
	}
	if _, err := s.q.DeleteSessionsForUser(ctx, id); err != nil {
		return nil, internalErr(err)
	}
	return &wv1.ResetPasswordResponse{}, nil
}

// ListSessions lists active sessions, optionally for one user.
func (s *AdminService) ListSessions(ctx context.Context, req *wv1.ListSessionsRequest) (*wv1.ListSessionsResponse, error) {
	var uid *int64
	if req.UserId != nil {
		id, err := parseID(req.GetUserId())
		if err != nil {
			return nil, err
		}
		uid = &id
	}
	rows, err := s.q.ListAllSessions(ctx, uid)
	if err != nil {
		return nil, internalErr(err)
	}
	out := make([]*wv1.AdminSession, 0, len(rows))
	for _, r := range rows {
		out = append(out, &wv1.AdminSession{
			Id: auth.PublicID(r.TokenHash), UserId: strconv.FormatInt(r.UserID, 10), Username: r.Username,
			CreatedAt: ts(r.CreatedAt), LastSeenAt: ts(r.LastSeenAt), ExpiresAt: ts(r.ExpiresAt),
			UserAgent: deref(r.UserAgent), Ip: ipString(r.Ip),
		})
	}
	return &wv1.ListSessionsResponse{Sessions: out}, nil
}

// RevokeSession deletes any session by public ID.
func (s *AdminService) RevokeSession(ctx context.Context, req *wv1.RevokeSessionRequest) (*wv1.RevokeSessionResponse, error) {
	prefix, ok := auth.ParsePublicID(req.GetId())
	if !ok {
		return nil, notFound("session")
	}
	n, err := s.q.DeleteSessionByPrefix(ctx, prefix)
	if err != nil {
		return nil, internalErr(err)
	}
	if n == 0 {
		return nil, notFound("session")
	}
	return &wv1.RevokeSessionResponse{}, nil
}

// RevokeAllSessions deletes all sessions of a user.
func (s *AdminService) RevokeAllSessions(ctx context.Context, req *wv1.RevokeAllSessionsRequest) (*wv1.RevokeAllSessionsResponse, error) {
	id, err := parseID(req.GetUserId())
	if err != nil {
		return nil, err
	}
	n, err := s.q.DeleteSessionsForUser(ctx, id)
	if err != nil {
		return nil, internalErr(err)
	}
	return &wv1.RevokeAllSessionsResponse{Count: int32(n)}, nil //nolint:gosec // bounded by sessions per user
}
