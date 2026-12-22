package application_context

import (
	"context"
	"errors"

	"mahresources/mrql"
)

// mrqlScopeConditionResolver returns the resolver for one set of translate
// options (mrql.TranslateOptions.ResolveScopeCondition). It hides groups
// outside a confined principal's subtree, whatever handle ctx has. The lookup
// remembers each group, because a bucketed GROUP BY translates the filter once
// per bucket, a cross-entity query once per entity, and a list request once
// per statement (see mrqlListRequest).
func (ctx *MahresourcesContext) mrqlScopeConditionResolver() mrql.ScopeConditionResolver {
	root, _, deny := ctx.principalForcedScope()
	if deny {
		root = mrql.UnresolvedScopeSentinel
	}
	lookup := ctx.listRequest.scopeLookup(root)
	return func(reqCtx context.Context, q *mrql.Query, cond *mrql.ScopeCondition) ([]uint, error) {
		ids, err := lookup.Condition(ctx.db.WithContext(reqCtx), q, cond)
		if err != nil {
			return nil, ctx.suggestScopeGroup(reqCtx, err)
		}
		return ids, nil
	}
}

// suggestScopeGroup adds the closest visible group name to the error about a
// scope group that was not found, and returns any other error as it is.
func (ctx *MahresourcesContext) suggestScopeGroup(reqCtx context.Context, err error) error {
	var missing *mrql.ScopeError
	if !errors.As(err, &missing) || missing.MissingName == "" {
		return err
	}
	reqCtx, cancel := context.WithTimeout(reqCtx, MRQLNameLookupTimeout)
	defer cancel()
	suggestion := didYouMean(ctx.closestMRQLName(reqCtx, mrql.NameGroup, missing.MissingName))
	if suggestion == "" {
		return err
	}
	suggested := *missing
	suggested.Message += "." + suggestion
	return &suggested
}
