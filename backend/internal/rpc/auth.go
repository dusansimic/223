package rpc

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/dusansimic/223/backend/internal/auth"
	"github.com/dusansimic/223/backend/internal/db/sqlc"
	wv1 "github.com/dusansimic/223/backend/internal/gen/s223/v1"
	"github.com/dusansimic/223/backend/internal/metrics"
)

const (
	loginFailuresPerMinute = 5
	maxLoginFailures       = 3                // wrong passwords before a backoff
	loginBackoff           = 60 * time.Second // wait after maxLoginFailures wrong passwords
	maxLoginStrikes        = 2                // backoffs before the account is locked
)

var errAccountLocked = connect.NewError(connect.CodePermissionDenied,
	"account locked after too many failed sign-in attempts; ask an administrator to unlock it")

func backoffError(remaining time.Duration) error {
	secs := max(int(math.Ceil(remaining.Seconds())), 1)
	return connect.NewError(connect.CodeResourceExhausted,
		fmt.Sprintf("too many failed sign-in attempts, try again in %d s", secs))
}

// AuthOptions tunes NewAuthService. Zero values select the defaults.
type AuthOptions struct {
	// FailuresPerMinute is the in-memory limit of failed logins per IP and per username.
	FailuresPerMinute int
}

// AuthService implements s223.v1.AuthService.
type AuthService struct {
	q       *sqlc.Queries
	store   *auth.Store
	metrics *metrics.AuthMetrics
	ipLim   *auth.Limiter
	userLim *auth.Limiter
	now     func() time.Time
}

// NewAuthService creates the service. m may be nil.
func NewAuthService(q *sqlc.Queries, store *auth.Store, m *metrics.AuthMetrics, opts AuthOptions) *AuthService {
	perMinute := opts.FailuresPerMinute
	if perMinute <= 0 {
		perMinute = loginFailuresPerMinute
	}
	return &AuthService{
		q: q, store: store, metrics: m, now: time.Now,
		ipLim: auth.NewLimiter(perMinute), userLim: auth.NewLimiter(perMinute),
	}
}

// Run cleans up the rate limiters until ctx is cancelled.
func (s *AuthService) Run(ctx context.Context) {
	go s.ipLim.Run(ctx)
	s.userLim.Run(ctx)
}

func (s *AuthService) observe(result string) {
	if s.metrics != nil {
		s.metrics.Login(result)
	}
}

// Login authenticates and sets the session cookie.
func (s *AuthService) Login(ctx context.Context, req *wv1.LoginRequest) (*wv1.LoginResponse, error) {
	info, err := callInfo(ctx)
	if err != nil {
		return nil, err
	}
	ci := auth.ClientInfoFromContext(ctx)
	ipKey := "unknown"
	if ci.IP.IsValid() {
		ipKey = ci.IP.String()
	}
	username := strings.ToLower(strings.TrimSpace(req.GetUsername()))

	if !s.ipLim.Allowed(ipKey) || !s.userLim.Allowed(username) {
		s.observe(metrics.LoginRateLimited)
		return nil, connect.NewError(connect.CodeResourceExhausted, "too many login attempts, try again later")
	}
	fail := func() error {
		s.ipLim.Fail(ipKey)
		s.userLim.Fail(username)
		s.observe(metrics.LoginBadCredentials)
		return connect.NewError(connect.CodeUnauthenticated, "invalid username or password")
	}

	u, err := s.q.GetUserByUsername(ctx, username)
	if isNoRows(err) {
		auth.BurnPasswordVerify(req.GetPassword())
		return nil, fail()
	}
	if err != nil {
		return nil, internalErr(err)
	}
	if u.LockedAt != nil {
		s.observe(metrics.LoginLocked)
		return nil, errAccountLocked
	}
	if now := s.now(); u.LoginBackoffUntil != nil && u.LoginBackoffUntil.After(now) {
		s.observe(metrics.LoginBackoff)
		return nil, backoffError(u.LoginBackoffUntil.Sub(now))
	}
	if !auth.VerifyPassword(req.GetPassword(), u.PasswordHash) {
		failErr := fail()
		res, err := s.q.RecordLoginFailure(ctx, sqlc.RecordLoginFailureParams{
			MaxFailures: maxLoginFailures, MaxStrikes: maxLoginStrikes, ID: u.ID,
			Backoff: pgtype.Interval{Microseconds: loginBackoff.Microseconds(), Valid: true},
		})
		switch {
		case isNoRows(err):
			// A parallel request already started a backoff or lock.
			return nil, failErr
		case err != nil:
			return nil, internalErr(err)
		case res.LockedAt != nil:
			if s.metrics != nil {
				s.metrics.Lockout()
			}
			return nil, errAccountLocked
		case res.LoginBackoffUntil != nil:
			return nil, backoffError(loginBackoff)
		}
		return nil, failErr
	}
	if err := s.q.ResetLoginFailures(ctx, u.ID); err != nil {
		return nil, internalErr(err)
	}
	if u.Disabled {
		s.observe(metrics.LoginDisabled)
		return nil, connect.NewError(connect.CodePermissionDenied, "account disabled")
	}
	token, exp, err := s.store.NewSession(ctx, u.ID, ci.UserAgent, ci.IP)
	if err != nil {
		return nil, internalErr(err)
	}
	auth.SetCookie(info, s.store.Cookie(token, exp))
	s.observe(metrics.LoginSuccess)
	return &wv1.LoginResponse{User: protoUser(u)}, nil
}

