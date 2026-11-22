package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/rs/zerolog"

	"github.com/dusan/wasched/backend/internal/db/sqlc"
)

// Session lifetime parameters.
const (
	CookieName       = "wasched_session"
	SlidingLifetime  = 30 * 24 * time.Hour
	AbsoluteLifetime = 90 * 24 * time.Hour
	TouchInterval    = time.Hour

	tokenBytes  = 32
	publicIDLen = 16
)

// ErrNoSession means the token is missing, malformed, unknown, expired or the
// user is disabled.
var ErrNoSession = errors.New("auth: no valid session")

// Session is the result of a successful lookup.
type Session struct {
	User      User
	Hash      []byte
	ExpiresAt time.Time
	// Touched is true when the expiry was extended by this lookup (the cookie
	// should then be refreshed).
	Touched bool
}

// Store manages sessions in Postgres.
type Store struct {
	q            *sqlc.Queries
	cookieSecure bool
	now          func() time.Time
}

// NewStore creates a session store. cookieSecure controls the cookie Secure flag.
func NewStore(q *sqlc.Queries, cookieSecure bool) *Store {
	return &Store{q: q, cookieSecure: cookieSecure, now: time.Now}
}

// HashToken returns the stored hash of a raw token.
func HashToken(raw []byte) []byte {
	h := sha256.Sum256(raw)
	return h[:]
}

// PublicID returns the API identifier of a session (hex of the first 16 bytes
// of the token hash).
func PublicID(hash []byte) string {
	if len(hash) > publicIDLen {
		hash = hash[:publicIDLen]
	}
	return hex.EncodeToString(hash)
}

// ParsePublicID decodes a session public ID into the hash prefix.
func ParsePublicID(id string) ([]byte, bool) {
	b, err := hex.DecodeString(id)
	if err != nil || len(b) != publicIDLen {
		return nil, false
	}
	return b, true
}

// NewSession creates a session and returns the raw cookie token and expiry.
func (s *Store) NewSession(ctx context.Context, userID int64, userAgent string, ip netip.Addr) (token string, expires time.Time, err error) {
	raw := make([]byte, tokenBytes)
	if _, err = rand.Read(raw); err != nil {
		return "", time.Time{}, fmt.Errorf("random token: %w", err)
	}
	now := s.now()
	expires = now.Add(SlidingLifetime)
	p := sqlc.CreateSessionParams{
		TokenHash: HashToken(raw),
		UserID:    userID,
		CreatedAt: now,
		ExpiresAt: expires,
	}
	if userAgent != "" {
		p.UserAgent = &userAgent
	}
	if ip.IsValid() {
		p.Ip = &ip
	}
	if _, err = s.q.CreateSession(ctx, p); err != nil {
		return "", time.Time{}, fmt.Errorf("create session: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw), expires, nil
}

// Lookup resolves a raw token to its user and session hash, sliding the expiry.
func (s *Store) Lookup(ctx context.Context, rawToken string) (User, []byte, error) {
	sess, err := s.LookupSession(ctx, rawToken)
	if err != nil {
		return User{}, nil, err
	}
	return sess.User, sess.Hash, nil
}

// LookupSession is like Lookup but returns the full session details.
func (s *Store) LookupSession(ctx context.Context, rawToken string) (Session, error) {
	raw, err := base64.RawURLEncoding.DecodeString(rawToken)
	if err != nil || len(raw) != tokenBytes {
		return Session{}, ErrNoSession
	}
	hash := HashToken(raw)
	now := s.now()
	row, err := s.q.GetSessionWithUser(ctx, sqlc.GetSessionWithUserParams{TokenHash: hash, Now: now})
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, ErrNoSession
	}
	if err != nil {
		return Session{}, fmt.Errorf("get session: %w", err)
	}
	hardCap := row.CreatedAt.Add(AbsoluteLifetime)
	if !now.Before(hardCap) {
		_, _ = s.q.DeleteSession(ctx, hash)
		return Session{}, ErrNoSession
	}
	sess := Session{
		User:      User{ID: row.UserID, Username: row.Username, IsAdmin: row.IsAdmin, Timezone: row.Timezone},
		Hash:      hash,
		ExpiresAt: row.ExpiresAt,
	}
	if now.Sub(row.LastSeenAt) >= TouchInterval {
		exp := now.Add(SlidingLifetime)
		if exp.After(hardCap) {
			exp = hardCap
		}
		if _, err := s.q.TouchSession(ctx, sqlc.TouchSessionParams{ExpiresAt: exp, LastSeenAt: now, TokenHash: hash}); err != nil {
			return Session{}, fmt.Errorf("touch session: %w", err)
		}
		sess.ExpiresAt = exp
		sess.Touched = true
	}
	return sess, nil
}

// Delete removes the session with the given hash.
func (s *Store) Delete(ctx context.Context, hash []byte) error {
	if _, err := s.q.DeleteSession(ctx, hash); err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}

// Cookie builds the session cookie for token expiring at expires.
func (s *Store) Cookie(token string, expires time.Time) *http.Cookie {
	maxAge := int(expires.Sub(s.now()).Seconds())
	if maxAge < 1 {
		maxAge = 1
	}
	return &http.Cookie{
		Name: CookieName, Value: token, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: s.cookieSecure, SameSite: http.SameSiteLaxMode,
	}
}

// ClearCookie builds a cookie that removes the session cookie.
func (s *Store) ClearCookie() *http.Cookie {
	return &http.Cookie{
		Name: CookieName, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: s.cookieSecure, SameSite: http.SameSiteLaxMode,
	}
}

// RunCleanup deletes expired sessions every interval until ctx is cancelled.
func (s *Store) RunCleanup(ctx context.Context, interval time.Duration, log zerolog.Logger) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			n, err := s.q.DeleteExpiredSessions(ctx)
			switch {
			case err != nil && ctx.Err() == nil:
				log.Error().Err(err).Msg("delete expired sessions")
			case n > 0:
				log.Info().Int64("deleted", n).Msg("expired sessions removed")
			}
		}
	}
}
