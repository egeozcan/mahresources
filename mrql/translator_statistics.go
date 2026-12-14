package mrql

import (
	"fmt"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// metaAbsLimit is the magnitude at and above which a numeric meta value counts
// as non-numeric on both dialects (the numeric meta rule), so a 1e308 or 1e400
// never reaches an aggregate where PostgreSQL's float8 cast would overflow.
const metaAbsLimit = "1e300"

// sqliteMetaNumericExpr is the numeric meta rule on SQLite, in pure SQL so it
// works on every connection (including plain-driver test handles).
//
// A value is a number when it is a JSON number (integer or real) or a JSON
// string whose whole text is a plain decimal: the PostgreSQL rule
// pgMetaNumericTextExpr applies, ^-?[0-9]+(\.[0-9]+)?$. Booleans, null,
// objects, arrays, "12abc" and "1e3" are NULL, and so is any value whose
// magnitude is 1e300 or more.
//
// The text test spells that regex out with GLOB:
//
//	only digits, '-' and '.'             NOT GLOB '*[^-0-9.]*'
//	starts with a digit or '-'           GLOB '[-0-9]*'
//	'-' only as the first character      NOT GLOB '?*-*'
//	not just "-", not "-.5"              <> '-' and NOT GLOB '-.*'
//	no trailing '.', at most one '.'     NOT GLOB '*.' and NOT GLOB '*.*.*'
func sqliteMetaNumericExpr(alias string, segments []string) string {
	path := "$." + strings.Join(segments, ".")
	meta := metaColumn(alias)
	t := fmt.Sprintf("json_type(%s, '%s')", meta, path)
	v := fmt.Sprintf("json_extract(%s, '%s')", meta, path)
	text := fmt.Sprintf("%[1]s GLOB '[-0-9]*' AND %[1]s NOT GLOB '*[^-0-9.]*' AND %[1]s NOT GLOB '?*-*' AND %[1]s <> '-' AND %[1]s NOT GLOB '-.*' AND %[1]s NOT GLOB '*.' AND %[1]s NOT GLOB '*.*.*'", v)
	return fmt.Sprintf("CASE WHEN %[1]s IN ('integer', 'real') THEN CASE WHEN abs(%[2]s) < %[4]s THEN %[2]s END WHEN %[1]s = 'text' AND %[3]s AND abs(CAST(%[2]s AS REAL)) < %[4]s THEN CAST(%[2]s AS REAL) END", t, v, text, metaAbsLimit)
}

// ordinalGroupBy appends one GROUP BY term that GORM must not quote. db.Group("1")
// would render GROUP BY "1", which SQLite reads as a string constant (one group
// for every row) and PostgreSQL rejects, so a raw column carries the text. The
// aggregated query groups the .count and BIN keys by select-list ordinal:
// PostgreSQL refuses to group by a correlated subquery it would otherwise have
// to repeat ("subquery uses ungrouped column from outer query").
func ordinalGroupBy(db *gorm.DB, term string) *gorm.DB {
	return db.Clauses(clause.GroupBy{Columns: []clause.Column{{Name: term, Raw: true}}})
}

// percentDenominator builds the total a PERCENT() or PERCENT(field) divides by:
// the number of rows (or the sum of field) across every bucket, counted before
// HAVING and LIMIT over the same FROM, JOIN, WHERE and SCOPE as the outer
// query. A fresh translateContext builds it, so the outer context's join
// bookkeeping is never touched twice, and it applies the same scope and
// visibleTable swaps itself rather than relying on the confinement callback
// (which covers only a statement's own table).
//
// The result is a *gorm.DB to be bound as a clause variable, written (?) in the
// SQL: GORM does not parenthesize a *gorm.DB variable.
func (tc *translateContext) percentDenominator(q *Query, agg AggregateFunc) (*gorm.DB, error) {
	base := tc.db.Session(&gorm.Session{NewDB: true})
	fresh := newTranslateContext(base, tc.entityType, q, tc.opts)
	db := base.Table(fresh.tableName)
	if q.Where != nil {
		var err error
		db, err = fresh.translateNode(db, q.Where)
		if err != nil {
			return nil, err
		}
	}
	if tc.opts.ScopeGroupID > 0 {
		db = applyScope(db, tc.entityType, tc.opts)
	}
	if q.GroupBy != nil {
		db, _ = fresh.groupByRelationJoins(db, joinKeys(q.GroupBy.Fields))
	}
	if agg.Field == nil {
		return db.Select("COUNT(*)"), nil
	}
	expr, _ := fresh.numericArg(agg.Field)
	return db.Select("SUM(" + expr + ")"), nil
}

// joinKeys is the GROUP BY keys that join a table: every key except BIN keys
// and <relation>.count keys, which are expressions over the entity row. The
// translator and validator route those two before any relation lookup, so
// children.count is never mistaken for a traversal through children.
func joinKeys(fields []*FieldExpr) []*FieldExpr {
	out := make([]*FieldExpr, 0, len(fields))
	for _, f := range fields {
		if f.Bin != nil || isCountPseudo(f) {
			continue
		}
		out = append(out, f)
	}
	return out
}

// numericArg returns the SQL of a numeric aggregate argument and whether it is
// an integer: a numeric column, a numeric meta key under the numeric meta rule,
// or a <relation>.count.
func (tc *translateContext) numericArg(f *FieldExpr) (string, bool) {
	name := f.Name()
	if isCountPseudo(f) {
		if expr, ok := tc.relationCountExpr(f.Parts[0].Value); ok {
			return expr, true
		}
	}
	if strings.HasPrefix(name, "meta.") {
		return tc.numericMetaExpr(metaSubpathSegments(name)), false
	}
	if fd, ok := LookupField(tc.entityType, name); ok {
		return tc.qualifiedColumn(fd.Column), true
	}
	return tc.tableName + "." + name, true
}

// numericMetaExpr is the numeric meta rule for the entity's own meta column:
// every numeric aggregate (SUM, AVG, MEDIAN, STDDEV, ...), BIN and PERCENT(field)
// read a meta key through it, so both dialects agree on which values are
// numbers. Comparisons in WHERE keep their own type-aware extraction.
func (tc *translateContext) numericMetaExpr(segments []string) string {
	if tc.isPostgres() {
		inner := pgMetaNumericExpr(tc.tableName, segments)
		return fmt.Sprintf("CASE WHEN abs(%[1]s) < %[2]s THEN %[1]s END", inner, metaAbsLimit)
	}
	return sqliteMetaNumericExpr(tc.tableName, segments)
}