// Logout deletes the current session and clears the cookie.
func (s *AuthService) Logout(ctx context.Context, _ *wv1.LogoutRequest) (*wv1.LogoutResponse, error) {
	info, err := callInfo(ctx)
	if err != nil {
		return nil, err
	}
	if h, ok := auth.SessionHashFromContext(ctx); ok {
		if err := s.store.Delete(ctx, h); err != nil {
			return nil, internalErr(err)
		}
	}
	auth.SetCookie(info, s.store.ClearCookie())
	return &wv1.LogoutResponse{}, nil
}

// Me returns the current user.
func (s *AuthService) Me(ctx context.Context, _ *wv1.MeRequest) (*wv1.MeResponse, error) {
	u, err := s.q.GetUserByID(ctx, auth.MustUser(ctx).ID)
	if err != nil {
		return nil, internalErr(err)
	}
	return &wv1.MeResponse{User: protoUser(u)}, nil
}

// ChangePassword verifies the old password, sets the new one and revokes all
// other sessions.
func (s *AuthService) ChangePassword(ctx context.Context, req *wv1.ChangePasswordRequest) (*wv1.ChangePasswordResponse, error) {
	cur := auth.MustUser(ctx)
	u, err := s.q.GetUserByID(ctx, cur.ID)
	if err != nil {
		return nil, internalErr(err)
	}
	if !auth.VerifyPassword(req.GetOldPassword(), u.PasswordHash) {
		return nil, connect.NewError(connect.CodePermissionDenied, "old password is incorrect")
	}
	hash, err := auth.HashPassword(req.GetNewPassword())
	if err != nil {
		return nil, internalErr(err)
	}
	if _, err := s.q.UpdatePassword(ctx, sqlc.UpdatePasswordParams{PasswordHash: hash, ID: cur.ID}); err != nil {
		return nil, internalErr(err)
	}
	keep, _ := auth.SessionHashFromContext(ctx)
	if _, err := s.q.DeleteOtherSessionsForUser(ctx, sqlc.DeleteOtherSessionsForUserParams{UserID: cur.ID, KeepTokenHash: keep}); err != nil {
		return nil, internalErr(err)
	}
	return &wv1.ChangePasswordResponse{}, nil
}

// ListMySessions lists the caller's active sessions.
func (s *AuthService) ListMySessions(ctx context.Context, _ *wv1.ListMySessionsRequest) (*wv1.ListMySessionsResponse, error) {
	rows, err := s.q.ListSessionsForUser(ctx, auth.MustUser(ctx).ID)
	if err != nil {
		return nil, internalErr(err)
	}
	cur, _ := auth.SessionHashFromContext(ctx)
	curID := auth.PublicID(cur)
	out := make([]*wv1.Session, 0, len(rows))
	for _, r := range rows {
		id := auth.PublicID(r.TokenHash)
		out = append(out, &wv1.Session{
			Id: id, CreatedAt: ts(r.CreatedAt), LastSeenAt: ts(r.LastSeenAt), ExpiresAt: ts(r.ExpiresAt),
			UserAgent: deref(r.UserAgent), Ip: ipString(r.Ip), Current: len(cur) > 0 && id == curID,
		})
	}
	return &wv1.ListMySessionsResponse{Sessions: out}, nil
}

// RevokeMySession deletes one of the caller's sessions.
func (s *AuthService) RevokeMySession(ctx context.Context, req *wv1.RevokeMySessionRequest) (*wv1.RevokeMySessionResponse, error) {
	prefix, ok := auth.ParsePublicID(req.GetId())
	if !ok {
		return nil, notFound("session")
	}
	n, err := s.q.DeleteSessionByPrefixForUser(ctx, sqlc.DeleteSessionByPrefixForUserParams{
		Prefix: prefix, UserID: auth.MustUser(ctx).ID,
	})
	if err != nil {
		return nil, internalErr(err)
	}
	if n == 0 {
		return nil, notFound("session")
	}
	if cur, ok := auth.SessionHashFromContext(ctx); ok && auth.PublicID(cur) == req.GetId() {
		if info, err := callInfo(ctx); err == nil {
			auth.SetCookie(info, s.store.ClearCookie())
		}
	}
	return &wv1.RevokeMySessionResponse{}, nil
}

// UpdateSettings updates the caller's timezone.
func (s *AuthService) UpdateSettings(ctx context.Context, req *wv1.UpdateSettingsRequest) (*wv1.UpdateSettingsResponse, error) {
	tz := req.GetTimezone()
	if tz == "Local" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "invalid timezone")
	}
	if _, err := time.LoadLocation(tz); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "invalid timezone")
	}
	u, err := s.q.UpdateUserTimezone(ctx, sqlc.UpdateUserTimezoneParams{Timezone: tz, ID: auth.MustUser(ctx).ID})
	if err != nil {
		return nil, internalErr(err)
	}
	return &wv1.UpdateSettingsResponse{User: protoUser(u)}, nil
}
