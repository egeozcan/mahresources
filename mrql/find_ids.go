package mrql

import (
	"context"
	"strconv"
	"strings"
)

// IDFinder runs query, which selects one column of IDs, and returns them. It
// returns ok=false for an error and for a list too long to write into a query.
type IDFinder func(ctx context.Context, query string, args ...interface{}) (ids []uint, ok bool)

// findIDs runs query through TranslateOptions.FindIDs, under the context of the
// query being translated.
func (tc *translateContext) findIDs(query string, args ...interface{}) ([]uint, bool) {
	if tc.opts.FindIDs == nil {
		return nil, false
	}
	ctx := context.Background()
	if tc.db.Statement != nil && tc.db.Statement.Context != nil {
		ctx = tc.db.Statement.Context
	}
	return tc.opts.FindIDs(ctx, query, args...)
}

// inIDs tests col for membership in ids. The IDs stand in the SQL itself:
// PostgreSQL can plan a prepared statement without looking at its parameters,
// and then assumes an average ID again.
func inIDs(col string, ids []uint) string {
	if len(ids) == 0 {
		return "1 = 0"
	}
	list := make([]string, len(ids))
	for i, id := range ids {
		list[i] = strconv.FormatUint(uint64(id), 10)
	}
	return col + " IN (" + strings.Join(list, ",") + ")"
}
