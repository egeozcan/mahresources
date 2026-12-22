package application_context

import (
	"context"
	"fmt"
	"sync"

	"mahresources/mrql"
)

// maxFoundIDs bounds how many IDs a condition of a query is replaced with. A
// condition that more rows meet stays in the query.
const maxFoundIDs = 1000

// mrqlIDFinder returns the finder for one set of translate options
// (mrql.TranslateOptions.FindIDs). It remembers every answer, so a query that
// is translated once per entity type or once per bucket reads each list once.
func (ctx *MahresourcesContext) mrqlIDFinder() mrql.IDFinder {
	type answer struct {
		ids []uint
		ok  bool
	}
	var mu sync.Mutex
	seen := map[string]answer{}
	return func(reqCtx context.Context, query string, args ...interface{}) ([]uint, bool) {
		mu.Lock()
		defer mu.Unlock()
		key := fmt.Sprintf("%s %#v", query, args)
		if a, hit := seen[key]; hit {
			return a.ids, a.ok
		}
		var ids []uint
		err := ctx.db.WithContext(reqCtx).Raw(query+" LIMIT ?", append(args[:len(args):len(args)], maxFoundIDs+1)...).Scan(&ids).Error
		a := answer{ids: ids, ok: err == nil && len(ids) <= maxFoundIDs}
		seen[key] = a
		return a.ids, a.ok
	}
}
