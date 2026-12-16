package auth

import (
	"context"
	"errors"
)

// ErrUnauthenticated is returned by RecheckAccount when the request's
// credential no longer resolves to an enabled account (disabled, deleted,
// logged out, token revoked). Handlers map it to 401.
var ErrUnauthenticated = errors.New("authentication required")

// ErrAccountRecheckUnavailable is returned by RecheckAccount when the account
// could not be read (a locked or unreachable database), as opposed to read and
// found gone or changed. Handlers map it to 503: the client should retry, not
// sign in again.
var ErrAccountRecheckUnavailable = errors.New("the account could not be checked; try again")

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

// HasAccountRecheck reports whether ctx belongs to an HTTP request that went
// through the server's account recheck, that is, one whose principal was
// authorized against the account as it was when the request started.
func HasAccountRecheck(ctx context.Context) bool {
	fn, ok := ctx.Value(accountRecheckKey{}).(func() error)
	return ok && fn != nil
}
