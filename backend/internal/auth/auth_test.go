package auth

import (
	"context"
	"net/http"
	"net/netip"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dusansimic/223/backend/internal/db/sqlc"
)

func TestPasswordHashVerify(t *testing.T) {
	h, err := HashPassword("correct horse battery")
	require.NoError(t, err)
	require.Contains(t, h, "$argon2id$")
	require.True(t, VerifyPassword("correct horse battery", h))
	require.False(t, VerifyPassword("wrong password!!", h))
	require.False(t, VerifyPassword("x", "not-a-hash"))
	BurnPasswordVerify("anything")
}

func TestSessions(t *testing.T) {
	pool := startPostgres(t)
	ctx := context.Background()
	q := sqlc.New(pool)
	u, err := q.CreateUser(ctx, sqlc.CreateUserParams{Username: "alice", PasswordHash: "x", IsAdmin: true})
	require.NoError(t, err)

	clock := time.Now().Truncate(time.Second)
	s := NewStore(q, true)
	s.now = func() time.Time { return clock }
	advance := func(d time.Duration) { clock = clock.Add(d) }

	tok, exp, err := s.NewSession(ctx, u.ID, "ua", netip.MustParseAddr("10.0.0.1"))
	require.NoError(t, err)
	require.Equal(t, clock.Add(SlidingLifetime), exp)

	got, hash, err := s.Lookup(ctx, tok)
	require.NoError(t, err)
	require.Equal(t, User{ID: u.ID, Username: "alice", IsAdmin: true, Timezone: "Europe/Belgrade"}, got)
	require.Len(t, PublicID(hash), 32)

	_, _, err = s.Lookup(ctx, "garbage")
	require.ErrorIs(t, err, ErrNoSession)

	// No touch within the hour.
	advance(30 * time.Minute)
	sess, err := s.LookupSession(ctx, tok)
	require.NoError(t, err)
	require.False(t, sess.Touched)

	// Sliding bump after more than an hour.
	advance(31 * time.Minute)
	sess, err = s.LookupSession(ctx, tok)
	require.NoError(t, err)
	require.True(t, sess.Touched)
	require.Equal(t, clock.Add(SlidingLifetime), sess.ExpiresAt)
	sess, err = s.LookupSession(ctx, tok)
	require.NoError(t, err)
	require.False(t, sess.Touched)

	// Cookie attributes.
	c := s.Cookie(tok, sess.ExpiresAt)
	require.True(t, c.HttpOnly)
	require.True(t, c.Secure)
	require.Equal(t, http.SameSiteLaxMode, c.SameSite)
	require.Equal(t, "/", c.Path)
	require.InDelta(t, SlidingLifetime.Seconds(), c.MaxAge, 5)

	// Delete.
	require.NoError(t, s.Delete(ctx, hash))
	_, _, err = s.Lookup(ctx, tok)
	require.ErrorIs(t, err, ErrNoSession)
}

func TestSessionExpiredAndAbsoluteCap(t *testing.T) {
	pool := startPostgres(t)
	ctx := context.Background()
	q := sqlc.New(pool)
	u, err := q.CreateUser(ctx, sqlc.CreateUserParams{Username: "bob", PasswordHash: "x"})
	require.NoError(t, err)

	clock := time.Now().Truncate(time.Second)
	s := NewStore(q, false)
	s.now = func() time.Time { return clock }

	// Idle expiry.
	tok, _, err := s.NewSession(ctx, u.ID, "", netip.Addr{})
	require.NoError(t, err)
	clock = clock.Add(SlidingLifetime + time.Minute)
	_, _, err = s.Lookup(ctx, tok)
	require.ErrorIs(t, err, ErrNoSession)

	// Absolute cap: keep it alive with visits every 29 days.
	clock = time.Now().Truncate(time.Second)
	start := clock
	tok, _, err = s.NewSession(ctx, u.ID, "", netip.Addr{})
	require.NoError(t, err)
	for range 3 {
		clock = clock.Add(29 * 24 * time.Hour)
		_, _, err = s.Lookup(ctx, tok)
		require.NoError(t, err)
	}
	// Expiry was clamped to created_at + 90d at the last touch (day 87).
	sess, err := s.LookupSession(ctx, tok)
	require.NoError(t, err)
	require.False(t, sess.ExpiresAt.After(start.Add(AbsoluteLifetime)))
	clock = start.Add(AbsoluteLifetime + time.Minute)
	_, _, err = s.Lookup(ctx, tok)
	require.ErrorIs(t, err, ErrNoSession)
}

func TestClientIP(t *testing.T) {
	pt, err := ParseTrustedProxies([]string{"172.18.0.0/16", "10.1.1.1"})
	require.NoError(t, err)
	req := func(remote string, xff ...string) *http.Request {
		r, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil)
		r.RemoteAddr = remote
		for _, x := range xff {
			r.Header.Add("X-Forwarded-For", x)
		}
		return r
	}
	tests := []struct {
		name string
		r    *http.Request
		want string
	}{
		{"untrusted peer ignores XFF", req("203.0.113.9:1234", "1.2.3.4"), "203.0.113.9"},
		{"trusted peer uses XFF", req("172.18.0.5:80", "198.51.100.7"), "198.51.100.7"},
		{"spoofed left entry ignored", req("172.18.0.5:80", "1.1.1.1, 198.51.100.7"), "198.51.100.7"},
		{"trusted chain skipped", req("172.18.0.5:80", "198.51.100.7, 10.1.1.1"), "198.51.100.7"},
		{"trusted peer, no XFF", req("172.18.0.5:80"), "172.18.0.5"},
		{"bare IP trusted", req("10.1.1.1:80", "198.51.100.8"), "198.51.100.8"},
		{"garbage XFF falls back to peer", req("172.18.0.5:80", "garbage"), "172.18.0.5"},
		{"ipv6 mapped peer", req("[::ffff:172.18.0.5]:80", "198.51.100.7"), "198.51.100.7"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, pt.ClientIP(tc.r).String())
		})
	}
	var none *ProxyTrust
	require.Equal(t, "172.18.0.5", none.ClientIP(req("172.18.0.5:80", "1.2.3.4")).String())
	_, err = ParseTrustedProxies([]string{"nope"})
	require.Error(t, err)
}

func TestLimiter(t *testing.T) {
	l := NewLimiter(5)
	now := time.Now()
	l.now = func() time.Time { return now }
	for range 5 {
		require.True(t, l.Allowed("k"))
		l.Fail("k")
	}
	require.False(t, l.Allowed("k"))
	require.True(t, l.Allowed("other"))
	now = now.Add(13 * time.Second) // ~1 token
	require.True(t, l.Allowed("k"))
	now = now.Add(2 * time.Minute)
	l.Cleanup()
	require.Empty(t, l.buckets)
}
