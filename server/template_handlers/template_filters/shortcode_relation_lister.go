package template_filters

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"time"

	"mahresources/application_context"
	"mahresources/models"
	"mahresources/shortcodes"
)

// RelationListerContext is what [relations] needs from the application: the
// typed-relation and link listings, the far-group details a typed block body
// may read, the timeout that bounds them, and the logger for their failures.
type RelationListerContext interface {
	IsEntityVisibleForTemplateRelations(entityType string, id uint) (bool, error)
	ListGroupRelationsForTemplate(context.Context, shortcodes.RelationsRequest) ([]shortcodes.RelationEntry, error)
	ListLinkedEntitiesForTemplate(context.Context, shortcodes.RelationsRequest) ([]shortcodes.RelationEntry, error)
	LoadRelatedGroupDetails(context.Context, []uint) ([]models.Group, error)
	MRQLQueryTimeout() time.Duration
	Logger() *application_context.Logger
}

// relationCall is one lookup of the page cache: done closes when entries and
// err are set.
type relationCall struct {
	done    chan struct{}
	entries []shortcodes.RelationEntry
	err     error
}

// BuildRelationLister returns the [relations] lister for one render, or nil
// when appCtx is missing (a nil interface or a typed-nil pointer), which makes
// [relations] render its "unavailable" comment.
//
// Each statement takes one unit of the page query budget: the listing always,
// and, for typed relations, the far-group details when the request asks for
// them (a link listing reads them in its own statement). Identical
// requests on the page are served from a small cache and cost nothing; the
// slots of one page may render concurrently, so an identical request waits for
// the one in flight rather than spending budget on a second. Only successes
// are cached. Each lookup runs under the MRQL query timeout.
func BuildRelationLister(appCtx RelationListerContext) shortcodes.RelationLister {
	if appCtx == nil {
		return nil
	}
	if v := reflect.ValueOf(appCtx); v.Kind() == reflect.Ptr && v.IsNil() {
		return nil
	}
	var mu sync.Mutex
	calls := map[shortcodes.RelationsRequest]*relationCall{}
	return func(reqCtx context.Context, req shortcodes.RelationsRequest) ([]shortcodes.RelationEntry, error) {
		if ok, err := appCtx.IsEntityVisibleForTemplateRelations(req.EntityType, req.EntityID); !ok {
			return nil, err
		}
		mu.Lock()
		if c, ok := calls[req]; ok {
			mu.Unlock()
			select {
			case <-c.done:
				return c.entries, c.err
			case <-reqCtx.Done():
				return nil, reqCtx.Err()
			}
		}
		c := &relationCall{done: make(chan struct{})}
		calls[req] = c
		mu.Unlock()

		c.entries, c.err = lookupRelations(reqCtx, appCtx, req)
		if c.err != nil {
			mu.Lock()
			delete(calls, req)
			mu.Unlock()
		}
		close(c.done)
		return c.entries, c.err
	}
}

// chargeLookupStatement takes one unit of the page budget for one statement.
func chargeLookupStatement(reqCtx context.Context, appCtx budgetLogger) error {
	return chargeLookupStatementWith(reqCtx, appCtx, shortcodes.ErrRelationsBudget)
}

// chargeLookupStatementWith takes one unit of the page budget for one
// statement and wraps sentinel when the budget is exceeded.
func chargeLookupStatementWith(reqCtx context.Context, appCtx budgetLogger, sentinel error) error {
	budget := shortcodes.QueryBudgetFrom(reqCtx)
	if budget == nil || budget.Allow() {
		return nil
	}
	if budget.MarkExceeded() {
		logPageQueryBudgetExceeded(appCtx, budget.Limit())
	}
	return fmt.Errorf("%w: inline query budget exceeded (%d per page); refine templates or raise -mrql-page-query-budget",
		sentinel, budget.Limit())
}

// lookupRelations runs the listing statement and, for typed relations when
// asked, the details statement, each charged to the page budget, under one
// MRQL timeout.
func lookupRelations(reqCtx context.Context, appCtx RelationListerContext, req shortcodes.RelationsRequest) ([]shortcodes.RelationEntry, error) {
	if err := chargeLookupStatement(reqCtx, appCtx); err != nil {
		return nil, err
	}
	// WithTimeout keeps an earlier parent deadline, such as the deferred
	// endpoint's.
	bounded, cancel := context.WithTimeout(reqCtx, appCtx.MRQLQueryTimeout())
	defer cancel()
	listing := appCtx.ListLinkedEntitiesForTemplate
	if req.Kind == shortcodes.RelationsKindTyped {
		listing = appCtx.ListGroupRelationsForTemplate
	}
	entries, err := listing(bounded, req)
	if err == nil && req.Kind == shortcodes.RelationsKindTyped && req.Details && len(entries) > 0 {
		if err := chargeLookupStatement(reqCtx, appCtx); err != nil {
			return nil, err
		}
		err = mergeRelatedGroupDetails(bounded, appCtx, entries)
	}
	if err != nil {
		if !errors.Is(err, shortcodes.ErrRelationsUnavailable) {
			appCtx.Logger().Warning(models.LogActionSystem, "shortcode", nil, "",
				fmt.Sprintf("[relations] lookup for %s %d failed: %v", req.EntityType, req.EntityID, err),
				map[string]interface{}{"entityType": req.EntityType, "entityId": req.EntityID, "kind": req.Kind, "direction": req.Direction, "type": req.Type})
		}
		return nil, err
	}
	return entries, nil
}

// mergeRelatedGroupDetails loads the far groups' Description and Meta once per
// distinct group and writes them onto every entry that names it.
func mergeRelatedGroupDetails(ctx context.Context, appCtx RelationListerContext, entries []shortcodes.RelationEntry) error {
	seen := make(map[uint]bool, len(entries))
	ids := make([]uint, 0, len(entries))
	for _, e := range entries {
		if !seen[e.EntityID] {
			seen[e.EntityID] = true
			ids = append(ids, e.EntityID)
		}
	}
	groups, err := appCtx.LoadRelatedGroupDetails(ctx, ids)
	if err != nil {
		return err
	}
	byID := make(map[uint]*models.Group, len(groups))
	for i := range groups {
		byID[groups[i].ID] = &groups[i]
	}
	for i := range entries {
		if g := byID[entries[i].EntityID]; g != nil {
			entries[i].EntityDescription = g.Description
			if len(g.Meta) > 0 {
				entries[i].EntityMeta = []byte(g.Meta)
			}
		}
	}
	return nil
}
