package auth

import (
	"context"
	"net/netip"
)

// User is the authenticated principal attached to the request context.
type User struct {
	ID       int64
	Username string
	IsAdmin  bool
	Timezone string
}

type (
	userKey    struct{}
	sessionKey struct{}
	clientKey  struct{}
)

// WithUser attaches u to ctx.
func WithUser(ctx context.Context, u User) context.Context {
	return context.WithValue(ctx, userKey{}, u)
}

// UserFromContext returns the authenticated user, if any.
func UserFromContext(ctx context.Context) (User, bool) {
	u, ok := ctx.Value(userKey{}).(User)
	return u, ok
}

// MustUser returns the authenticated user and panics when there is none. It
// is safe inside handlers behind the auth interceptor (non-public procedures).
func MustUser(ctx context.Context) User {
	u, ok := UserFromContext(ctx)
	if !ok {
		panic("auth: no user in context (handler not behind the auth interceptor)") //nolint:forbidigo // programmer error
	}
	return u
}

// WithSessionHash attaches the current session's token hash to ctx.
func WithSessionHash(ctx context.Context, h []byte) context.Context {
	return context.WithValue(ctx, sessionKey{}, h)
}

// SessionHashFromContext returns the current session's token hash.
func SessionHashFromContext(ctx context.Context) ([]byte, bool) {
	h, ok := ctx.Value(sessionKey{}).([]byte)
	return h, ok
}

// ClientInfo describes the HTTP client behind a request.
type ClientInfo struct {
	IP        netip.Addr // zero value when unknown
	UserAgent string
}

// WithClientInfo attaches ci to ctx.
func WithClientInfo(ctx context.Context, ci ClientInfo) context.Context {
	return context.WithValue(ctx, clientKey{}, ci)
}

// ClientInfoFromContext returns the client info stored by ClientInfoMiddleware.
func ClientInfoFromContext(ctx context.Context) ClientInfo {
	ci, _ := ctx.Value(clientKey{}).(ClientInfo)
	return ci
}
