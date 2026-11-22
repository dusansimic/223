package auth

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"connectrpc.com/connect/v2"

	"github.com/dusan/wasched/backend/internal/gen/wasched/v1/waschedv1connect"
)

// Interceptor authenticates Connect calls (unary and streaming).
type Interceptor struct {
	store        *Store
	publicOrigin string
	public       map[string]struct{}
}

// NewInterceptor builds the auth interceptor. When publicOrigin is non-empty,
// requests carrying an Origin header that differs from it are rejected.
func NewInterceptor(store *Store, publicOrigin string) *Interceptor {
	return &Interceptor{
		store:        store,
		publicOrigin: publicOrigin,
		public:       map[string]struct{}{waschedv1connect.AuthServiceLoginProcedure: {}},
	}
}

// ServerInterceptor returns the interceptor as a connect.ServerInterceptor.
func (i *Interceptor) ServerInterceptor() connect.ServerInterceptor {
	return func(next connect.ServerFunc) connect.ServerFunc {
		return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
			info, _ := connect.CallInfoForServerContext(ctx)
			if info == nil {
				return connect.NewError(connect.CodeInternal, "missing call info")
			}
			if o := info.RequestHeader().Get("Origin"); o != "" && i.publicOrigin != "" && o != i.publicOrigin {
				return connect.NewError(connect.CodePermissionDenied, "origin not allowed")
			}
			if _, ok := i.public[spec.Procedure]; ok {
				return next(ctx, spec, stream)
			}
			token := cookieValue(info.RequestHeader().Values("Cookie"))
			if token == "" {
				return connect.NewError(connect.CodeUnauthenticated, "authentication required")
			}
			sess, err := i.store.LookupSession(ctx, token)
			if errors.Is(err, ErrNoSession) {
				return connect.NewError(connect.CodeUnauthenticated, "authentication required")
			}
			if err != nil {
				return connect.NewError(connect.CodeInternal, "session lookup failed").WithCause(err)
			}
			if strings.HasPrefix(spec.Procedure, "/"+waschedv1connect.AdminServiceName+"/") && !sess.User.IsAdmin {
				return connect.NewError(connect.CodePermissionDenied, "admin only")
			}
			if sess.Touched {
				SetCookie(info, i.store.Cookie(token, sess.ExpiresAt))
			}
			ctx = WithUser(ctx, sess.User)
			ctx = WithSessionHash(ctx, sess.Hash)
			return next(ctx, spec, stream)
		}
	}
}

func cookieValue(values []string) string {
	r := http.Request{Header: http.Header{"Cookie": values}}
	c, err := r.Cookie(CookieName)
	if err != nil {
		return ""
	}
	return c.Value
}

// SetCookie adds a Set-Cookie response header to the current RPC.
func SetCookie(info *connect.CallInfo, c *http.Cookie) {
	info.ResponseHeader().Add("Set-Cookie", c.String())
}
