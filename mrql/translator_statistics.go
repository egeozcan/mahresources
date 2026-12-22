package mrql

import (
	"fmt"
	"math"
	"strconv"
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
// The text test spells that regex out with GLOB. It never uses a ? (a GLOB
// wildcard), because GORM would read it as a bind placeholder in a select list
// that carries bound subqueries.
//
//	only digits, '-' and '.'             NOT GLOB '*[^-0-9.]*'
//	starts with a digit or '-'           GLOB '[-0-9]*'
//	'-' only as the first character      substr(v, 2) NOT GLOB '*-*'
//	not just "-", not "-.5"              <> '-' and NOT GLOB '-.*'
//	no trailing '.', at most one '.'     NOT GLOB '*.' and NOT GLOB '*.*.*'
func sqliteMetaNumericExpr(alias string, segments []string) string {
	path := "$." + strings.Join(segments, ".")
	meta := metaColumn(alias)
	t := fmt.Sprintf("json_type(%s, '%s')", meta, path)
	v := fmt.Sprintf("json_extract(%s, '%s')", meta, path)
	text := fmt.Sprintf("%[1]s GLOB '[-0-9]*' AND %[1]s NOT GLOB '*[^-0-9.]*' AND substr(%[1]s, 2) NOT GLOB '*-*' AND %[1]s <> '-' AND %[1]s NOT GLOB '-.*' AND %[1]s NOT GLOB '*.' AND %[1]s NOT GLOB '*.*.*'", v)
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
	if err := fresh.checkKnownField(agg.Field); err != nil {
		return nil, err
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
	// aggregateSQL, percentDenominator and statKeyExpr reject unknown fields
	// before calling this (checkKnownField); never fall back to the raw name.
	return "NULL", true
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

// pgFloat8 is a PostgreSQL aggregate result as a double precision value.
func pgFloat8(expr string) string { return "CAST(" + expr + " AS double precision)" }

// maxExactBins is 2^53: a bin index at or beyond it is not exactly
// representable, so its value falls in the NULL bin on both dialects.
const maxExactBins = "9007199254740992"

// statKeyExpr returns the SQL of a GROUP BY key that is an expression over the
// entity row rather than a column or a join: BIN(field, width) and
// <relation>.count. Such keys are routed before any relation lookup, so
// children.count is never mistaken for a traversal through children.
func (tc *translateContext) statKeyExpr(f *FieldExpr) (string, bool, error) {
	if f.Bin != nil {
		if err := tc.checkKnownField(f); err != nil {
			return "", false, err
		}
		return tc.binExpr(f), true, nil
	}
	if isCountPseudo(f) {
		if expr, ok := tc.relationCountExpr(f.Parts[0].Value); ok {
			return "(" + expr + ")", true, nil
		}
	}
	return "", false, nil
}

// binExpr is the lower bound of the bin a value falls in, floor(x / w) * w.
// Bins are [lo, lo+w).
//
// There are two branches, chosen by the field's type and the width, never by
// the data. The integer branch is for integer columns and a whole width and
// yields integers. The real branch covers every meta key (its values may be
// reals even under a whole width) and every fractional width: with d the width
// literal's decimal places, S = 10^d and the whole number W = w*S, the index is
// floor(round(x*S, 6) / W) and the key is index*W/S. Scaling by S turns the
// width into an integer, and rounding the scaled value to 6 places removes the
// binary representation error that would put a value on a boundary into the
// lower bin (0.57*100 is 56.99999999999999). Bins are exact for values with at
// most d+6 decimal places. An index at or beyond 2^53 is NULL.
func (tc *translateContext) binExpr(f *FieldExpr) string {
	bin := f.Bin
	x, integral := tc.numericArg(f)
	if integral && bin.IsInt && bin.Width < 9007199254740992 {
		return tc.binIntegerExpr(x, int64(bin.Width), isCountPseudo(f))
	}
	return tc.binRealExpr(x, bin)
}

func (tc *translateContext) binIntegerExpr(x string, w int64, nonNegative bool) string {
	if tc.isPostgres() {
		return fmt.Sprintf("CAST(floor(CAST(%s AS numeric) / %d) * %d AS bigint)", x, w, w)
	}
	if nonNegative {
		return fmt.Sprintf("((%s) / %d) * %d", x, w, w)
	}
	// Integer division truncates toward zero; step down one bin for a negative
	// value that is not on a boundary.
	return fmt.Sprintf("(((%[1]s) / %[2]d) - ((%[1]s) < 0 AND (%[1]s) %% %[2]d <> 0)) * %[2]d", x, w)
}

func (tc *translateContext) binRealExpr(x string, bin *BinSpec) string {
	scale := int64(math.Pow10(bin.Decimals))
	w := int64(math.Round(bin.Width * float64(scale)))
	if tc.isPostgres() {
		return fmt.Sprintf("CASE WHEN abs(CAST(%[1]s AS numeric) * %[2]d / %[3]d) < %[4]s THEN CAST(floor(round(CAST(%[1]s AS numeric) * %[2]d, 6) / %[3]d) * %[3]d / %[2]d AS double precision) END",
			x, scale, w, maxExactBins)
	}
	q := fmt.Sprintf("round((%s) * 1.0 * %d, 6) / %d", x, scale, w)
	return fmt.Sprintf("CASE WHEN abs((%[1]s) * 1.0 * %[2]d / %[3]d) < %[4]s THEN ((CAST(%[5]s AS INTEGER) - ((%[5]s) < CAST(%[5]s AS INTEGER))) * %[3]d * 1.0 / %[2]d) END",
		x, scale, w, maxExactBins, q)
}

// aggregateSQL renders one aggregate: its SQL, the bind variables the SQL's ?
// placeholders take (a PERCENT denominator or a COUNT_IF id subquery, bound as
// *gorm.DB values), and its output key. Every new aggregate is a double
// precision value on PostgreSQL; COUNT forms and SUM over integers stay
// integers.
func (tc *translateContext) aggregateSQL(q *Query, agg AggregateFunc) (string, []any, string, error) {
	alias := AggregateAlias(agg)
	if agg.Field != nil {
		if len(agg.Field.Parts) >= 2 && agg.Field.Parts[0].Value != "meta" && !isCountPseudo(agg.Field) {
			return "", nil, "", &TranslateError{
				Message: fmt.Sprintf("%s over %s is not supported; aggregates take a field of the entity, a meta key or a <relation>.count", agg.Name, agg.Field.Name()),
				Pos:     agg.Field.Pos(),
			}
		}
	}
	if agg.Field != nil {
		if err := tc.checkKnownField(agg.Field); err != nil {
			return "", nil, "", err
		}
	}
	pg := tc.isPostgres()

	switch agg.Name {
	case "COUNT":
		switch {
		case agg.Field == nil:
			return "COUNT(*)", nil, alias, nil
		case agg.Distinct:
			return tc.countDistinctSQL(agg.Field), nil, alias, nil
		default:
			return tc.countFieldSQL(agg.Field), nil, alias, nil
		}

	case "SUM", "AVG", "MIN", "MAX":
		name := agg.Field.Name()
		isMeta := strings.HasPrefix(name, "meta.")
		var col string
		switch {
		case isCountPseudo(agg.Field):
			col, _ = tc.numericArg(agg.Field)
		case isMeta && (agg.Name == "SUM" || agg.Name == "AVG"):
			col = tc.numericMetaExpr(metaSubpathSegments(name))
		default:
			col = tc.resolveAggregateColumn(name, false)
		}
		expr := fmt.Sprintf("%s(%s)", agg.Name, col)
		if pg {
			switch {
			case agg.Name == "AVG":
				expr = pgFloat8(expr)
			case agg.Name == "SUM" && isMeta:
				expr = pgFloat8(expr)
			case agg.Name == "SUM":
				// numeric SUM of integers would reach the client as a float64.
				expr = "CAST(" + expr + " AS bigint)"
			}
		}
		return expr, nil, alias, nil

	case "MEDIAN":
		x, _ := tc.numericArg(agg.Field)
		return tc.percentileSQL(x, "50"), nil, alias, nil

	case "PERCENTILE":
		x, _ := tc.numericArg(agg.Field)
		return tc.percentileSQL(x, strconv.FormatFloat(agg.Percentile.Value, 'f', -1, 64)), nil, alias, nil

	case "IQR":
		x, _ := tc.numericArg(agg.Field)
		upper, lower := tc.percentileSQL(x, "75"), tc.percentileSQL(x, "25")
		if pg {
			return pgFloat8("(" + upper + " - " + lower + ")"), nil, alias, nil
		}
		return "(" + upper + " - " + lower + ")", nil, alias, nil

	case "STDDEV", "STDDEV_POP", "VARIANCE", "VARIANCE_POP":
		x, _ := tc.numericArg(agg.Field)
		return tc.spreadSQL(agg.Name, x), nil, alias, nil

	case "PERCENT":
		den, err := tc.percentDenominator(q, agg)
		if err != nil {
			return "", nil, "", err
		}
		part := "COUNT(*)"
		if agg.Field != nil {
			x, _ := tc.numericArg(agg.Field)
			part = "SUM(" + x + ")"
		}
		return pgFloat8(part) + " * 100 / NULLIF((?), 0)", []any{den}, alias, nil

	case "COUNT_IF", "PERCENT_IF":
		test, bound, err := tc.conditionTest(agg)
		if err != nil {
			return "", nil, "", err
		}
		matched := "COUNT(CASE WHEN " + test + " THEN 1 END)"
		if agg.Name == "COUNT_IF" {
			return matched, []any{bound}, alias, nil
		}
		return pgFloat8(matched) + " * 100 / NULLIF(COUNT(*), 0)", []any{bound}, alias, nil
	}
	return "", nil, "", &TranslateError{Message: fmt.Sprintf("unsupported aggregate %s", agg.Name), Pos: agg.Token.Pos}
}

// percentileSQL is the linear-interpolation percentile of x (p in 0..100) over
// the non-NULL values: PostgreSQL's percentile_cont, and the sqlitestats
// aggregator on SQLite. percentile_cont accepts only double precision, so the
// ordering input is cast (meta expressions are numeric).
func (tc *translateContext) percentileSQL(x, p string) string {
	if tc.isPostgres() {
		return fmt.Sprintf("percentile_cont(CAST(%s AS double precision) / 100) WITHIN GROUP (ORDER BY CAST(%s AS double precision))", p, x)
	}
	return fmt.Sprintf("mrql_percentile(%s, %s)", x, p)
}

// spreadSQL is the sample or population standard deviation or variance of x.
// PostgreSQL computes over numeric and a result beyond double range is NULL
// rather than an error, as the sqlitestats aggregators return it.
func (tc *translateContext) spreadSQL(name, x string) string {
	if !tc.isPostgres() {
		return map[string]string{
			"STDDEV": "mrql_stddev_samp", "STDDEV_POP": "mrql_stddev_pop",
			"VARIANCE": "mrql_var_samp", "VARIANCE_POP": "mrql_var_pop",
		}[name] + "(" + x + ")"
	}
	fn := map[string]string{
		"STDDEV": "stddev_samp", "STDDEV_POP": "stddev_pop",
		"VARIANCE": "var_samp", "VARIANCE_POP": "var_pop",
	}[name]
	r := fmt.Sprintf("%s(CAST(%s AS numeric))", fn, x)
	return fmt.Sprintf("CASE WHEN abs(%[1]s) < 1.7e308 THEN CAST(%[1]s AS double precision) END", r)
}

// countFieldSQL is COUNT(field): rows whose value is not NULL. For a meta key
// the key must be present and not JSON null (json_type and jsonb_typeof are SQL
// NULL for a missing key, which leaves the CASE without a match).
func (tc *translateContext) countFieldSQL(f *FieldExpr) string {
	name := f.Name()
	switch {
	case isCountPseudo(f):
		x, _ := tc.numericArg(f)
		return "COUNT(" + x + ")"
	case strings.HasPrefix(name, "meta."):
		segments := metaSubpathSegments(name)
		if tc.isPostgres() {
			return fmt.Sprintf("COUNT(CASE WHEN jsonb_typeof((%s)::jsonb) <> 'null' THEN 1 END)", pgJsonPath(tc.tableName, segments))
		}
		return fmt.Sprintf("COUNT(CASE WHEN json_type(%s.meta, '%s') NOT IN ('null') THEN 1 END)", tc.tableName, sqliteMetaPath(segments))
	}
	if tc.isSharedField(name) {
		return "COUNT(" + tc.sharedCountOperand() + ")"
	}
	return "COUNT(" + tc.resolveAggregateColumn(name, false) + ")"
}

// sharedCountOperand is the COUNT argument for the note-only `shared` field:
// 1 for a shared note and NULL for an unshared one, so COUNT(shared) counts
// shared notes exactly as COUNT(share_token) did, without reading the token.
// Counting the 1/0 presence value itself would count every note.
func (tc *translateContext) sharedCountOperand() string {
	return "CASE WHEN " + tc.shareTokenPresence(true) + " THEN 1 END"
}

func sqliteMetaPath(segments []string) string { return "$." + strings.Join(segments, ".") }

// countDistinctSQL is COUNT(DISTINCT field). A meta key's values are compared
// natively per JSON type and the per-type counts added, so numbers compare as
// doubles on both dialects (1, 1.0, 1e3 and 1000 collapse), the string "1" and
// the number 1 stay distinct, and JSON null, objects and arrays are not counted.
// The number operand has the numeric meta rule's magnitude guard.
func (tc *translateContext) countDistinctSQL(f *FieldExpr) string {
	name := f.Name()
	if tc.isSharedField(name) {
		// Presence only: 1 when any note in the group is shared, else 0.
		return "COUNT(DISTINCT " + tc.sharedCountOperand() + ")"
	}
	if !strings.HasPrefix(name, "meta.") {
		return "COUNT(DISTINCT " + tc.resolveAggregateColumn(name, false) + ")"
	}
	segments := metaSubpathSegments(name)
	if tc.isPostgres() {
		j := "(" + pgJsonPath(tc.tableName, segments) + ")::jsonb"
		text := pgJsonTextPath(tc.tableName, segments)
		number := fmt.Sprintf("CASE WHEN jsonb_typeof(%[1]s) = 'number' THEN CASE WHEN abs((%[1]s)::text::numeric) < %[2]s THEN (%[1]s)::text::float8 END END", j, metaAbsLimit)
		str := fmt.Sprintf("CASE WHEN jsonb_typeof(%s) = 'string' THEN %s END", j, text)
		boolean := fmt.Sprintf("CASE WHEN jsonb_typeof(%s) = 'boolean' THEN %s END", j, text)
		return fmt.Sprintf("(COUNT(DISTINCT %s) + COUNT(DISTINCT %s) + COUNT(DISTINCT %s))", number, str, boolean)
	}
	path := sqliteMetaPath(segments)
	t := fmt.Sprintf("json_type(%s.meta, '%s')", tc.tableName, path)
	v := fmt.Sprintf("json_extract(%s.meta, '%s')", tc.tableName, path)
	number := fmt.Sprintf("CASE WHEN %[1]s IN ('integer', 'real') AND abs(%[2]s) < %[3]s THEN CAST(%[2]s AS REAL) END", t, v, metaAbsLimit)
	str := fmt.Sprintf("CASE WHEN %s = 'text' THEN %s END", t, v)
	boolean := fmt.Sprintf("CASE WHEN %[1]s IN ('true', 'false') THEN %[1]s END", t)
	return fmt.Sprintf("(COUNT(DISTINCT %s) + COUNT(DISTINCT %s) + COUNT(DISTINCT %s))", number, str, boolean)
}

// conditionTest is the test COUNT_IF / PERCENT_IF makes on each row, with one
// placeholder for bound: whether the row is in the id subquery. PostgreSQL
// tests the condition on the row itself. It would read an id list too long for
// a hash table in work_mem again for every row, and most rows can meet a
// condition. A text search stays a subquery: only an index makes it fast.
func (tc *translateContext) conditionTest(agg AggregateFunc) (test string, bound any, err error) {
	text := false
	walkGeneratedNode(agg.Condition, func(n Node) {
		if _, ok := n.(*TextSearchExpr); ok {
			text = true
		}
	})
	if !tc.isPostgres() || text {
		ids, err := tc.conditionIDs(agg)
		return tc.tableName + ".id IN (?)", ids, err
	}
	fresh := tc.conditionContext(agg)
	db, err := fresh.translateNode(fresh.db, agg.Condition)
	if err != nil {
		return "", nil, err
	}
	match, ok := whereOf(db)
	if !ok {
		return "", nil, &TranslateError{Message: "cannot translate the condition of " + agg.Name, Pos: agg.Token.Pos}
	}
	return "(?)", match, nil
}

// conditionContext is the context a condition of COUNT_IF / PERCENT_IF is
// translated in, a fresh one exactly like that of a WHERE clause.
func (tc *translateContext) conditionContext(agg AggregateFunc) *translateContext {
	base := tc.db.Session(&gorm.Session{NewDB: true})
	fresh := newTranslateContext(base, tc.entityType, &Query{Where: agg.Condition, EntityType: tc.entityType}, tc.opts)
	fresh.inAggregate = true
	return fresh
}

// conditionIDs builds the id subquery of COUNT_IF / PERCENT_IF:
// SELECT <table>.id FROM <table> WHERE <condition>, translated by a fresh
// context exactly like a WHERE clause. Scope comes from the confinement
// callback on the subquery's own table and visibleTable for anything it joins,
// the same way the PERCENT denominator gets it.
func (tc *translateContext) conditionIDs(agg AggregateFunc) (*gorm.DB, error) {
	fresh := tc.conditionContext(agg)
	db := fresh.db.Table(fresh.tableName).Select(fresh.tableName + ".id")
	db, err := fresh.translateNode(db, agg.Condition)
	if err != nil {
		return nil, err
	}
	// The outer query already confines which rows are counted; the subquery
	// carries the same confinement so no id outside it is ever produced, the
	// way the PERCENT denominator does.
	if tc.opts.ScopeGroupID > 0 {
		db = applyScope(db, tc.entityType, tc.opts)
	}
	return db, nil
}

// isCountPseudo reports whether f is spelled <relation>.count (meta.count is a
// meta key, not a pseudo-field).
func isCountPseudo(f *FieldExpr) bool {
	return len(f.Parts) == 2 && f.Parts[1].Value == "count" && f.Parts[0].Value != "meta"
}
