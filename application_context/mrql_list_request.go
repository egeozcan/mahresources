package application_context

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"mahresources/mrql"
)

// mrqlListRequest is what the statements of one list request share: a page
// checks its filter, and then translates it again for its rows, their count and
// their tags.
type mrqlListRequest struct {
	// ctx ends when the request does.
	ctx context.Context

	mu     sync.Mutex
	scopes map[uint]*mrql.ScopeLookup
}

func newMRQLListRequest(ctx context.Context) *mrqlListRequest {
	return &mrqlListRequest{ctx: ctx, scopes: map[uint]*mrql.ScopeLookup{}}
}

// scopeLookup returns the request's lookup for a caller confined to root, 0 for
// one who sees all. Without a request it returns a new one, because a context
// that lives longer would remember groups that have changed since.
func (r *mrqlListRequest) scopeLookup(root uint) *mrql.ScopeLookup {
	if r == nil {
		return mrql.NewScopeLookup(root)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.scopes[root] == nil {
		r.scopes[root] = mrql.NewScopeLookup(root)
	}
	return r.scopes[root]
}

// withMRQLFilterBound runs the reads of a list filtered by the MRQL expression
// expr, and ends them after the MRQL query timeout or when the request ends.
// The filter is the caller's own text and can be expensive, as a query can. A
// list without one runs as it is.
//
// read gets a copy of ctx whose handle keeps its transaction, scope and acting
// user. A read that was stopped returns a *MRQLFilterError and no result.
func withMRQLFilterBound[T any](ctx *MahresourcesContext, entity mrql.EntityType, expr string, read func(*MahresourcesContext) (T, error)) (T, error) {
	if expr == "" {
		return read(ctx)
	}
	timeout := ctx.mrqlQueryTimeout()
	bounded, cancel := context.WithTimeout(ctx.db.Statement.Context, timeout)
	defer cancel()
	if ctx.listRequest != nil {
		defer context.AfterFunc(ctx.listRequest.ctx, cancel)()
	}
	cp := *ctx
	cp.db = ctx.db.WithContext(bounded)

	started := time.Now()
	result, err := read(&cp)
	if err == nil || bounded.Err() == nil || isMRQLQueryError(err) {
		return result, err
	}
	var none T
	if !errors.Is(bounded.Err(), context.DeadlineExceeded) {
		return none, &MRQLFilterError{Message: "the request ended before the filter was done", err: bounded.Err()}
	}
	ctx.logMRQLTimeout(nil, &mrql.Query{Source: expr, EntityType: entity}, "list filter", "", started, bounded.Err())
	return none, &MRQLFilterError{
		Message: fmt.Sprintf("the filter took longer than %s and was stopped; make it narrower and try again", timeout),
		err:     bounded.Err(),
	}
}

// isMRQLQueryError reports whether err is about the expression itself, and not
// about the reads it led to.
func isMRQLQueryError(err error) bool {
	var parse *mrql.ParseError
	var validation *mrql.ValidationError
	var translate *mrql.TranslateError
	var scope *mrql.ScopeError
	return errors.As(err, &parse) || errors.As(err, &validation) || errors.As(err, &translate) || errors.As(err, &scope)
}
