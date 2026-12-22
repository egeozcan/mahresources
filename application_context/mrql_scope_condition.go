package application_context

import (
	"context"
	"errors"
	"sync"

	"mahresources/mrql"
)

// mrqlScopeConditionResolver returns the resolver for one set of translate
// options (mrql.TranslateOptions.ResolveScopeCondition). It hides groups
// outside a confined principal's subtree, whatever handle ctx has, and it
// remembers each condition's groups, because a bucketed GROUP BY translates the
// filter once per bucket and a cross-entity query once per entity.
func (ctx *MahresourcesContext) mrqlScopeConditionResolver() mrql.ScopeConditionResolver {
	root, _, deny := ctx.principalForcedScope()
	if deny {
		root = mrql.UnresolvedScopeSentinel
	}
	var mu sync.Mutex
	resolved := map[*mrql.ScopeCondition][]uint{}
	return func(reqCtx context.Context, cond *mrql.ScopeCondition) ([]uint, error) {
		mu.Lock()
		defer mu.Unlock()
		if ids, ok := resolved[cond]; ok {
			return ids, nil
		}
		ids, err := mrql.ResolveScopeCondition(cond, ctx.db.WithContext(reqCtx), root)
		if err != nil {
			return nil, ctx.suggestScopeGroup(reqCtx, err)
		}
		resolved[cond] = ids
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
