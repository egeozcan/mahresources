package auth

import (
	"context"
	"errors"
)

// ErrUnauthenticated is returned by RecheckAccount when the request's
// credential no longer resolves to an enabled account (disabled, deleted,
// logged out, token revoked). Handlers map it to 401.
var ErrUnauthenticated = errors.New("authentication required")

type accountRecheckKey struct{}

// WithAccountRecheck returns a context carrying fn, a function that re-resolves
// the request's credential against the current state of the account and
// returns nil only while it still resolves to the account (role and scope
// group included) the request was authorized as.
func WithAccountRecheck(ctx context.Context, fn func() error) context.Context {
	return context.WithValue(ctx, accountRecheckKey{}, fn)
}

// RecheckAccount runs the recheck installed by WithAccountRecheck. It returns
// nil when none is installed (authentication off, safe methods, public paths,
// or a super-user principal), so callers can call it unconditionally right
// before a mutation that does not go through a request-bound DB handle.
func RecheckAccount(ctx context.Context) error {
	if fn, ok := ctx.Value(accountRecheckKey{}).(func() error); ok && fn != nil {
		return fn()
	}
	return nil
}
