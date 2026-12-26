package mrql

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"mahresources/fts"

	"gorm.io/gorm"
)

// TranslateError is returned when the translator encounters an unrecoverable issue.
type TranslateError struct {
	Message string
	Pos     int
}

func (e *TranslateError) Error() string {
	return fmt.Sprintf("translate error at position %d: %s", e.Pos, e.Message)
}

// TranslateOptions provides configurable options for query translation.
type TranslateOptions struct {
	ScopeGroupID uint // resolved scope group ID; 0 = no scope

	// ResolveSubtree, when set, returns the IDs of the groups in the subtrees of
	// some roots (roots included) so a scope filter can name them inline
	// beside the recursive CTE, whose row count the planner cannot see. The
	// CTE still decides membership. ok=false adds no list (an error, or a
	// subtree too large to inline). The translator never runs a query itself,
	// so the executor supplies this; EXPLAIN-only callers may leave it nil.
	ResolveSubtree SubtreeResolver

	// FindIDs, when set, reads the rows that a condition names before the
	// query runs, so the query can name their IDs. The planner knows how many
	// rows carry an ID, but guesses for a subquery and for the start of a
	// word, and a wrong guess makes it walk a whole table in sort order.
	// Without it, or when it declines, the condition stays in the query.
	FindIDs IDFinder

	// ResolveScopeCondition returns the groups a scope condition in the filter
	// names. Without it such a condition is an error, so a caller that forgets
	// it cannot run the query with the condition left out.
	ResolveScopeCondition ScopeConditionResolver

	// VisibleRootID is the root of the subtree a confined principal may see;
	// 0 means the caller is not confined. ScopeGroupID limits the rows a
	// query returns; this limits every row the query reaches through a join
	// or a subquery (a parent, an owner, a related group, note or resource, a
	// similarity target), so a row outside the subtree behaves as if it did
	// not exist and its name, Meta or presence cannot be read or tested.
	VisibleRootID uint

	// SimilarityThreshold is the max effective perceptual distance
	// (COALESCE(p_distance, hamming_distance)) for SIMILAR TO predicates
	// without an explicit WITHIN. Callers fill it from the runtime
	// hash_similarity_threshold setting; nil falls back to 10, mirroring
	// application_context.similarityThresholds().
	SimilarityThreshold *int
	// AHashThreshold is the secondary aHash distance filter for SIMILAR TO,
	// from the runtime hash_ahash_threshold setting. 0 disables it (the
	// runtime setting's own convention). Legacy pairs with NULL a_distance
	// always pass.
	AHashThreshold uint64

	// FTSAvailable is the application context's authoritative FTS capability.
	// Nil preserves standalone translator behavior by probing the schema once per
	// translation; non-nil avoids catalog I/O on every MRQL request.
	FTSAvailable *bool

	// ReadyMetadataIndexes contains only declarations whose complete physical
	// index set has been verified by the caller. Nil keeps the ordinary numeric
	// expression, avoiding index-specific predicate overhead before indexes exist.
	ReadyMetadataIndexes []MetadataIndex

	// Now is the clock that relative dates and date functions read. The zero
	// value reads it once, when the translation starts, so the two ends of a
	// range and a COUNT_IF condition agree. Its location is the server's zone.
	Now time.Time
}

// defaultSimilarityThreshold mirrors similarityThresholds()'s fallback in
// application_context when no runtime settings are wired.
const defaultSimilarityThreshold = 10

// MaxSimilarityDistance is the largest WITHIN value SIMILAR TO accepts.
// Similarity pairs are only stored up to hash_worker.MaxStoredPDistance, so a
// larger radius would silently under-match. An equality test in
// application_context keeps the two constants in sync (mrql must not import
// hash_worker).
const MaxSimilarityDistance = 11

// Translate converts a validated MRQL Query AST into a GORM DB query.
// The entity type must be determinable (either set on the Query or extractable
// from a `type = "..."` comparison in the WHERE clause).
func Translate(q *Query, db *gorm.DB) (*gorm.DB, error) {
	return TranslateWithOptions(q, db, TranslateOptions{})
}

// ApplyFilterWithOptions applies only q's validated WHERE expression to an
// existing query. It preserves the caller's table/model, joins, ordering,
// pagination, and authorization scopes. ParseFilter callers use this to compose
// list filters directly instead of materializing a self-IN subquery.
func ApplyFilterWithOptions(q *Query, db *gorm.DB, opts TranslateOptions) (*gorm.DB, error) {
	entityType := q.EntityType
	if entityType == EntityUnspecified {
		entityType = ExtractEntityType(q)
	}
	if entityType == EntityUnspecified {
		return nil, &TranslateError{Message: "entity type is required for filter translation", Pos: 0}
	}
	if q.Where == nil {
		return db, nil
	}
	tc := newTranslateContext(db, entityType, q, opts)
	return tc.translateNode(db, q.Where)
}

// TranslateWithOptions is like Translate but accepts configuration options.
func TranslateWithOptions(q *Query, db *gorm.DB, opts TranslateOptions) (*gorm.DB, error) {
	// Resolve entity type
	entityType := q.EntityType
	if entityType == EntityUnspecified {
		entityType = ExtractEntityType(q)
	}
	if entityType == EntityUnspecified {
		return nil, &TranslateError{
			Message: "entity type is required: use type = \"resource|note|group\" in the query or set Query.EntityType",
			Pos:     0,
		}
	}

	// Build the translator context
	tc := newTranslateContext(db, entityType, q, opts)

	// Start with the correct table
	result := tc.db.Table(tc.tableName)

	// Translate WHERE clause
	if q.Where != nil {
		var err error
		result, err = tc.translateNode(result, q.Where)
		if err != nil {
			return nil, err
		}
	}

	// Apply scope filter: the recursive CTE, plus the resolved subtree inline
	if opts.ScopeGroupID > 0 {
		result = applyScope(result, entityType, opts)
	}

	// Translate ORDER BY clauses
	for _, ob := range q.OrderBy {
		if ob.Random {
			result = result.Order("RANDOM()")
			continue
		}
		col, err := tc.resolveOrderByColumn(ob.Field)
		if err != nil {
			return nil, err
		}
		if col == "" {
			// Rank key with an empty/dropped FTS term degrades to no ordering,
			// mirroring how the TEXT predicate itself drops.
			continue
		}
		direction := "ASC"
		if !ob.Ascending {
			direction = "DESC"
		}
		result = result.Order(col + " " + direction)
	}

	// Apply LIMIT
	if q.Limit >= 0 {
		result = result.Limit(q.Limit)
	}

	// Apply OFFSET
	if q.Offset >= 0 {
		result = result.Offset(q.Offset)
	}

	// PostgreSQL otherwise carries the entire entity (including metadata and
	// descriptions) through the random sort. Pick a bounded set of IDs first,
	// then fetch just those entities in the same statement and snapshot. Keep
	// the original random key so the join cannot change the requested order.
	// Mixed ordering and unbounded queries retain the ordinary translation.
	if tc.isPostgres() && q.Limit >= 0 && len(q.OrderBy) == 1 && q.OrderBy[0].Random {
		picked := result.Select(tc.tableName + ".id AS picked_id, RANDOM() AS random_key")
		result = tc.db.Session(&gorm.Session{NewDB: true}).
			Table(tc.tableName).
			Select(tc.tableName+".*").
			Joins("JOIN (?) AS mrql_random_sample ON mrql_random_sample.picked_id = "+tc.tableName+".id", picked).
			Order("mrql_random_sample.random_key")
	}

	return result, nil
}

// translateContext holds shared state during AST translation.
type translateContext struct {
	// likeMemo holds the escaped LIKE pattern for each distinct operand, so a
	// parameter used in many comparisons is escaped once.
	likeMemo   map[string]string
	lowerMemo  map[string]string
	db         *gorm.DB
	entityType EntityType
	tableName  string
	// visibleRoot is TranslateOptions.VisibleRootID.
	visibleRoot uint
	// opts are the options the context was built with. A PERCENT denominator
	// or a COUNT_IF subquery builds a fresh context and applies the same scope
	// with them.
	opts TranslateOptions
	// inAggregate is set while translating a COUNT_IF / PERCENT_IF condition.
	inAggregate bool
	// textJoins are the joins the aggregates need. A condition's context shares
	// those of the query it belongs to.
	textJoins *[]textJoin
	// hintedScopeGroups counts the group IDs scopeConditionGroups has listed.
	hintedScopeGroups int
	// query is the query being translated. A PERCENT denominator rebuilds its
	// FROM, WHERE and joins from it.
	query *Query

	// SIMILAR TO state (package 3). similarTarget is the single SimilarToExpr
	// in the WHERE clause when exactly one exists — the validator guarantees
	// this before ORDER BY distance is accepted.
	similarityThreshold int
	aHashThreshold      uint64
	similarTarget       *SimilarToExpr

	// textSearchTarget is the single TEXT ~ predicate in the WHERE clause when
	// exactly one exists — the validator guarantees this before ORDER BY RANK is
	// accepted. It defines the relevance the rank key orders by.
	textSearchTarget *TextSearchExpr

	ftsKnown            bool
	ftsAvailable        bool
	readyNumericIndexes map[MetadataIndex]bool
}

// newTranslateContext builds a translateContext for a resolved entity type,
// carrying the option-derived SIMILAR TO state. Shared by the flat and
// GROUP BY translation entry points.
func newTranslateContext(db *gorm.DB, entityType EntityType, q *Query, opts TranslateOptions) *translateContext {
	if opts.Now.IsZero() {
		opts.Now = time.Now()
	}
	tc := &translateContext{
		db:                  db,
		entityType:          entityType,
		tableName:           entityTableName(entityType),
		visibleRoot:         opts.VisibleRootID,
		textJoins:           new([]textJoin),
		opts:                opts,
		query:               q,
		similarityThreshold: resolveSimilarityThreshold(opts),
		aHashThreshold:      opts.AHashThreshold,
		similarTarget:       findSimilarTarget(q.Where),
		textSearchTarget:    findTextSearchTarget(q.Where),
	}
	if opts.FTSAvailable != nil {
		tc.ftsKnown, tc.ftsAvailable = true, *opts.FTSAvailable
	}
	if tc.isPostgres() && len(opts.ReadyMetadataIndexes) != 0 {
		tc.readyNumericIndexes = make(map[MetadataIndex]bool, len(opts.ReadyMetadataIndexes))
		for _, index := range opts.ReadyMetadataIndexes {
			if index.Kind == "numeric" && index.Validate() == nil {
				tc.readyNumericIndexes[index] = true
			}
		}
	}
	return tc
}

func (tc *translateContext) hasReadyNumericIndex(entity EntityType, segments []string) bool {
	if len(tc.readyNumericIndexes) == 0 {
		return false
	}
	return tc.readyNumericIndexes[MetadataIndex{Entity: entity.String(), Key: strings.Join(segments, "."), Kind: "numeric"}]
}

func (tc *translateContext) hasFTS() bool {
	if tc.ftsKnown {
		return tc.ftsAvailable
	}
	tc.ftsKnown = true
	if tc.isPostgres() {
		var count int
		err := tc.db.Raw("SELECT COUNT(*) FROM information_schema.columns WHERE table_name = ? AND column_name = 'search_vector'", tc.tableName).Scan(&count).Error
		tc.ftsAvailable = err == nil && count > 0
		return tc.ftsAvailable
	}
	var count int
	ftsTable := tc.tableName + "_fts"
	err := tc.db.Raw("SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?", ftsTable).Scan(&count).Error
	tc.ftsAvailable = err == nil && count > 0
	return tc.ftsAvailable
}

// findTextSearchTarget returns the single TextSearchExpr in a WHERE tree when
// exactly one exists, else nil. Used to resolve ORDER BY RANK.
func findTextSearchTarget(node Node) *TextSearchExpr {
	targets := collectTextSearchExprs(node)
	if len(targets) == 1 {
		return targets[0]
	}
	return nil
}

// ContainsRegexOperator reports whether the query's WHERE tree contains a regex
// match operator (~* / !~*). application_context uses this to reject regex on
// SQLite up front — before execution and regardless of entity-type resolution —
// so cross-entity queries (which swallow per-entity TranslateErrors) don't turn a
// SQLite regex into silent empty results.
func ContainsRegexOperator(q *Query) bool {
	if q == nil {
		return false
	}
	return nodeContainsRegex(q.Where)
}

func nodeContainsRegex(node Node) bool {
	switch n := node.(type) {
	case *BinaryExpr:
		return nodeContainsRegex(n.Left) || nodeContainsRegex(n.Right)
	case *NotExpr:
		return nodeContainsRegex(n.Expr)
	case *ComparisonExpr:
		return isRegexOperator(n.Operator)
	}
	return false
}

// requiresTextMatch reports whether every row the expression selects matches its
// one TEXT ~ predicate: the predicate is joined to the rest only by AND.
func requiresTextMatch(node Node) bool {
	switch n := node.(type) {
	case *BinaryExpr:
		return n.Operator.Type == TokenAnd && (requiresTextMatch(n.Left) || requiresTextMatch(n.Right))
	case *TextSearchExpr:
		return true
	}
	return false
}

// collectTextSearchExprs returns all TextSearchExpr nodes in an expression tree.
func collectTextSearchExprs(node Node) []*TextSearchExpr {
	switch n := node.(type) {
	case *BinaryExpr:
		return append(collectTextSearchExprs(n.Left), collectTextSearchExprs(n.Right)...)
	case *NotExpr:
		return collectTextSearchExprs(n.Expr)
	case *TextSearchExpr:
		return []*TextSearchExpr{n}
	}
	return nil
}

// resolveSimilarityThreshold applies the nil fallback for the SIMILAR TO
// default distance.
func resolveSimilarityThreshold(opts TranslateOptions) int {
	if opts.SimilarityThreshold != nil {
		return *opts.SimilarityThreshold
	}
	return defaultSimilarityThreshold
}

// findSimilarTarget scans a WHERE tree and returns the SimilarToExpr when the
// tree contains exactly one, else nil. Used to resolve ORDER BY distance.
func findSimilarTarget(node Node) *SimilarToExpr {
	targets := collectSimilarToExprs(node)
	if len(targets) == 1 {
		return targets[0]
	}
	return nil
}

// SimilarToTarget returns the target resource ID of a query whose WHERE holds
// exactly one SIMILAR TO predicate. ok is false for none or more than one (an
// OR of two targets has no single distance to report). Callers that enrich
// results with the pair distance take the target from here, from the parsed
// query, never from their own input.
func SimilarToTarget(q *Query) (int64, bool) {
	if q == nil {
		return 0, false
	}
	target := findSimilarTarget(q.Where)
	if target == nil {
		return 0, false
	}
	return target.TargetID, true
}

// collectSimilarToExprs returns all SimilarToExpr nodes in an expression tree.
func collectSimilarToExprs(node Node) []*SimilarToExpr {
	switch n := node.(type) {
	case *BinaryExpr:
		return append(collectSimilarToExprs(n.Left), collectSimilarToExprs(n.Right)...)
	case *NotExpr:
		return collectSimilarToExprs(n.Expr)
	case *SimilarToExpr:
		return []*SimilarToExpr{n}
	}
	return nil
}

// fkStep describes one level of a foreign-key traversal (owner, parent, or children).
type fkStep struct {
	fkExpr    string // source FK expression, e.g. "resources.owner_id" or "_t0.id"
	selectCol string // what to SELECT: "_t0.id" (forward) or "_t0.owner_id" (reverse)
	alias     string // subquery table alias
}

// traversalFieldNames are fields that can start or continue an FK traversal chain.
var traversalFieldNames = map[string]bool{
	"owner": true, "parent": true, "children": true,
}

// isPostgres returns true if the underlying database is PostgreSQL.
func (tc *translateContext) isPostgres() bool {
	return tc.db.Config.Dialector.Name() == "postgres"
}

// buildFKStep creates a single traversal step for the given field name.
// For "children" (reverse FK), the SELECT column is the child's owner_id so the
// outer query matches on the parent's id. For "owner" and "parent" (forward FK),
// the SELECT column is the group's id so the outer query matches on the FK column.
func buildFKStep(fieldName string, outerRef string, idx int) fkStep {
	alias := fmt.Sprintf("_t%d", idx)
	if fieldName == "children" {
		return fkStep{fkExpr: outerRef, selectCol: alias + ".owner_id", alias: alias}
	}
	// owner and parent: forward FK lookup — SELECT id
	return fkStep{fkExpr: outerRef, selectCol: alias + ".id", alias: alias}
}

// buildTraversalChain converts the traversal portion of a FieldExpr (all parts
// except the leaf) into a slice of fkStep values describing nested subqueries.
func (tc *translateContext) buildTraversalChain(parts []Token) []fkStep {
	var steps []fkStep
	for i := 0; i < len(parts)-1; i++ {
		fieldName := parts[i].Value
		var outerRef string
		if i == 0 {
			// First step: reference from the entity table
			if fieldName == "children" {
				outerRef = tc.tableName + ".id"
			} else {
				outerRef = tc.groupFK(tc.tableName + ".owner_id")
			}
		} else {
			// Subsequent steps: reference from the previous subquery alias
			prevAlias := steps[i-1].alias
			if fieldName == "children" {
				outerRef = prevAlias + ".id"
			} else {
				outerRef = tc.groupFK(prevAlias + ".owner_id")
			}
		}
		steps = append(steps, buildFKStep(fieldName, outerRef, i))
	}
	return steps
}

// wrapChainSubqueries wraps the innermost WHERE clause in nested IN subqueries,
// building from the inside out. Each step becomes:
//
//	fkExpr IN (SELECT selectCol FROM groups alias WHERE ...)
func (tc *translateContext) wrapChainSubqueries(steps []fkStep, innerWhere string, innerVals []interface{}) (string, []interface{}) {
	currentWhere := innerWhere
	currentVals := innerVals
	for i := len(steps) - 1; i >= 0; i-- {
		step := steps[i]
		childFilter := ""
		// For reverse (children) traversal, the SELECT is owner_id which can be NULL.
		// Filter out NULLs to prevent NOT IN from returning empty sets.
		if strings.HasSuffix(step.selectCol, ".owner_id") {
			childFilter = step.alias + ".owner_id IS NOT NULL AND "
		}
		currentWhere = fmt.Sprintf("%s IN (SELECT %s FROM %s %s WHERE %s%s)",
			step.fkExpr, step.selectCol, tc.visibleTable("groups"), step.alias, childFilter, currentWhere)
	}
	return currentWhere, currentVals
}

// buildScalarClause builds a single-column comparison clause with appropriate
// case-insensitivity and LIKE handling.
func (tc *translateContext) buildScalarClause(qualifiedCol string, op Token, val interface{}, fd FieldDef) (string, []interface{}) {
	if isDateOperand(val) {
		return tc.dateClause(qualifiedCol, op, val)
	}
	if op.Type == TokenLike || op.Type == TokenNotLike {
		likePattern := tc.likePattern(val)
		likeOp := tc.likeOperator()
		if op.Type == TokenNotLike {
			likeOp = "NOT " + likeOp
		}
		return tc.likeOperand(qualifiedCol, fd) + " " + likeOp + " ? ESCAPE '\\'", []interface{}{likePattern}
	}
	if fd.Type == FieldNumber {
		return tc.integerClause(qualifiedCol, op, val)
	}
	sqlOp := tc.sqlOperator(op)
	// Case-insensitive equality for string and non-numeric meta fields
	if (fd.Type == FieldString || fd.Type == FieldMeta) && (op.Type == TokenEq || op.Type == TokenNeq) {
		if fd.Type == FieldMeta && isNumericValue(val) {
			return qualifiedCol + " " + sqlOp + " ?", []interface{}{val}
		}
		return "LOWER(" + qualifiedCol + ") " + sqlOp + " LOWER(?)", []interface{}{val}
	}
	return qualifiedCol + " " + sqlOp + " ?", []interface{}{val}
}

// translateFKChainScalar translates a chained traversal ending in a scalar field
// comparison. Example: owner.parent.name = "Vacation" → nested IN subqueries.
func (tc *translateContext) translateFKChainScalar(db *gorm.DB, steps []fkStep, leafCol string, op Token, val interface{}, leafFd FieldDef) (*gorm.DB, error) {
	isNegated := op.Type == TokenNeq || op.Type == TokenNotLike || op.Type == TokenNotRegex
	isChildrenRoot := tc.isChildrenStep(steps[0])

	if isNegated && isChildrenRoot {
		// Children negation uses NOT EXISTS semantics: flip to positive match with NOT IN wrapper.
		positiveOp := tc.flipOperator(op)
		innerAlias := steps[len(steps)-1].alias
		innerWhere, innerVals := tc.scalarLeafClause(innerAlias+"."+leafCol, positiveOp, val, leafFd)
		sql, vals := tc.wrapChainSubqueries(steps, innerWhere, innerVals)
		// Replace the outermost IN with NOT IN
		sql = strings.Replace(sql, steps[0].fkExpr+" IN ", steps[0].fkExpr+" NOT IN ", 1)
		sql = "(" + sql + " OR " + tc.negatedNullClause(steps[0]) + ")"
		db = db.Where(sql, vals...)
		return db, nil
	}

	innerAlias := steps[len(steps)-1].alias
	innerWhere, innerVals := tc.scalarLeafClause(innerAlias+"."+leafCol, op, val, leafFd)
	sql, vals := tc.wrapChainSubqueries(steps, innerWhere, innerVals)
	if isNegated {
		sql = "(" + sql + " OR " + tc.negatedNullClause(steps[0]) + ")"
	}
	db = db.Where(sql, vals...)
	return db, nil
}

// translateFKChainTag translates a chained traversal ending in a tags comparison.
// Example: owner.tags = "photo" → nested IN with group_tags join.
func (tc *translateContext) translateFKChainTag(db *gorm.DB, steps []fkStep, op Token, val interface{}) (*gorm.DB, error) {
	isNegated := op.Type == TokenNeq || op.Type == TokenNotLike
	isLike := op.Type == TokenLike || op.Type == TokenNotLike
	isChildrenRoot := tc.isChildrenStep(steps[0])

	var tagMatchClause string
	var tagMatchVal interface{}

	if isLike {
		likePattern := tc.likePattern(val)
		likeOp := tc.likeOperator()
		tagMatchClause = "LOWER(t.name) " + likeOp + " LOWER(?) ESCAPE '\\'"
		tagMatchVal = likePattern
	} else {
		tagMatchClause = "LOWER(t.name) = LOWER(?)"
		tagMatchVal = val
	}

	if isNegated && isChildrenRoot {
		// Children negation uses NOT EXISTS semantics: use a positive tag match
		// and flip the outermost IN to NOT IN.
		innerAlias := steps[len(steps)-1].alias
		innerWhere := fmt.Sprintf("%s.id IN (SELECT gt.group_id FROM group_tags gt JOIN tags t ON t.id = gt.tag_id WHERE %s)",
			innerAlias, tagMatchClause)
		sql, vals := tc.wrapChainSubqueries(steps, innerWhere, []interface{}{tagMatchVal})
		// Replace the outermost IN with NOT IN
		sql = strings.Replace(sql, steps[0].fkExpr+" IN ", steps[0].fkExpr+" NOT IN ", 1)
		sql = "(" + sql + " OR " + tc.negatedNullClause(steps[0]) + ")"
		db = db.Where(sql, vals...)
		return db, nil
	}

	inOrNotIn := "IN"
	if isNegated {
		inOrNotIn = "NOT IN"
	}

	innerAlias := steps[len(steps)-1].alias
	innerWhere := fmt.Sprintf("%s.id %s (SELECT gt.group_id FROM group_tags gt JOIN tags t ON t.id = gt.tag_id WHERE %s)",
		innerAlias, inOrNotIn, tagMatchClause)
	sql, vals := tc.wrapChainSubqueries(steps, innerWhere, []interface{}{tagMatchVal})
	if isNegated {
		sql = "(" + sql + " OR " + tc.negatedNullClause(steps[0]) + ")"
	}
	db = db.Where(sql, vals...)
	return db, nil
}

// negatedNullClause returns the SQL clause to include entities that have no related
// record for the given FK step. For forward FKs (owner/parent), this is
// "table.owner_id IS NULL". For reverse FKs (children), this is "table.id NOT IN
// (SELECT owner_id FROM groups WHERE owner_id IS NOT NULL)" — i.e., leaf groups.
func (tc *translateContext) negatedNullClause(step fkStep) string {
	if tc.isChildrenStep(step) {
		return step.fkExpr + " NOT IN (SELECT owner_id FROM groups WHERE owner_id IS NOT NULL)"
	}
	// For forward FK (owner/parent): the fkExpr is the groupFK of, for
	// example, "resources.owner_id", already NULL for an invisible group.
	return step.fkExpr + " IS NULL"
}

// isChildrenStep returns true if the step represents a reverse FK (children) traversal.
func (tc *translateContext) isChildrenStep(step fkStep) bool {
	return strings.HasSuffix(step.selectCol, ".owner_id")
}

// flipOperator converts a negated operator to its positive counterpart for
// children NOT EXISTS semantics.
func (tc *translateContext) flipOperator(op Token) Token {
	flipped := op
	switch op.Type {
	case TokenNeq:
		flipped.Type = TokenEq
	case TokenNotLike:
		flipped.Type = TokenLike
	case TokenNotRegex:
		flipped.Type = TokenRegex
	}
	return flipped
}

// translateChainedComparison is the main router for multi-part traversal
// comparisons (owner.X, parent.X, children.X, owner.parent.X, etc.).
func (tc *translateContext) translateChainedComparison(db *gorm.DB, expr *ComparisonExpr) (*gorm.DB, error) {
	parts := expr.Field.Parts

	// Handle meta subpath leaf: owner.meta.region, owner.meta.a.b.c
	// Detected when any part (after root) is "meta" — everything after it is the subpath.
	for i := 1; i < len(parts); i++ {
		if parts[i].Value == "meta" {
			return tc.translateChainedMetaComparison(db, expr)
		}
	}

	leaf := parts[len(parts)-1].Value

	// Look up the leaf field on the group entity (all traversals resolve to groups)
	subFd, ok := LookupField(EntityGroup, leaf)
	if !ok && !IsCommonField(leaf) {
		return nil, &TranslateError{Message: fmt.Sprintf("unknown field %q for traversal", leaf), Pos: parts[len(parts)-1].Pos}
	}
	if IsCommonField(leaf) && !ok {
		subFd, _ = LookupField(EntityGroup, leaf)
	}

	isTags := subFd.Type == FieldRelation && subFd.Column == "tags"
	if isTags {
		subFd.Type = FieldString // compared by name only
	}
	val, err := tc.resolveDateValue(expr.Value, expr.Operator, subFd)
	if err != nil {
		return nil, err
	}

	steps := tc.buildTraversalChain(parts)

	// Handle relation sub-fields: tags
	if isTags {
		return tc.translateFKChainTag(db, steps, expr.Operator, val)
	}

	// Scalar sub-field
	return tc.translateFKChainScalar(db, steps, subFd.Column, expr.Operator, val, subFd)
}

// translateChainedMetaComparison handles traversal chains ending in meta subpath
// (e.g., owner.meta.region = "eu", owner.meta.a.b.c ~ "val*").
// Reuses the shared meta JSON helpers for consistent behavior.
func (tc *translateContext) translateChainedMetaComparison(db *gorm.DB, expr *ComparisonExpr) (*gorm.DB, error) {
	parts := expr.Field.Parts

	// Find the "meta" part in the chain
	metaIdx := -1
	for i := 1; i < len(parts); i++ {
		if parts[i].Value == "meta" {
			metaIdx = i
			break
		}
	}

	// Extract subpath segments (everything after "meta")
	segments := make([]string, 0, len(parts)-metaIdx-1)
	for i := metaIdx + 1; i < len(parts); i++ {
		segments = append(segments, parts[i].Value)
	}

	if err := validateMetaSegments(segments); err != nil {
		return nil, &TranslateError{Message: err.Error(), Pos: parts[metaIdx+1].Pos}
	}

	// Build FK chain for everything before "meta" (e.g., [owner] or [owner, parent]).
	// Append a dummy leaf so buildTraversalChain processes all traversal steps.
	chainParts := make([]Token, 0, metaIdx+1)
	chainParts = append(chainParts, parts[:metaIdx]...)
	chainParts = append(chainParts, Token{Value: "_meta_leaf"})
	steps := tc.buildTraversalChain(chainParts)

	// Resolve the comparison value
	metaFd := FieldDef{Name: "meta." + strings.Join(segments, "."), Type: FieldMeta, Column: "meta." + strings.Join(segments, ".")}
	val, err := tc.resolveDateValue(expr.Value, expr.Operator, metaFd)
	if err != nil {
		return nil, err
	}

	innerAlias := steps[len(steps)-1].alias
	comparisonExpr, numericFilter, isNumericVal := tc.metaComparisonExprOn(innerAlias, segments, val)

	textExpr := tc.metaJsonTextExprOn(innerAlias, segments)
	// Every supported FK step selects groups, regardless of the root entity.
	indexedNumeric := tc.hasReadyNumericIndex(EntityGroup, segments)
	innerWhere, innerVal := tc.buildMetaClause(comparisonExpr, textExpr, expr.Operator, val, isNumericVal, indexedNumeric)
	if numericFilter != "" {
		innerWhere = numericFilter + " AND " + innerWhere
	}

	isNegated := expr.Operator.Type == TokenNeq || expr.Operator.Type == TokenNotLike || expr.Operator.Type == TokenNotRegex
	isChildrenRoot := tc.isChildrenStep(steps[0])

	if isNegated && isChildrenRoot {
		positiveOp := tc.flipOperator(expr.Operator)
		posWhere, posVal := tc.buildMetaClause(comparisonExpr, textExpr, positiveOp, val, isNumericVal, indexedNumeric)
		if numericFilter != "" {
			posWhere = numericFilter + " AND " + posWhere
		}
		sql, vals := tc.wrapChainSubqueries(steps, posWhere, posVal)
		sql = strings.Replace(sql, steps[0].fkExpr+" IN ", steps[0].fkExpr+" NOT IN ", 1)
		sql = "(" + sql + " OR " + tc.negatedNullClause(steps[0]) + ")"
		db = db.Where(sql, vals...)
		return db, nil
	}

	sql, vals := tc.wrapChainSubqueries(steps, innerWhere, innerVal)
	if isNegated {
		sql = "(" + sql + " OR " + tc.negatedNullClause(steps[0]) + ")"
	}
	db = db.Where(sql, vals...)
	return db, nil
}

// recursiveRoots are traversal roots that walk the group hierarchy transitively
// (as opposed to the fixed-depth FK steps in traversalFieldNames).
var recursiveRoots = map[string]bool{
	"ancestors": true, "descendants": true,
}

// recursiveDepthGuard bounds the ancestors./descendants. walks against cyclic
// owner_id data. These walks carry a depth column, so UNION cannot end a cycle
// for them as it does for SubtreeCTE.
const recursiveDepthGuard = 50

// translateRecursiveComparison handles ancestors.X / descendants.X predicates.
//
// It builds the set of matching groups M from the leaf comparison (always the
// positive form; negation is applied at the outer IN/NOT IN), expands M
// transitively through the group hierarchy via a recursive CTE, and tests the
// entity's base-group column against the expanded set:
//
//   - ancestors.X   → matched groups = strict descendants of M (seed: children
//     of M, walk down).
//   - descendants.X → matched groups = strict ancestors of M (seed: parents of
//     M, walk up).
//
// The base-group column is groups.id for a group entity, else <table>.owner_id.
func (tc *translateContext) translateRecursiveComparison(db *gorm.DB, expr *ComparisonExpr) (*gorm.DB, error) {
	parts := expr.Field.Parts
	root := parts[0].Value // "ancestors" or "descendants"
	isNegated := expr.Operator.Type == TokenNeq || expr.Operator.Type == TokenNotLike || expr.Operator.Type == TokenNotRegex

	mSub, mVal, err := tc.buildRecursiveMatchSubquery(expr)
	if err != nil {
		return nil, err
	}

	setSub := recursiveSet(root, mSub)
	outerCol := tc.groupFK(tc.tableName + ".owner_id")
	if tc.entityType == EntityGroup {
		outerCol = tc.tableName + ".id"
	}

	inOp := "IN"
	if isNegated {
		inOp = "NOT IN"
	}
	sql := fmt.Sprintf("%s %s (%s)", outerCol, inOp, setSub)
	if isNegated && tc.entityType != EntityGroup {
		// Owner-less rows have no base group, so they have no ancestors/descendants
		// and trivially satisfy a negated existential.
		sql = "(" + sql + " OR " + outerCol + " IS NULL)"
	}
	db = db.Where(sql, mVal...)
	return db, nil
}

// recursiveSet selects the IDs of the groups below the groups of mSub, for the
// root "ancestors", or above them, for "descendants". DISTINCT also tells
// PostgreSQL that the list is short: it expects a recursion to give many times
// the rows of its table, and reads a NOT IN list it thinks too long for a hash
// table again for every row.
func recursiveSet(root, mSub string) string {
	if root == "ancestors" {
		// strict descendants of M
		return fmt.Sprintf(
			"WITH RECURSIVE _mrql_anc(id, depth) AS ("+
				"SELECT g.id, 0 FROM groups g WHERE g.owner_id IN (%s) "+
				"UNION ALL "+
				"SELECT c.id, a.depth + 1 FROM groups c JOIN _mrql_anc a ON c.owner_id = a.id WHERE a.depth < %d"+
				") SELECT DISTINCT id FROM _mrql_anc",
			mSub, recursiveDepthGuard)
	}
	// strict ancestors of M
	return fmt.Sprintf(
		"WITH RECURSIVE _mrql_desc(id, depth) AS ("+
			"SELECT g.owner_id, 0 FROM groups g WHERE g.id IN (%s) AND g.owner_id IS NOT NULL "+
			"UNION ALL "+
			"SELECT p.owner_id, d.depth + 1 FROM groups p JOIN _mrql_desc d ON p.id = d.id WHERE p.owner_id IS NOT NULL AND d.depth < %d"+
			") SELECT DISTINCT id FROM _mrql_desc",
		mSub, recursiveDepthGuard)
}

// buildRecursiveMatchSubquery builds the "matching groups" subquery M for a
// recursive comparison, always as the positive form of the operator (negation is
// applied by the caller at the outer IN/NOT IN). It returns a
// "SELECT <group id> FROM ..." fragment with its bind values. All matching
// groups are drawn from the groups table via the alias "gm".
func (tc *translateContext) buildRecursiveMatchSubquery(expr *ComparisonExpr) (string, []interface{}, error) {
	parts := expr.Field.Parts
	posOp := tc.flipOperator(expr.Operator) // flips !=/!~ to =/~; positive operators unchanged

	// Meta subpath leaf: ancestors.meta.a.b.c
	if len(parts) >= 3 && parts[1].Value == "meta" {
		segments := make([]string, 0, len(parts)-2)
		for i := 2; i < len(parts); i++ {
			segments = append(segments, parts[i].Value)
		}
		if err := validateMetaSegments(segments); err != nil {
			return "", nil, &TranslateError{Message: err.Error(), Pos: parts[2].Pos}
		}
		metaFd := FieldDef{Name: "meta." + strings.Join(segments, "."), Type: FieldMeta, Column: "meta." + strings.Join(segments, ".")}
		val, err := tc.resolveDateValue(expr.Value, expr.Operator, metaFd)
		if err != nil {
			return "", nil, err
		}
		comparisonExpr, numericFilter, isNumericVal := tc.metaComparisonExprOn("gm", segments, val)
		textExpr := tc.metaJsonTextExprOn("gm", segments)
		clause, clauseVal := tc.buildMetaClause(comparisonExpr, textExpr, posOp, val, isNumericVal, tc.hasReadyNumericIndex(EntityGroup, segments))
		if numericFilter != "" {
			clause = numericFilter + " AND " + clause
		}
		return "SELECT gm.id FROM " + tc.visibleTable("groups") + " gm WHERE " + clause, clauseVal, nil
	}

	// Single group-field leaf (scalar or tags).
	// LookupField checks common fields first, so a miss covers those too.
	leaf := parts[len(parts)-1].Value
	subFd, ok := LookupField(EntityGroup, leaf)
	if !ok {
		return "", nil, &TranslateError{Message: fmt.Sprintf("unknown field %q for %s", leaf, parts[0].Value), Pos: parts[len(parts)-1].Pos}
	}

	isTags := subFd.Type == FieldRelation && subFd.Column == "tags"
	if isTags {
		subFd.Type = FieldString // compared by name only
	}
	val, err := tc.resolveDateValue(expr.Value, expr.Operator, subFd)
	if err != nil {
		return "", nil, err
	}

	// Tags leaf: M = groups that carry the (positively) matching tag.
	if isTags {
		var tagClause string
		var tagVal interface{}
		if posOp.Type == TokenLike {
			tagClause = "LOWER(t.name) " + tc.likeOperator() + " LOWER(?) ESCAPE '\\'"
			tagVal = tc.likePattern(val)
		} else {
			tagClause = "LOWER(t.name) = LOWER(?)"
			tagVal = val
		}
		return "SELECT gt.group_id FROM group_tags gt JOIN tags t ON t.id = gt.tag_id WHERE " + tagClause + tc.visibleRelated("gt.group_id", "groups"), []interface{}{tagVal}, nil
	}

	// Scalar leaf.
	clause, clauseVals := tc.scalarLeafClause("gm."+subFd.Column, posOp, val, subFd)
	return "SELECT gm.id FROM " + tc.visibleTable("groups") + " gm WHERE " + clause, clauseVals, nil
}

// buildMetaClause builds a WHERE clause for a meta JSON comparison.
// It receives pre-built JSON and text expressions so it works with both
// single keys and subpaths.
func (tc *translateContext) buildMetaClause(comparisonExpr string, textExpr string, op Token, val interface{}, isNumericVal, indexedNumeric bool) (string, []interface{}) {
	if isDateOperand(val) {
		return tc.dateClause(textExpr, op, val)
	}
	if op.Type == TokenLike || op.Type == TokenNotLike {
		likePattern := tc.likePattern(val)
		likeOp := tc.likeOperator()
		if op.Type == TokenNotLike {
			likeOp = "NOT " + likeOp
		}
		return textExpr + " " + likeOp + " ? ESCAPE '\\'", []interface{}{likePattern}
	}

	sqlOp := tc.sqlOperator(op)

	// Regex match applies to the text-extracted value, not the raw JSON value.
	if isRegexOperator(op) {
		return textExpr + " " + sqlOp + " ?", []interface{}{val}
	}

	// PostgreSQL's ->> operator returns text, so binding a Go bool beside it
	// makes pgx try (and fail) to encode that bool as text. The boolean metadata
	// expression yields SQL boolean only for native JSON booleans, preserving the
	// distinction between true and the string "true" while matching its index.
	if tc.requiresNativeJSONBooleanComparison(val) {
		return comparisonExpr + " " + sqlOp + " ?::boolean", []interface{}{val}
	}
	// SQLite's boolean expression maps only native JSON booleans to integer
	// scalars, so direct comparison stays distinct from strings and numbers and
	// matches the expression used by boolean metadata indexes.
	if isBooleanValue(val) {
		return comparisonExpr + " " + sqlOp + " ?", []interface{}{val}
	}

	if !isNumericVal && (op.Type == TokenEq || op.Type == TokenNeq) {
		return "LOWER(" + comparisonExpr + ") " + sqlOp + " LOWER(?)", []interface{}{val}
	}

	if indexedNumeric && isNumericVal && op.Type != TokenNeq {
		return pgIndexedMetaNumericComparison(textExpr, sqlOp), []interface{}{val, val}
	}

	return comparisonExpr + " " + sqlOp + " ?", []interface{}{val}
}

// entityTableName returns the database table name for an entity type.
func entityTableName(et EntityType) string {
	switch et {
	case EntityResource:
		return "resources"
	case EntityNote:
		return "notes"
	case EntityGroup:
		return "groups"
	default:
		return ""
	}
}

// visibleTable is how the translator names an entity table it reaches through
// a join or a subquery: the table itself, or, for a confined principal, a
// derived table of only the rows that principal can see (groups in the
// subtree; resources and notes owned by one), the rule the scope callback
// applies to a query's own table. Tags are global and stay as they are.
func (tc *translateContext) visibleTable(table string) string {
	if tc.visibleRoot == 0 {
		return table
	}
	switch table {
	case "groups":
		return "(SELECT * FROM groups WHERE groups.id IN (" + tc.visibleGroupIDs() + "))"
	case "resources", "notes":
		return fmt.Sprintf("(SELECT * FROM %s WHERE %s.owner_id IN (%s))", table, table, tc.visibleGroupIDs())
	}
	return table
}

// visibleGroupIDs selects the IDs of the groups a confined principal can see.
// The root is a uint formatted into the SQL, so nothing is interpolated from
// user input.
func (tc *translateContext) visibleGroupIDs() string {
	return strings.Replace(scopeCTE, "?", strconv.FormatUint(uint64(tc.visibleRoot), 10), 1)
}

// visibleRelated is " AND <col> IN (visible ids)" for a junction column that
// points at table, or "" when the caller is not confined or table is global.
func (tc *translateContext) visibleRelated(col, table string) string {
	if tc.visibleRoot == 0 || (table != "groups" && table != "resources" && table != "notes") {
		return ""
	}
	return fmt.Sprintf(" AND %s IN (SELECT v.id FROM %s v)", col, tc.visibleTable(table))
}

// groupFK is how the translator reads a foreign key that names a group
// (owner_id, which is also a group's parent) from a row that is not a join
// target already filtered to visible rows. For a confined principal a key
// naming a group it cannot see reads as NULL, so every comparison, IS NULL,
// NOT, AND and OR treats it exactly as a missing parent under three-valued
// logic. Every such read goes through here; TestNoRawGroupFKReadWhenConfined
// fails on one that does not.
func (tc *translateContext) groupFK(fk string) string {
	if tc.visibleRoot == 0 {
		return fk
	}
	return fmt.Sprintf("(CASE WHEN %s IN (SELECT v.id FROM %s v) THEN %s END)", fk, tc.visibleTable("groups"), fk)
}

// translateNode recursively translates an AST node into GORM Where/Or clauses.
func (tc *translateContext) translateNode(db *gorm.DB, node Node) (*gorm.DB, error) {
	switch n := node.(type) {
	case *BinaryExpr:
		return tc.translateBinaryExpr(db, n)
	case *NotExpr:
		return tc.translateNotExpr(db, n)
	case *ComparisonExpr:
		return tc.translateComparisonExpr(db, n)
	case *InExpr:
		return tc.translateInExpr(db, n)
	case *IsExpr:
		return tc.translateIsExpr(db, n)
	case *TextSearchExpr:
		return tc.translateTextSearch(db, n)
	case *SimilarToExpr:
		return tc.translateSimilarTo(db, n)
	case *ScopeCondition:
		return tc.translateScopeCondition(db, n)
	default:
		return nil, &TranslateError{
			Message: fmt.Sprintf("unsupported AST node type %T", node),
			Pos:     node.Pos(),
		}
	}
}

// translateSimilarTo translates SIMILAR TO resource(N) [WITHIN d] into an IN
// over the precomputed resource_similarities pairs, both directions (pairs are
// stored once with resource_id1 < resource_id2). The effective distance is
// COALESCE(p_distance, hamming_distance) — the same read path as the resource
// page's similarity sidebar. The target ID and thresholds are validated
// integers and are inlined as literals (ORDER BY distance must inline anyway —
// GORM's Order() takes no bind values — so the predicate matches).
func (tc *translateContext) translateSimilarTo(db *gorm.DB, expr *SimilarToExpr) (*gorm.DB, error) {
	if tc.entityType != EntityResource {
		// Cross-entity clone of a type-guarded OR branch: inject FALSE, never
		// a TranslateError (which would make executeCrossEntity drop this
		// entity's results entirely). Explicit non-resource queries are
		// already rejected at validation.
		return db.Where("1 = 0"), nil
	}

	dist := expr.Within
	if dist < 0 {
		dist = tc.similarityThreshold
	}

	filter := SimilarPairPredicate("rs", dist, tc.aHashThreshold)
	if tc.visibleRoot != 0 {
		// A target the caller cannot see has no similar resources.
		filter += fmt.Sprintf(" AND %d IN (SELECT v.id FROM %s v)", expr.TargetID, tc.visibleTable("resources"))
	}

	sql := fmt.Sprintf(
		"%s.id IN ("+
			"SELECT rs.resource_id2 FROM resource_similarities rs WHERE rs.resource_id1 = %d AND %s "+
			"UNION ALL "+
			"SELECT rs.resource_id1 FROM resource_similarities rs WHERE rs.resource_id2 = %d AND %s"+
			")",
		tc.tableName, expr.TargetID, filter, expr.TargetID, filter)
	return db.Where(sql), nil
}

// translateBinaryExpr handles AND and OR expressions.
func (tc *translateContext) translateBinaryExpr(db *gorm.DB, expr *BinaryExpr) (*gorm.DB, error) {
	if f := severalRowsBetween(expr); f != nil {
		return tc.translateSeveralRowsBetween(db, f, expr)
	}
	if expr.Operator.Type == TokenAnd {
		var err error
		db, err = tc.translateNode(db, expr.Left)
		if err != nil {
			return nil, err
		}
		return tc.translateNode(db, expr.Right)
	}

	// OR: build each branch using a fresh session with only the Where clauses
	// from that branch, then combine with GORM's Or to produce
	// "WHERE (left conditions) OR (right conditions)".
	leftDB := tc.db.Session(&gorm.Session{NewDB: true})
	leftDB, err := tc.translateNode(leftDB, expr.Left)
	if err != nil {
		return nil, err
	}

	rightDB := tc.db.Session(&gorm.Session{NewDB: true})
	rightDB, err = tc.translateNode(rightDB, expr.Right)
	if err != nil {
		return nil, err
	}

	// Wrap the OR in a nested Where so it's parenthesized when combined
	// with prior AND conditions: A AND (B OR C), not A AND B OR C.
	orGroup := tc.db.Session(&gorm.Session{NewDB: true}).Where(leftDB).Or(rightDB)
	db = db.Where(orGroup)

	return db, nil
}

// translateNotExpr handles NOT expressions.
func (tc *translateContext) translateNotExpr(db *gorm.DB, expr *NotExpr) (*gorm.DB, error) {
	// Build the inner expression in a fresh session, then negate it with Not.
	innerDB := tc.db.Session(&gorm.Session{NewDB: true})
	innerDB, err := tc.translateNode(innerDB, expr.Expr)
	if err != nil {
		return nil, err
	}

	db = db.Not(innerDB)

	return db, nil
}

// translateComparisonExpr handles field op value comparisons.
func (tc *translateContext) translateComparisonExpr(db *gorm.DB, expr *ComparisonExpr) (*gorm.DB, error) {
	fieldName := expr.Field.Name()

	// `shared` is a note-only derived boolean backed by share_token presence.
	if tc.isSharedField(fieldName) {
		lit, ok := expr.Value.(*BooleanLiteral)
		if !ok || !sharedComparisonAllowed(expr.Operator, expr.Value) {
			return nil, &TranslateError{Message: sharedOperatorMessage, Pos: expr.Pos()}
		}
		isShared := lit.Value
		if expr.Operator.Type == TokenNeq {
			isShared = !isShared
		}
		return db.Where(tc.shareTokenPresence(isShared)), nil
	}

	// Regex match (~* / !~*) is PostgreSQL-only. SQLite has no native regex, so
	// reject here as defense-in-depth for direct Translate callers. The primary
	// guard is the up-front ContainsRegexOperator scan in application_context,
	// which returns the same error before execution so cross-entity queries
	// (which swallow per-entity TranslateErrors) don't yield silent empties.
	if isRegexOperator(expr.Operator) && !tc.isPostgres() {
		return nil, &TranslateError{
			Message: "regex match (~*) requires PostgreSQL",
			Pos:     expr.Operator.Pos,
		}
	}

	// Handle type comparisons. These must produce explicit TRUE/FALSE clauses
	// so they compose correctly inside OR and NOT expressions. Returning db
	// unchanged (no clause) would break boolean composition — GORM treats an
	// empty subquery differently from a "WHERE 1=1" subquery in OR/NOT contexts.
	if fieldName == "type" {
		if sl, ok := expr.Value.(*StringLiteral); ok {
			requestedType, valid := ValidEntityTypes[strings.ToLower(sl.Value)]
			if valid {
				matches := requestedType == tc.entityType
				if expr.Operator.Type == TokenNeq {
					matches = !matches
				}
				if matches {
					db = db.Where("1 = 1") // explicit TRUE — composes in OR/NOT
				} else {
					db = db.Where("1 = 0") // explicit FALSE
				}
			}
		}
		return db, nil
	}

	// Handle <relation>.count pseudo-fields before traversal routing —
	// children.count would otherwise be misrouted as a traversal chain.
	if len(expr.Field.Parts) == 2 && expr.Field.Parts[1].Value == "count" {
		if countExpr, ok := tc.relationCountExpr(expr.Field.Parts[0].Value); ok {
			val, err := tc.resolveValue(expr.Value, FieldDef{Name: fieldName, Type: FieldNumber})
			if err != nil {
				return nil, err
			}
			db = db.Where(countExpr+" "+tc.sqlOperator(expr.Operator)+" ?", val)
			return db, nil
		}
		// Count field valid on another entity type: cross-entity field mismatch
		// (e.g., children.count while translating the resource clone of a
		// type-guarded OR). Inject FALSE instead of erroring, matching the
		// entity-specific scalar field behavior below — a TranslateError here
		// would make executeCrossEntity drop this entity's results entirely.
		if isCountFieldOnAnyEntity(expr.Field.Parts[0].Value) {
			db = db.Where("1 = 0")
			return db, nil
		}
	}

	if isLinkedField(expr.Field) {
		return tc.translateLinkedComparison(db, expr)
	}

	// Handle recursive hierarchy traversal: ancestors.X / descendants.X.
	// Checked before the FK-chain routing since these are distinct roots.
	if len(expr.Field.Parts) >= 2 {
		root := expr.Field.Parts[0].Value
		if recursiveRoots[root] {
			return tc.translateRecursiveComparison(db, expr)
		}
	}

	// Handle traversal chains: owner.X, parent.X, children.X, owner.parent.X, etc.
	if len(expr.Field.Parts) >= 2 {
		root := expr.Field.Parts[0].Value
		if traversalFieldNames[root] {
			return tc.translateChainedComparison(db, expr)
		}
	}

	fd, ok := LookupField(tc.entityType, fieldName)
	if !ok {
		// If the field is valid on another entity type, this is a cross-entity
		// field mismatch (e.g., contentType on notes). Inject 1=0 instead of
		// erroring, so OR branches with type guards work correctly.
		if isFieldOnAnyEntity(fieldName) {
			db = db.Where("1 = 0")
			return db, nil
		}
		return nil, &TranslateError{
			Message: fmt.Sprintf("unknown field %q for entity type %s", fieldName, tc.entityType),
			Pos:     expr.Pos(),
		}
	}

	// Resolve the comparison value to a Go value
	val, err := tc.resolveDateValue(expr.Value, expr.Operator, fd)
	if err != nil {
		return nil, err
	}

	// Handle relation fields (tags, groups) with equality and LIKE operators
	if fd.Type == FieldRelation {
		return tc.translateRelationComparison(db, fd, expr.Operator, val)
	}

	// Handle meta fields
	if fd.Type == FieldMeta {
		return tc.translateMetaComparison(db, fd, expr.Operator, val)
	}

	// Regular scalar field comparison
	column := tc.qualifiedColumn(fd.Column)
	op := tc.sqlOperator(expr.Operator)

	if matchesLookupName(fd, expr.Operator, val) {
		sql, vals := tc.lookupNameClause(column, fd, expr.Operator, val)
		return db.Where(sql, vals...), nil
	}
	if isDateOperand(val) {
		clause, vals := tc.dateClause(column, expr.Operator, val)
		return db.Where(clause, vals...), nil
	}

	if expr.Operator.Type == TokenLike || expr.Operator.Type == TokenNotLike {
		return tc.translateLikeComparison(db, tc.likeOperand(column, fd), expr.Operator, val)
	}

	// Regex match: the ~* operator is itself case-insensitive, so no LOWER()
	// wrapping and no wildcard conversion — the pattern is a bind parameter.
	if isRegexOperator(expr.Operator) {
		db = db.Where(column+" "+op+" ?", val)
		return db, nil
	}

	// For string equality, use case-insensitive comparison
	if fd.Type == FieldString && (expr.Operator.Type == TokenEq || expr.Operator.Type == TokenNeq) {
		db = db.Where("LOWER("+column+") "+op+" LOWER(?)", val)
		return db, nil
	}
	if fd.Type == FieldNumber {
		clause, vals := tc.integerClause(column, expr.Operator, val)
		return db.Where(clause, vals...), nil
	}

	db = db.Where(column+" "+op+" ?", val)
	return db, nil
}

// junctionRelation describes a many-to-many relation backed by a junction table.
type junctionRelation struct {
	junctionTable string // e.g. "resource_notes"
	entityCol     string // FK to the queried entity, e.g. "resource_id"
	relatedTable  string // e.g. "notes"
	relatedCol    string // FK to the related entity, e.g. "note_id"
	relatedAlias  string // SQL alias for the related table in subqueries
}

// junctionRelations maps (entity type, relation column) to its junction descriptor.
var junctionRelations = map[EntityType]map[string]junctionRelation{
	EntityResource: {
		"tags":   {junctionTable: "resource_tags", entityCol: "resource_id", relatedTable: "tags", relatedCol: "tag_id", relatedAlias: "t"},
		"groups": {junctionTable: "groups_related_resources", entityCol: "resource_id", relatedTable: "groups", relatedCol: "group_id", relatedAlias: "g"},
		"notes":  {junctionTable: "resource_notes", entityCol: "resource_id", relatedTable: "notes", relatedCol: "note_id", relatedAlias: "n"},
	},
	EntityNote: {
		"tags":      {junctionTable: "note_tags", entityCol: "note_id", relatedTable: "tags", relatedCol: "tag_id", relatedAlias: "t"},
		"groups":    {junctionTable: "groups_related_notes", entityCol: "note_id", relatedTable: "groups", relatedCol: "group_id", relatedAlias: "g"},
		"resources": {junctionTable: "resource_notes", entityCol: "note_id", relatedTable: "resources", relatedCol: "resource_id", relatedAlias: "r"},
	},
	EntityGroup: {
		"tags":      {junctionTable: "group_tags", entityCol: "group_id", relatedTable: "tags", relatedCol: "tag_id", relatedAlias: "t"},
		"resources": {junctionTable: "groups_related_resources", entityCol: "group_id", relatedTable: "resources", relatedCol: "resource_id", relatedAlias: "r"},
		"notes":     {junctionTable: "groups_related_notes", entityCol: "group_id", relatedTable: "notes", relatedCol: "note_id", relatedAlias: "n"},
	},
}

// lookupJunction returns the junction descriptor for a relation column on an entity.
func lookupJunction(entityType EntityType, column string) (junctionRelation, bool) {
	rel, ok := junctionRelations[entityType][column]
	return rel, ok
}

// translateRelationComparison handles tags = "name" and groups = "name" etc.
func (tc *translateContext) translateRelationComparison(db *gorm.DB, fd FieldDef, op Token, val interface{}) (*gorm.DB, error) {
	if rel, ok := lookupJunction(tc.entityType, fd.Column); ok {
		return tc.translateJunctionComparison(db, rel, op, val)
	}
	nameFd := FieldDef{Name: "name", Type: FieldString, Column: "name"}
	idFd := FieldDef{Name: "id", Type: FieldNumber, Column: "id"}
	if table, owned := ownedTables[fd.Column]; owned {
		return tc.translateOwnedComparison(db, table, op, val), nil
	}
	switch fd.Column {
	case "owner_id":
		if isNumericValue(val) {
			clause, vals := tc.integerClause(tc.groupFK(tc.qualifiedColumn("owner_id")), op, val)
			return db.Where(clause, vals...), nil
		}
		// owner = "name" → find entities whose owner group has the given name
		steps := tc.buildTraversalChain([]Token{{Value: "owner"}, {Value: "name"}})
		return tc.translateFKChainScalar(db, steps, "name", op, val, nameFd)
	case "parent_id":
		if isNumericValue(val) {
			// A parent the caller cannot see compares like a missing one: as
			// NULL, under NOT too.
			clause, vals := tc.integerClause(tc.groupFK(tc.qualifiedColumn("owner_id")), op, val)
			return db.Where(clause, vals...), nil
		}
		// parent = "name" → find groups whose parent has the given name
		steps := tc.buildTraversalChain([]Token{{Value: "parent"}, {Value: "name"}})
		return tc.translateFKChainScalar(db, steps, "name", op, val, nameFd)
	case "children":
		if isNumericValue(val) {
			steps := tc.buildTraversalChain([]Token{{Value: "children"}, {Value: "id"}})
			return tc.translateFKChainScalar(db, steps, "id", op, val, idFd)
		}
		// children = "name" → find groups that have a child with the given name
		steps := tc.buildTraversalChain([]Token{{Value: "children"}, {Value: "name"}})
		return tc.translateFKChainScalar(db, steps, "name", op, val, nameFd)
	default:
		return nil, &TranslateError{
			Message: fmt.Sprintf("unsupported relation field %q", fd.Name),
			Pos:     0,
		}
	}
}

// translateJunctionComparison generates a subquery on a junction table, matching
// related entities by name (case-insensitive). Covers tags, groups, notes, resources.
func (tc *translateContext) translateJunctionComparison(db *gorm.DB, rel junctionRelation, op Token, val interface{}) (*gorm.DB, error) {
	isNegated := op.Type == TokenNeq || op.Type == TokenNotLike

	a := rel.relatedAlias
	matchClause, matchVals := tc.relatedMatch(a, op, val)

	inOrNotIn := "IN"
	if isNegated {
		inOrNotIn = "NOT IN"
	}

	subquery := fmt.Sprintf(
		"%s.id %s (SELECT jt.%s FROM %s jt JOIN %s %s ON %s.id = jt.%s WHERE %s)",
		tc.tableName, inOrNotIn, rel.entityCol, rel.junctionTable, tc.visibleTable(rel.relatedTable), a, a, rel.relatedCol, matchClause,
	)

	db = db.Where(subquery, matchVals...)
	return db, nil
}

// relatedMatch is the positive test of a related row, under alias a, against a
// name, a name pattern or an ID. The caller applies a negated operator outside
// the subquery.
func (tc *translateContext) relatedMatch(a string, op Token, val interface{}) (string, []interface{}) {
	if op.Type == TokenLike || op.Type == TokenNotLike {
		if tc.isPostgres() {
			// ILIKE is already case-insensitive; keep the indexed column bare so
			// PostgreSQL's name trigram index remains eligible.
			return a + ".name ILIKE ? ESCAPE '\\'", []interface{}{tc.likePattern(val)}
		}
		return "LOWER(" + a + ".name) LIKE LOWER(?) ESCAPE '\\'", []interface{}{tc.likePattern(val)}
	}
	if isNumericValue(val) {
		return tc.integerClause(a+".id", Token{Type: TokenEq}, val)
	}
	return "LOWER(" + a + ".name) = LOWER(?)", []interface{}{val}
}

// translateTraversalIsNull handles traversal.X IS [NOT] NULL (e.g. parent.name IS NULL,
// owner.description IS NOT NULL, children.category IS NULL).
func (tc *translateContext) translateTraversalIsNull(db *gorm.DB, expr *IsExpr, root string) (*gorm.DB, error) {
	subField := expr.Field.Parts[1].Value

	// Look up the sub-field on the group entity
	subFd, ok := LookupField(EntityGroup, subField)
	if !ok && !IsCommonField(subField) {
		return nil, &TranslateError{
			Message: fmt.Sprintf("unknown field %q for %s traversal", subField, root),
			Pos:     expr.Field.Parts[1].Pos,
		}
	}
	if IsCommonField(subField) {
		subFd, _ = LookupField(EntityGroup, subField)
	}

	col := subFd.Column
	// The "parent" field has a logical Column of "parent_id" but the actual
	// DB column on groups is "owner_id". Map it here.
	if col == "parent_id" {
		col = "owner_id"
	}

	// Determine the FK column based on the root traversal type
	if root == "children" {
		// children.X IS NULL → has some child where X is null (or no children)
		// children.X IS NOT NULL → has some child where X is not null
		srcCol := tc.tableName + ".id"
		if expr.Negated {
			db = db.Where(
				fmt.Sprintf("%s IN (SELECT c.owner_id FROM groups c WHERE c.%s IS NOT NULL AND c.owner_id IS NOT NULL)", srcCol, col),
			)
		} else {
			db = db.Where(
				fmt.Sprintf("(%s IN (SELECT c.owner_id FROM groups c WHERE c.%s IS NULL AND c.owner_id IS NOT NULL) OR %s NOT IN (SELECT owner_id FROM groups WHERE owner_id IS NOT NULL))", srcCol, col, srcCol),
			)
		}
	} else {
		// parent/owner: forward FK traversal
		// X.field IS NULL → FK target exists but field is null, OR no FK at all
		// X.field IS NOT NULL → FK target exists and field is not null
		fkCol := tc.groupFK(tc.tableName + ".owner_id")
		// The leaf is the parent's own column; when that is its parent in turn
		// (parent.parent), it is a group key too.
		leaf := "p." + col
		if col == "owner_id" {
			leaf = tc.groupFK(leaf)
		}
		if expr.Negated {
			db = db.Where(
				fmt.Sprintf("%s IN (SELECT p.id FROM %s p WHERE %s IS NOT NULL)", fkCol, tc.visibleTable("groups"), leaf),
			)
		} else {
			db = db.Where(
				fmt.Sprintf("(%s IN (SELECT p.id FROM %s p WHERE %s IS NULL) OR %s IS NULL)", fkCol, tc.visibleTable("groups"), leaf, fkCol),
			)
		}
	}

	return db, nil
}

// metaKeyPattern matches valid meta keys: only alphanumeric and underscores.
var metaKeyPattern = regexp.MustCompile(`^[a-zA-Z0-9_]+$`)

// isValidMetaKey returns true if the key contains only safe characters for
// interpolation into json_extract paths.
func isValidMetaKey(key string) bool {
	return metaKeyPattern.MatchString(key)
}

// validateMetaSegments checks that each segment in a meta subpath is safe for
// interpolation into JSON extraction paths.
func validateMetaSegments(segments []string) error {
	for _, seg := range segments {
		if !isValidMetaKey(seg) {
			return fmt.Errorf("invalid meta key segment %q: must contain only alphanumeric characters and underscores", seg)
		}
	}
	return nil
}

// metaSubpathSegments extracts the subpath segments from a meta field name.
// "meta.a.b.c" → ["a", "b", "c"]
func metaSubpathSegments(fieldName string) []string {
	return strings.Split(strings.TrimPrefix(fieldName, "meta."), ".")
}

// metaJsonExpr builds the JSON extraction expression for a meta subpath.
// On SQLite: json_extract(table.meta, '$.a.b.c')
// On Postgres: table.meta->'a'->'b'->>'c'  (text extraction on final key)
func (tc *translateContext) metaJsonExpr(segments []string) string {
	return tc.metaJsonExprOn(tc.tableName, segments)
}

// metaJsonExprOn builds the JSON extraction expression using a specific table alias.
func (tc *translateContext) metaJsonExprOn(alias string, segments []string) string {
	if tc.isPostgres() {
		return pgJsonTextPath(alias, segments)
	}
	return sqliteJsonPath(alias, segments)
}

// metaJsonOrderExpr builds a type-preserving JSON extraction expression for
// ORDER BY. PostgreSQL's ->> operator coerces every value to text, which makes
// JSON numbers sort lexicographically (for example, 9 after 10 in ascending
// order). The -> operator keeps the JSONB scalar's native type, matching
// SQLite's json_extract behavior.
func (tc *translateContext) metaJsonOrderExpr(segments []string) string {
	if tc.isPostgres() {
		return pgJsonPath(tc.tableName, segments)
	}
	return sqliteJsonPath(tc.tableName, segments)
}

// metaJsonTextExpr returns a text-typed JSON extraction expression.
func (tc *translateContext) metaJsonTextExpr(segments []string) string {
	return tc.metaJsonExpr(segments)
}

// metaJsonTextExprOn returns a text-typed JSON extraction expression for a specific alias.
func (tc *translateContext) metaJsonTextExprOn(alias string, segments []string) string {
	return tc.metaJsonExprOn(alias, segments)
}

// metaNumericExprOn builds a safe numeric cast expression using a specific table alias.
func (tc *translateContext) metaNumericExprOn(alias string, segments []string) string {
	if tc.isPostgres() {
		return pgMetaNumericExpr(alias, segments)
	}
	return sqliteJsonPath(alias, segments)
}

// metaTypeFilterOn returns a WHERE clause filtering to numeric JSON type rows (SQLite only).
func (tc *translateContext) metaTypeFilterOn(alias string, segments []string) string {
	if tc.isPostgres() {
		return ""
	}
	path := "$." + strings.Join(segments, ".")
	return fmt.Sprintf("json_type(%s.meta, '%s') IN ('integer', 'real')", alias, path)
}

// pgJsonPath builds a type-preserving Postgres JSON path:
// table.meta->'a'->'b'->'c'.
func pgJsonPath(alias string, segments []string) string {
	var b strings.Builder
	b.WriteString(metaColumn(alias))
	for _, seg := range segments {
		b.WriteString("->'" + seg + "'")
	}
	return b.String()
}

// pgJsonTextPath builds Postgres chained arrow JSON path: table.meta->'a'->'b'->>'c'
func pgJsonTextPath(alias string, segments []string) string {
	if len(segments) == 1 {
		return fmt.Sprintf("%s->>'%s'", metaColumn(alias), segments[0])
	}
	var b strings.Builder
	b.WriteString(metaColumn(alias))
	for i, seg := range segments {
		if i == len(segments)-1 {
			b.WriteString("->>'" + seg + "'")
		} else {
			b.WriteString("->'" + seg + "'")
		}
	}
	return b.String()
}

// sqliteJsonPath builds SQLite json_extract path: json_extract(table.meta, '$.a.b.c')
func sqliteJsonPath(alias string, segments []string) string {
	path := "$." + strings.Join(segments, ".")
	return fmt.Sprintf("json_extract(%s, '%s')", metaColumn(alias), path)
}

func sqliteMetaBooleanExpr(alias string, segments []string) string {
	path := "$." + strings.Join(segments, ".")
	return fmt.Sprintf("CASE json_type(%s, '%s') WHEN 'true' THEN 1 WHEN 'false' THEN 0 ELSE NULL END", metaColumn(alias), path)
}

// isNumericValue returns true if the value is a numeric Go type.
func isNumericValue(val interface{}) bool {
	switch val.(type) {
	case int, int8, int16, int32, int64,
		uint, uint8, uint16, uint32, uint64,
		float32, float64:
		return true
	}
	return false
}

func isBooleanValue(val interface{}) bool {
	_, isBooleanVal := val.(bool)
	return isBooleanVal
}

func (tc *translateContext) requiresNativeJSONBooleanComparison(val interface{}) bool {
	return isBooleanValue(val) && tc.isPostgres()
}

// metaComparisonExprOn selects an extraction expression whose SQL type matches
// the comparison value. Boolean expressions are type-checked on both engines;
// other SQLite scalars retain json_extract's native representation.
func (tc *translateContext) metaComparisonExprOn(alias string, segments []string, val interface{}) (comparisonExpr, numericFilter string, isNumericVal bool) {
	if isBooleanValue(val) {
		if tc.isPostgres() {
			return pgMetaBooleanExpr(alias, segments), "", false
		}
		return sqliteMetaBooleanExpr(alias, segments), "", false
	}

	isNumericVal = isNumericValue(val)
	if isNumericVal {
		return tc.metaNumericExprOn(alias, segments), tc.metaTypeFilterOn(alias, segments), true
	}

	return tc.metaJsonExprOn(alias, segments), "", false
}

// translateMetaComparison handles meta.key comparisons using json_extract.
func (tc *translateContext) translateMetaComparison(db *gorm.DB, fd FieldDef, op Token, val interface{}) (*gorm.DB, error) {
	segments := metaSubpathSegments(fd.Name)

	if err := validateMetaSegments(segments); err != nil {
		return nil, &TranslateError{Message: err.Error(), Pos: 0}
	}

	comparisonExpr, numericFilter, isNumericVal := tc.metaComparisonExprOn(tc.tableName, segments, val)
	if numericFilter != "" {
		db = db.Where(numericFilter)
	}

	clause, values := tc.buildMetaClause(comparisonExpr, tc.metaJsonTextExpr(segments), op, val, isNumericVal, tc.hasReadyNumericIndex(tc.entityType, segments))
	return db.Where(clause, values...), nil
}

// metaInClause tests a meta key for membership in a list that holds a number.
// A number is compared as = compares it, so 5 finds 5.0, and the other values as
// text. The clause is one operand for NOT, NULL for a row without a value and
// false for a value of another kind.
func (tc *translateContext) metaInClause(segments []string, fd FieldDef, values []interface{}) (string, []interface{}) {
	var numbers, booleans, others []interface{}
	for _, v := range values {
		switch {
		case isNumericValue(v):
			numbers = append(numbers, v)
		case isBooleanValue(v) && !tc.isPostgres():
			booleans = append(booleans, v)
		default:
			others = append(others, v)
		}
	}
	text := tc.metaJsonExpr(segments)
	number := tc.metaNumericExprOn(tc.tableName, segments)
	binds := []interface{}{numbers}
	var clause string
	if tc.isPostgres() {
		// The number is NULL for a value of another kind.
		clause = "COALESCE(" + number + " IN (?), " + text + " <> " + text + ")"
		if tc.hasReadyNumericIndex(tc.entityType, segments) {
			clause = "(" + pgIndexedMetaNumericComparison(text, "IN") + " AND " + clause + ")"
			binds = []interface{}{numbers, numbers, numbers}
		}
	} else {
		// json_extract reads true as 1.
		kind := fmt.Sprintf("json_type(%s, '%s')", metaColumn(tc.tableName), sqliteMetaPath(segments))
		clause = "(" + number + " IN (?) AND " + kind + " NOT IN ('true', 'false'))"
		if len(booleans) > 0 {
			clause += " OR (" + number + " IN (?) AND " + kind + " NOT IN ('integer', 'real'))"
			binds = append(binds, booleans)
		}
	}
	if sql, vals, ok := tc.dateInClause(text, false, others, fd); ok {
		clause += " OR " + sql
		binds = append(binds, vals...)
	} else if len(others) > 0 {
		for i, v := range others {
			others[i] = tc.lowerText(v)
		}
		clause += " OR LOWER(" + text + ") IN (?)"
		binds = append(binds, others)
	}
	return "(" + clause + ")", binds
}

// translateInExpr handles field IN (...) and field NOT IN (...).
func (tc *translateContext) translateInExpr(db *gorm.DB, expr *InExpr) (*gorm.DB, error) {
	if isLinkedField(expr.Field) {
		return tc.translateLinkedIn(db, expr)
	}

	fieldName := expr.Field.Name()
	fd, ok := LookupField(tc.entityType, fieldName)
	if !ok {
		if isFieldOnAnyEntity(fieldName) {
			db = db.Where("1 = 0")
			return db, nil
		}
		return nil, &TranslateError{
			Message: fmt.Sprintf("unknown field %q for entity type %s", fieldName, tc.entityType),
			Pos:     expr.Pos(),
		}
	}

	// #167: IN compared the raw share token, an oracle for guessed tokens.
	if tc.isSharedField(fieldName) {
		return nil, &TranslateError{Message: sharedOperatorMessage, Pos: expr.Pos()}
	}

	values := make([]interface{}, len(expr.Values))
	for i, v := range expr.Values {
		resolved, err := tc.resolveDateValue(v, Token{Type: TokenEq}, fd)
		if err != nil {
			return nil, err
		}
		values[i] = resolved
	}

	// Handle relation fields (tags, groups) with IN using subqueries,
	// similar to translateRelationComparison but matching multiple values.
	if fd.Type == FieldRelation {
		return tc.translateRelationIn(db, fd, expr.Negated, values)
	}

	// Handle meta fields — need json_extract, not qualifiedColumn
	if fd.Type == FieldMeta {
		segments := metaSubpathSegments(fd.Name)
		if err := validateMetaSegments(segments); err != nil {
			return nil, &TranslateError{Message: err.Error()}
		}
		if hasNumericValue(values) {
			clause, vals := tc.metaInClause(segments, fd, values)
			if expr.Negated {
				clause = "NOT " + clause
			}
			return db.Where(clause, vals...), nil
		}
		jsonExpr := tc.metaJsonExpr(segments)
		if clause, vals, ok := tc.dateInClause(jsonExpr, expr.Negated, values, fd); ok {
			return db.Where(clause, vals...), nil
		}
		// Case-insensitive IN for string meta values. PostgreSQL reads every
		// meta value as text.
		hasStrings := tc.isPostgres()
		for _, v := range values {
			if _, ok := v.(string); ok {
				hasStrings = true
				break
			}
		}
		if hasStrings {
			lowerValues := make([]interface{}, len(values))
			for i, v := range values {
				lowerValues[i] = tc.lowerText(v)
			}
			if expr.Negated {
				db = db.Where("LOWER("+jsonExpr+") NOT IN (?)", lowerValues)
			} else {
				db = db.Where("LOWER("+jsonExpr+") IN (?)", lowerValues)
			}
		} else {
			if expr.Negated {
				db = db.Where(jsonExpr+" NOT IN (?)", values)
			} else {
				db = db.Where(jsonExpr+" IN (?)", values)
			}
		}
		return db, nil
	}

	column := tc.qualifiedColumn(fd.Column)

	if lookupNameTables[fd.Column] != "" && hasStringValue(values) {
		sql, vals := tc.lookupNamesClause(column, fd, expr.Negated, values)
		return db.Where(sql, vals...), nil
	}
	if clause, vals, ok := tc.dateInClause(column, expr.Negated, values, fd); ok {
		return db.Where(clause, vals...), nil
	}
	if fd.Type == FieldNumber {
		clause, vals := tc.integerInClause(column, expr.Negated, values)
		return db.Where(clause, vals...), nil
	}

	if fd.Type == FieldString {
		// Case-insensitive IN for strings
		lowerValues := make([]interface{}, len(values))
		for i, v := range values {
			lowerValues[i] = tc.lowerText(v)
		}
		if expr.Negated {
			db = db.Where("LOWER("+column+") NOT IN (?)", lowerValues)
		} else {
			db = db.Where("LOWER("+column+") IN (?)", lowerValues)
		}
	} else {
		if expr.Negated {
			db = db.Where(column+" NOT IN (?)", values)
		} else {
			db = db.Where(column+" IN (?)", values)
		}
	}

	return db, nil
}

// translateRelationIn handles field IN (...) for relation fields (tags, groups).
// As with =, a whole number is an ID; anything else is a name, as is a number
// too large for an ID.
func (tc *translateContext) translateRelationIn(db *gorm.DB, fd FieldDef, negated bool, values []interface{}) (*gorm.DB, error) {
	for i, v := range values {
		if _, whole := integerPlace(v); !whole || !isNumericValue(v) {
			values[i] = fmt.Sprint(v)
		}
	}
	if table, owned := ownedTables[fd.Column]; owned {
		return tc.translateOwnedIn(db, table, negated, values), nil
	}

	inOrNotIn := "IN"
	if negated {
		inOrNotIn = "NOT IN"
	}

	rel, ok := lookupJunction(tc.entityType, fd.Column)
	if !ok {
		return nil, &TranslateError{
			Message: fmt.Sprintf("IN not supported for relation field %q", fd.Name),
		}
	}

	a := rel.relatedAlias
	match, vals := relatedInList(a, values)
	subquery := fmt.Sprintf(
		"%s.id %s (SELECT jt.%s FROM %s jt JOIN %s %s ON %s.id = jt.%s WHERE %s)",
		tc.tableName, inOrNotIn, rel.entityCol, rel.junctionTable, tc.visibleTable(rel.relatedTable), a, a, rel.relatedCol, match,
	)
	return db.Where(subquery, vals...), nil
}

// translateIsExpr handles IS EMPTY, IS NOT EMPTY, IS NULL, IS NOT NULL.
func (tc *translateContext) translateIsExpr(db *gorm.DB, expr *IsExpr) (*gorm.DB, error) {
	fieldName := expr.Field.Name()

	if expr.IsNull && isLinkedField(expr.Field) {
		return tc.translateLinkedIsNull(db, expr)
	}

	// Handle traversal IS NULL / IS NOT NULL via traversal subquery
	if len(expr.Field.Parts) == 2 && expr.IsNull {
		root := expr.Field.Parts[0].Value
		if traversalFieldNames[root] {
			return tc.translateTraversalIsNull(db, expr, root)
		}
	}

	fd, ok := LookupField(tc.entityType, fieldName)
	if !ok {
		if isFieldOnAnyEntity(fieldName) {
			db = db.Where("1 = 0")
			return db, nil
		}
		return nil, &TranslateError{
			Message: fmt.Sprintf("unknown field %q for entity type %s", fieldName, tc.entityType),
			Pos:     expr.Pos(),
		}
	}

	// IS NULL, IS EMPTY and their negations all test presence for `shared`.
	if tc.isSharedField(fieldName) {
		return db.Where(tc.shareTokenPresence(expr.Negated)), nil
	}

	if expr.IsNull {
		// For relation fields, IS NULL is equivalent to IS EMPTY — redirect
		if fd.Type == FieldRelation {
			return tc.translateRelationIsEmpty(db, fd, expr.Negated)
		}

		// IS NULL / IS NOT NULL for scalar and meta fields
		var column string
		if fd.Type == FieldMeta {
			segments := metaSubpathSegments(fd.Name)
			column = tc.metaJsonExpr(segments)
		} else {
			column = tc.qualifiedColumn(fd.Column)
		}
		if expr.Negated {
			db = db.Where(column + " IS NOT NULL")
		} else {
			db = db.Where(column + " IS NULL")
		}
		return db, nil
	}

	// IS EMPTY / IS NOT EMPTY — for relation fields, check junction table
	if fd.Type == FieldRelation {
		return tc.translateRelationIsEmpty(db, fd, expr.Negated)
	}

	// IS EMPTY / IS NOT EMPTY for scalar fields: treat as NULL/empty check.
	// Meta fields need json_extract, not a direct column reference.
	var column string
	if fd.Type == FieldMeta {
		segments := metaSubpathSegments(fd.Name)
		column = tc.metaJsonExpr(segments)
	} else {
		column = tc.qualifiedColumn(fd.Column)
		if fd.Type != FieldString {
			// A number or a date has no empty text to compare with; PostgreSQL
			// refuses the comparison.
			if expr.Negated {
				return db.Where(column + " IS NOT NULL"), nil
			}
			return db.Where(column + " IS NULL"), nil
		}
	}
	if expr.Negated {
		db = db.Where(column + " IS NOT NULL AND " + column + " != ''")
	} else {
		db = db.Where(column + " IS NULL OR " + column + " = ''")
	}

	return db, nil
}

// translateRelationIsEmpty handles IS EMPTY / IS NOT EMPTY for relation fields.
func (tc *translateContext) translateRelationIsEmpty(db *gorm.DB, fd FieldDef, negated bool) (*gorm.DB, error) {
	existsOp := "NOT EXISTS"
	if negated {
		existsOp = "EXISTS"
	}

	if rel, ok := lookupJunction(tc.entityType, fd.Column); ok {
		subquery := fmt.Sprintf(
			"%s (SELECT 1 FROM %s jt WHERE jt.%s = %s.id%s)",
			existsOp, rel.junctionTable, rel.entityCol, tc.tableName, tc.visibleRelated("jt."+rel.relatedCol, rel.relatedTable),
		)
		db = db.Where(subquery)
		return db, nil
	}

	if table, owned := ownedTables[fd.Column]; owned {
		return db.Where(existsOp + " (SELECT 1 " + tc.ownedRows(table) + ")"), nil
	}

	switch fd.Column {
	case "owner_id", "parent_id":
		// owner/parent IS EMPTY → owner_id IS NULL, where a group the caller
		// cannot see counts as missing, as in the traversal paths.
		fk := tc.groupFK(tc.tableName + ".owner_id")
		if negated {
			db = db.Where(fk + " IS NOT NULL")
		} else {
			db = db.Where(fk + " IS NULL")
		}

	case "children":
		// children IS EMPTY → no rows in groups where owner_id = this group's id
		subquery := fmt.Sprintf(
			"%s (SELECT 1 FROM groups c WHERE c.owner_id = %s.id)",
			existsOp, tc.tableName,
		)
		db = db.Where(subquery)

	case "similar_images":
		// Match ResourceQuery.ShowWithSimilar exactly: the resource must have an
		// image hash and another image_hashes row with the same DHash.
		subquery := fmt.Sprintf(
			"%s (SELECT 1 FROM image_hashes ih WHERE ih.resource_id = %s.id AND EXISTS (SELECT 1 FROM image_hashes i WHERE ih.d_hash = i.d_hash AND ih.id <> i.id%s))",
			existsOp, tc.tableName,
			// Only a duplicate the caller can see counts.
			tc.visibleRelated("i.resource_id", "resources"),
		)
		db = db.Where(subquery)
	}

	return db, nil
}

// translateTextSearch handles TEXT ~ "query" for full-text search. An empty
// text is no condition; a text without a letter or digit matches nothing.
func (tc *translateContext) translateTextSearch(db *gorm.DB, expr *TextSearchExpr) (*gorm.DB, error) {
	if strings.TrimSpace(expr.Value.Value) == "" {
		return db, nil
	}
	search := fts.ParseTextSearch(expr.Value.Value)
	if len(search) == 0 {
		return db.Where("1 = 0"), nil
	}

	if !tc.hasFTS() {
		op := "LIKE"
		if tc.isPostgres() {
			op = "ILIKE"
		}
		filter, args := search.LikeFilter(op, []string{tc.tableName + ".name", tc.tableName + ".description"})
		return db.Where(filter, args...), nil
	}

	if tc.isPostgres() {
		filter, args := search.PostgresFilter(tc.tableName)
		if search.HasPrefix() {
			// PostgreSQL takes at least 1 row in 200 for each word start it has
			// not seen, however rare it is.
			// The IDs stand in the SQL an explain shows, so they are only those
			// the caller can see.
			from := tc.tableName
			if visible := tc.visibleTable(from); visible != from {
				from = visible + " " + tc.tableName
			}
			ids, ok := tc.findIDs(fmt.Sprintf("SELECT %s.id FROM %s WHERE %s", tc.tableName, from, filter), args...)
			if ok {
				return db.Where(inIDs(tc.tableName+".id", ids)), nil
			}
			if tc.inAggregate {
				return db.Where(tc.joinTextMatches(filter, args)), nil
			}
		}
		return db.Where(filter, args...), nil
	}

	ftsTable := tc.tableName + "_fts"
	return db.Where(fmt.Sprintf(
		"%s.id IN (SELECT rowid FROM %s WHERE %s MATCH ?)",
		tc.tableName, ftsTable, ftsTable,
	), search.SQLiteMatch()), nil
}

// resolveValue converts an AST value node to a Go value suitable for SQL parameters.
func (tc *translateContext) resolveValue(node Node, fd FieldDef) (interface{}, error) {
	if text, ok := literalText(node, fd); ok {
		return text, nil
	}
	switch v := node.(type) {
	case *StringLiteral:
		return v.Value, nil
	case *NumberLiteral:
		// Use Raw for file size fields (already converted to bytes)
		if fd.Column == "file_size" && v.Unit != "" {
			return v.Raw, nil
		}
		// Return as float64 for general numeric comparisons
		if v.Value == float64(int64(v.Value)) {
			return int64(v.Value), nil
		}
		return v.Value, nil
	case *BooleanLiteral:
		return v.Value, nil
	case *RelDateLiteral:
		return resolveRelativeDate(v, tc.clock(fd)), nil
	case *FuncCall:
		return resolveFunction(v, tc.clock(fd))
	default:
		return nil, &TranslateError{
			Message: fmt.Sprintf("unsupported value type %T", node),
			Pos:     node.Pos(),
		}
	}
}

// literalText is a number or boolean compared with a text column, as the text
// it was written as: PostgreSQL refuses to bind anything else beside such a
// column. A relation keeps a number, which is an ID there.
func literalText(node Node, fd FieldDef) (string, bool) {
	switch v := node.(type) {
	case *NumberLiteral:
		if fd.Type != FieldString {
			return "", false
		}
		if v.Text != "" {
			return v.Text, true
		}
		if v.Token.Type == TokenNumber {
			return v.Token.Value, true
		}
		return strconv.FormatFloat(v.Value, 'f', -1, 64), true
	case *BooleanLiteral:
		return strconv.FormatBool(v.Value), fd.Type == FieldString || fd.Type == FieldRelation
	}
	return "", false
}

// resolveFunction resolves NOW() and START_OF_*() to an instant. The functions
// that name a period are resolved by resolveDateValue.
func resolveFunction(fc *FuncCall, now time.Time) (time.Time, error) {
	if funcName(fc) == "NOW" {
		return now, nil
	}
	if p, ok := namedPeriod(startFunctions[funcName(fc)], now); ok {
		return dayStart(p.start, now.Location()), nil
	}
	return time.Time{}, &TranslateError{
		Message: fmt.Sprintf("unknown function %q", fc.Name),
	}
}

// sqlOperator maps a token operator to its SQL equivalent.
func (tc *translateContext) sqlOperator(op Token) string {
	switch op.Type {
	case TokenEq:
		return "="
	case TokenNeq:
		return "!="
	case TokenGt:
		return ">"
	case TokenGte:
		return ">="
	case TokenLt:
		return "<"
	case TokenLte:
		return "<="
	case TokenLike:
		return tc.likeOperator()
	case TokenNotLike:
		return "NOT " + tc.likeOperator()
	case TokenRegex:
		return "~*"
	case TokenNotRegex:
		return "!~*"
	default:
		return "="
	}
}

// isRegexOperator reports whether op is the PostgreSQL regex match (~*) or its
// negation (!~*).
func isRegexOperator(op Token) bool {
	return op.Type == TokenRegex || op.Type == TokenNotRegex
}

// likeOperator returns "ILIKE" for Postgres, "LIKE" for everything else.
func (tc *translateContext) likeOperator() string {
	if tc.db.Config.Dialector.Name() == "postgres" {
		return "ILIKE"
	}
	return "LIKE"
}

// qualifiedColumn returns the fully qualified column name (table.column).
//
// The note's share_token column is the one exception: it is a bearer
// credential (#107, #167), so every generic path that turns a field into SQL
// (comparisons, IN, aggregates, keys, ORDER BY) gets the presence expression
// instead, 1 when the note is shared and 0 otherwise. Only shareTokenPresence
// names the raw column.
func (tc *translateContext) qualifiedColumn(column string) string {
	if column == shareTokenColumn && tc.entityType == EntityNote {
		return "(CASE WHEN " + tc.tableName + "." + shareTokenColumn + " IS NOT NULL THEN 1 ELSE 0 END)"
	}
	return tc.tableName + "." + column
}

// shareTokenColumn backs the note-only `shared` field.
const shareTokenColumn = "share_token"

// isSharedField reports whether fieldName is the note-only `shared` field.
func (tc *translateContext) isSharedField(fieldName string) bool {
	return fieldName == "shared" && tc.entityType == EntityNote
}

// shareTokenPresence is the WHERE condition "the note is shared" (or, with
// shared false, "is not shared").
func (tc *translateContext) shareTokenPresence(shared bool) string {
	if shared {
		return tc.tableName + "." + shareTokenColumn + " IS NOT NULL"
	}
	return tc.tableName + "." + shareTokenColumn + " IS NULL"
}

// relationCountExpr returns the correlated COUNT(*) subquery for a countable
// relation field (junction-backed relations, children or own contents on group).
func (tc *translateContext) relationCountExpr(fieldName string) (string, bool) {
	fd, ok := LookupField(tc.entityType, fieldName)
	if !ok || fd.Type != FieldRelation {
		return "", false
	}
	if rel, isJunction := lookupJunction(tc.entityType, fd.Column); isJunction {
		return fmt.Sprintf("(SELECT COUNT(*) FROM %s jt WHERE jt.%s = %s.id%s)", rel.junctionTable, rel.entityCol, tc.tableName, tc.visibleRelated("jt."+rel.relatedCol, rel.relatedTable)), true
	}
	if table, owned := ownedTables[fd.Column]; owned {
		return "(SELECT COUNT(*) " + tc.ownedRows(table) + ")", true
	}
	if fd.Column == "children" {
		return fmt.Sprintf("(SELECT COUNT(*) FROM groups c WHERE c.owner_id = %s.id)", tc.tableName), true
	}
	return "", false
}

// resolveOrderByColumn converts a FieldExpr to a qualified column name for
// ORDER BY. It returns an error only for context-sensitive keys that can fail at
// translation time (currently RANK when the FTS index is unavailable); a "" (nil
// error) result means "drop this ordering" (rank with an empty/dropped term).
func (tc *translateContext) resolveOrderByColumn(f *FieldExpr) (string, error) {
	fieldName := f.Name()

	// "rank" → full-text relevance of the single TEXT ~ predicate (validated:
	// determined entity, no GROUP BY, exactly one TextSearchExpr). Checked before
	// field lookup so a stray field named rank never shadows it.
	if len(f.Parts) == 1 && strings.EqualFold(f.Parts[0].Value, "rank") && tc.textSearchTarget != nil {
		return tc.rankOrderExpr()
	}

	// "distance" → perceptual distance to the single SIMILAR TO target
	// (validated: resource entity, exactly one SimilarToExpr in WHERE). The
	// COALESCE(..., 255) sentinel pins pairless rows (possible under OR/NOT)
	// to the end in ASC order on both dialects — SQLite sorts NULLs first,
	// Postgres last.
	if len(f.Parts) == 1 && f.Parts[0].Value == "distance" && tc.similarTarget != nil && tc.entityType == EntityResource {
		return fmt.Sprintf(
			"COALESCE((SELECT MIN(%s) FROM resource_similarities rs "+
				"WHERE ((rs.resource_id1 = %d AND rs.resource_id2 = %s.id) OR (rs.resource_id2 = %d AND rs.resource_id1 = %s.id))%s), 255)",
			SimilarPairDistance("rs"), tc.similarTarget.TargetID, tc.tableName, tc.similarTarget.TargetID, tc.tableName,
			// A target the caller cannot see has no distances, like a missing one.
			tc.visibleRelated(strconv.FormatInt(tc.similarTarget.TargetID, 10), "resources")), nil
	}

	// <relation>.count → correlated COUNT(*) subquery (valid in ORDER BY on
	// both SQLite and PostgreSQL).
	if len(f.Parts) == 2 && f.Parts[1].Value == "count" {
		if expr, ok := tc.relationCountExpr(f.Parts[0].Value); ok {
			return expr, nil
		}
	}

	// Date bucket keys in bucketed GROUP BY mode (validated to appear in the
	// GROUP BY clause) order by the bucket expression.
	if len(f.Parts) == 2 {
		if expr, ok := tc.dateBucketFieldExpr(fieldName); ok {
			return expr, nil
		}
	}

	// Handle meta.key → type-preserving JSON extraction per dialect. Schema
	// forms store number/integer fields as JSON numbers, so retaining the JSONB
	// scalar type on Postgres makes numeric metadata sort numerically instead of
	// as text. SQLite's json_extract already preserves scalar types.
	if strings.HasPrefix(fieldName, "meta.") {
		segments := metaSubpathSegments(fieldName)
		return tc.metaJsonOrderExpr(segments), nil
	}

	if expr, ok := tc.sharedPresenceExpr(fieldName); ok {
		return expr, nil
	}

	fd, ok := LookupField(tc.entityType, fieldName)
	if !ok {
		// Never pass an unknown name through as a column: a name the validator
		// would have rejected may still be a real column (share_token, #167).
		return "", unknownFieldError(fieldName, f.Pos())
	}

	return tc.qualifiedColumn(fd.Column), nil
}

// rankOrderExpr builds the inline ORDER BY relevance expression for the single
// TEXT ~ predicate, from the same search the predicate matches with. It returns
// "" (nil error) for a text without words: every row or none matches it, so
// there is no order. It is a TranslateError when the FTS index is unavailable (a
// rank over a LIKE fallback would silently lie). GORM's Order() takes no bind
// values, so the words are inlined as SQL string literals, quoted per dialect.
func (tc *translateContext) rankOrderExpr() (string, error) {
	search := fts.ParseTextSearch(tc.textSearchTarget.Value.Value)
	if len(search) == 0 {
		return "", nil
	}
	if !tc.hasFTS() {
		return "", &TranslateError{
			Message: "ORDER BY RANK requires the full-text index (server started with FTS disabled)",
			Pos:     0,
		}
	}

	if tc.isPostgres() {
		// Negation orders the best match first; a row that does not match
		// scores 0. ts_rank alone is above 0 for a row that holds some of the
		// words, so the match is tested again where the filter lets such a row
		// through (the predicate sits under OR or NOT). COALESCE covers NULL
		// search_vector rows.
		rank := "-" + search.PostgresRank(tc.tableName)
		if !requiresTextMatch(tc.query.Where) {
			rank = "CASE WHEN " + search.PostgresInlineFilter(tc.tableName) + " THEN " + rank + " ELSE 0 END"
		}
		return "COALESCE(" + rank + ", 0)", nil
	}

	// The matches are read once, into a list the rest of the query looks rows up
	// in. A lookup of one row in an FTS5 table reads the matches of every word
	// again, and a common word can match a large part of the table.
	ftsTable := tc.tableName + "_fts"
	lit := fts.SQLiteLiteral(search.SQLiteMatch())
	if tc.visibleRoot != 0 {
		// bm25 weighs a match by document frequency and average length over the
		// whole FTS table, so rows a confined principal cannot see would change
		// its order. FTS5 has no corpus-independent score, so a confined
		// principal gets matches first, newest ID first: an order that depends
		// on each row alone.
		return fmt.Sprintf(
			"CASE WHEN %s.id IN (SELECT rowid FROM %s WHERE %s MATCH %s) THEN -%s.id ELSE 1e18 END",
			tc.tableName, ftsTable, ftsTable, lit, tc.tableName), nil
	}
	// bm25 of a match is negative (smaller = better); the 1e9 sentinel pins
	// non-matching rows (possible when the TEXT predicate sits under OR/NOT) to
	// the end in ASC order. Without MATERIALIZED, SQLite would look each row up
	// in the FTS5 table after all.
	return fmt.Sprintf(
		"COALESCE((WITH _mrql_rank AS MATERIALIZED (SELECT rowid AS id, bm25(%s) AS score FROM %s WHERE %s MATCH %s) "+
			"SELECT _mrql_rank.score FROM _mrql_rank WHERE _mrql_rank.id = %s.id), 1e9)",
		ftsTable, ftsTable, ftsTable, lit, tc.tableName), nil
}

// translateLikeComparison handles ~ and !~ operators with MRQL wildcard conversion.
func (tc *translateContext) translateLikeComparison(db *gorm.DB, column string, op Token, val interface{}) (*gorm.DB, error) {
	pattern := tc.likePattern(val)
	escapeClause := " ESCAPE '\\'"
	if tc.isPostgres() {
		if op.Type == TokenNotLike {
			return db.Where(column+" NOT ILIKE ?"+escapeClause, pattern), nil
		}
		return db.Where(column+" ILIKE ?"+escapeClause, pattern), nil
	}
	if op.Type == TokenNotLike {
		db = db.Where("LOWER("+column+") NOT LIKE LOWER(?)"+escapeClause, pattern)
	} else {
		db = db.Where("LOWER("+column+") LIKE LOWER(?)"+escapeClause, pattern)
	}
	return db, nil
}

// lowerText is the lower-cased text of a bound value, memoized per translation
// for the same reason as likePattern: one parameter repeated across an IN list
// would otherwise be copied and lower-cased once per occurrence.
func (tc *translateContext) lowerText(val interface{}) string {
	text, isString := val.(string)
	if !isString {
		text = fmt.Sprint(val)
	}
	if p, ok := tc.lowerMemo[text]; ok {
		return p
	}
	p := strings.ToLower(text)
	if tc.lowerMemo == nil {
		tc.lowerMemo = map[string]string{}
	}
	tc.lowerMemo[text] = p
	return p
}

// likePattern is convertMRQLWildcards on val's text, memoized per translation:
// the escaping makes several copies of the operand, and the same bound
// parameter can appear in hundreds of comparisons.
func (tc *translateContext) likePattern(val interface{}) string {
	text, isString := val.(string)
	if !isString {
		text = fmt.Sprint(val) // fmt copies even a string, so only other types go through it
	}
	if p, ok := tc.likeMemo[text]; ok {
		return p
	}
	p := convertMRQLWildcards(text)
	if tc.likeMemo == nil {
		tc.likeMemo = map[string]string{}
	}
	// Every distinct operand is kept: a cap would let an operand used after the
	// cap is full be copied once per occurrence. The distinct operands are
	// bounded by the admitted parameter bytes.
	tc.likeMemo[text] = p
	return p
}

// convertMRQLWildcards turns an MRQL pattern into a LIKE pattern for
// `ESCAPE '\'`. MRQL wildcards become SQL ones (* → %, ? → _), and SQL
// wildcards in the value are escaped. A backslash makes the next character
// literal (`\*`, `\?`, `\\`), and a trailing backslash is a literal backslash.
// If the value has no unescaped wildcard, it is wrapped with % on both sides
// so ~ acts as a "contains" match.
func convertMRQLWildcards(s string) string {
	var sb strings.Builder
	sb.Grow(len(s) + 2)
	hasWildcards := false
	// Every byte compared here is ASCII, so a multi-byte rune is copied whole.
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\\' {
			if i+1 == len(s) {
				sb.WriteString(`\\`)
				break
			}
			i++
			c = s[i]
			if c == '%' || c == '_' || c == '\\' {
				sb.WriteByte('\\')
			}
			sb.WriteByte(c)
			continue
		}
		switch c {
		case '%', '_':
			sb.WriteByte('\\')
			sb.WriteByte(c)
		case '*':
			hasWildcards = true
			sb.WriteByte('%')
		case '?':
			hasWildcards = true
			sb.WriteByte('_')
		default:
			sb.WriteByte(c)
		}
	}
	if !hasWildcards {
		return "%" + sb.String() + "%"
	}
	return sb.String()
}

// GroupByResult holds the result of a GROUP BY query.
type GroupByResult struct {
	Mode string           `json:"mode"` // "aggregated" or "bucketed"
	Rows []map[string]any `json:"rows,omitempty"`
}

// TranslateGroupBy translates and executes a GROUP BY query.
// For aggregated mode (aggregates present), it returns flat rows.
// For bucketed mode (no aggregates), it returns nil -- the caller handles bucketing.
func TranslateGroupBy(q *Query, db *gorm.DB, opts TranslateOptions) (*GroupByResult, error) {
	if q.GroupBy == nil {
		return nil, &TranslateError{Message: "TranslateGroupBy called without GROUP BY clause", Pos: 0}
	}

	entityType := q.EntityType
	if entityType == EntityUnspecified {
		entityType = ExtractEntityType(q)
	}
	if entityType == EntityUnspecified {
		return nil, &TranslateError{Message: "entity type is required for GROUP BY", Pos: 0}
	}

	tc := newTranslateContext(db, entityType, q, opts)

	result := db.Table(tc.tableName)

	// Apply WHERE clause
	if q.Where != nil {
		var err error
		result, err = tc.translateNode(result, q.Where)
		if err != nil {
			return nil, err
		}
	}

	// Apply scope filter: the recursive CTE, plus the resolved subtree inline
	if opts.ScopeGroupID > 0 {
		result = applyScope(result, entityType, opts)
	}

	if len(q.GroupBy.Aggregates) > 0 {
		return tc.translateAggregatedGroupBy(result, q)
	}

	// Bucketed mode -- return nil to signal caller should handle it
	return nil, nil
}

// BuildAggregatedGroupBy composes the aggregated GROUP BY query (SELECT ...
// GROUP BY ... HAVING ... ORDER BY ... LIMIT) as a *gorm.DB without executing
// it. Used by EXPLAIN; the execution path goes through TranslateGroupBy.
func BuildAggregatedGroupBy(q *Query, db *gorm.DB, opts TranslateOptions) (*gorm.DB, error) {
	if q.GroupBy == nil || len(q.GroupBy.Aggregates) == 0 {
		return nil, &TranslateError{Message: "BuildAggregatedGroupBy requires GROUP BY with aggregates", Pos: 0}
	}
	entityType := q.EntityType
	if entityType == EntityUnspecified {
		entityType = ExtractEntityType(q)
	}
	if entityType == EntityUnspecified {
		return nil, &TranslateError{Message: "entity type is required for GROUP BY", Pos: 0}
	}

	tc := newTranslateContext(db, entityType, q, opts)
	result := db.Table(tc.tableName)

	if q.Where != nil {
		var err error
		result, err = tc.translateNode(result, q.Where)
		if err != nil {
			return nil, err
		}
	}
	if opts.ScopeGroupID > 0 {
		result = applyScope(result, entityType, opts)
	}
	return tc.buildAggregatedGroupByDB(result, q)
}

// translateAggregatedGroupBy builds SELECT ... GROUP BY ... and executes.
func (tc *translateContext) translateAggregatedGroupBy(db *gorm.DB, q *Query) (*GroupByResult, error) {
	built, err := tc.buildAggregatedGroupByDB(db, q)
	if err != nil {
		return nil, err
	}

	var rows []map[string]any
	if err := built.Find(&rows).Error; err != nil {
		return nil, err
	}

	return &GroupByResult{
		Mode: "aggregated",
		Rows: rows,
	}, nil
}

// buildAggregatedGroupByDB composes the aggregated SELECT/GROUP BY/HAVING/ORDER
// BY/LIMIT onto db and returns it without executing.
func (tc *translateContext) buildAggregatedGroupByDB(db *gorm.DB, q *Query) (*gorm.DB, error) {
	// Add JOINs for relation fields (tags, owner, groups) if used in GROUP BY.
	// BIN and <relation>.count keys are expressions over the entity row, not
	// joins, and are routed out first.
	var relationExprs map[string]groupByRelExpr
	db, relationExprs = tc.groupByRelationJoins(db, joinKeys(q.GroupBy.Fields))

	var selectCols []string
	var selectVars []any
	var groupCols []string
	var groupRaw []bool // the group term is a select-list ordinal, which GORM must not quote

	// Build SELECT and GROUP BY column lists
	for _, f := range q.GroupBy.Fields {
		// BIN and .count keys group by select-list ordinal: PostgreSQL refuses
		// to group by a correlated subquery it would have to repeat.
		expr, ok, err := tc.statKeyExpr(f)
		if err != nil {
			return nil, err
		}
		if ok {
			selectCols = append(selectCols, expr+` AS "`+GroupKeyAlias(f)+`"`)
			groupCols = append(groupCols, strconv.Itoa(len(selectCols)))
			groupRaw = append(groupRaw, true)
			continue
		}
		fieldName := f.Name()
		// Check if this field has a relation-based expression
		if rel, ok := relationExprs[fieldName]; ok {
			if rel.selectExpr != rel.groupExpr {
				// PostgreSQL requires non-grouped columns to be aggregated.
				// Since we group by a unique ID/FK, MAX(name) returns the one name.
				selectCols = append(selectCols, "MAX("+rel.selectExpr+`) AS "`+fieldName+`"`)
			} else {
				selectCols = append(selectCols, rel.selectExpr+` AS "`+fieldName+`"`)
			}
			groupCols = append(groupCols, rel.groupExpr)
		} else {
			selectExpr, groupExpr, err := tc.groupByFieldExprs(fieldName, f.Pos())
			if err != nil {
				return nil, err
			}
			selectCols = append(selectCols, selectExpr+` AS "`+fieldName+`"`)
			groupCols = append(groupCols, groupExpr)
		}
		groupRaw = append(groupRaw, false)
	}

	// Build aggregate SELECT expressions
	for _, agg := range q.GroupBy.Aggregates {
		selectExpr, vars, alias, err := tc.aggregateSQL(q, agg)
		if err != nil {
			return nil, err
		}
		selectCols = append(selectCols, selectExpr+` AS "`+alias+`"`)
		selectVars = append(selectVars, vars...)
	}

	if len(selectVars) > 0 {
		// A PERCENT denominator or a COUNT_IF id subquery is bound through the
		// placeholder GORM renders as a subquery. No other select fragment
		// contains a ?: field names pass the identifier validator.
		if got := strings.Count(strings.Join(selectCols, ", "), "?"); got != len(selectVars) {
			return nil, &TranslateError{Message: fmt.Sprintf("internal error: %d placeholders for %d bound subqueries", got, len(selectVars)), Pos: 0}
		}
		db = db.Select(strings.Join(selectCols, ", "), selectVars...)
	} else {
		db = db.Select(strings.Join(selectCols, ", "))
	}

	for i, gc := range groupCols {
		if groupRaw[i] {
			db = ordinalGroupBy(db, gc)
		} else {
			db = db.Group(gc)
		}
	}

	// Apply HAVING — the aggregate expression is repeated rather than
	// referencing the SELECT alias (PostgreSQL does not permit SELECT aliases
	// in HAVING).
	if q.GroupBy.Having != nil {
		havingSQL, havingVals, err := tc.buildHavingClause(q, q.GroupBy.Having)
		if err != nil {
			return nil, err
		}
		db = db.Having(havingSQL, havingVals...)
	}
	db = tc.addTextJoins(db)

	// Build alias resolution map: any original field name → surviving SELECT alias.
	// After deduplication, "group" and "groups" both resolve to whichever survived
	// (e.g., "groups"). ORDER BY must use the surviving alias, not the original name.
	aliasMap := tc.buildGroupByAliasMap(q)

	// ORDER BY. The new key kinds (BIN, .count) and the new aggregates sort
	// NULLs last, explicitly, so both dialects agree on them; existing keys and
	// aggregates keep each database's own NULL placement.
	nullsLast := statisticsNullsLastKeys(q)
	for _, ob := range q.OrderBy {
		obName := ob.Field.Name()
		resolved, ok := aliasMap[obName]
		if !ok {
			// ORDER BY here names an output column. A quoted name that is not
			// one would resolve (SQLite) to a column of the table, ordering
			// by data the query never selected, e.g. share_token (#167).
			return nil, unknownFieldError(obName, ob.Field.Pos())
		}
		obName = resolved
		direction := "ASC"
		if !ob.Ascending {
			direction = "DESC"
		}
		term := `"` + obName + `" ` + direction
		if nullsLast[obName] {
			term += " NULLS LAST"
		}
		db = db.Order(term)
	}
	// A first key that is a BIN without an ORDER BY sorts by its bins, so the
	// default LIMIT keeps the lowest bins rather than an arbitrary subset.
	if len(q.OrderBy) == 0 && len(q.GroupBy.Fields) > 0 && q.GroupBy.Fields[0].Bin != nil {
		db = db.Order(`"` + GroupKeyAlias(q.GroupBy.Fields[0]) + `" ASC NULLS LAST`)
	}

	// LIMIT / OFFSET. A summary has at most one row, so it takes LIMIT/OFFSET
	// only from the query text (SummaryLimit/SummaryOffset), never from the
	// request pagination other code writes into q.Limit/q.Offset.
	limit, offset := q.Limit, q.Offset
	if q.IsSummary() {
		limit, offset = -1, -1
		if q.GroupBy.SummaryLimit != nil {
			limit = *q.GroupBy.SummaryLimit
		}
		if q.GroupBy.SummaryOffset != nil {
			offset = *q.GroupBy.SummaryOffset
		}
	}
	if limit >= 0 {
		db = db.Limit(limit)
	}
	if offset >= 0 {
		db = db.Offset(offset)
	}

	return db, nil
}

// statisticsNullsLastKeys names the output keys whose ORDER BY carries an
// explicit NULLS LAST: BIN keys, .count keys and the aggregates that did not
// exist before statistics. These are new, so nothing depends on their NULL
// placement and both dialects can be made identical; changing an existing key
// would reorder the results of saved queries.
func statisticsNullsLastKeys(q *Query) map[string]bool {
	keys := map[string]bool{}
	for _, f := range q.GroupBy.Fields {
		if f.Bin != nil || isCountPseudo(f) {
			keys[GroupKeyAlias(f)] = true
		}
	}
	for _, agg := range q.GroupBy.Aggregates {
		if !isLegacyAggregate(agg) || (agg.Field != nil && isCountPseudo(agg.Field)) {
			keys[AggregateAlias(agg)] = true
		}
	}
	return keys
}

// SummaryTextLimit returns the LIMIT written in a summary's own text, or 0 when
// the query is not a summary or states none. It is the read side of
// GroupByClause.SummaryLimit for code outside this package (the applied_limit a
// result reports), so that field is read only here and in the fingerprint.
func SummaryTextLimit(q *Query) int {
	if q.IsSummary() && q.GroupBy.SummaryLimit != nil {
		return *q.GroupBy.SummaryLimit
	}
	return 0
}

// buildGroupByAliasMap creates a mapping from all original GROUP BY field names
// (including dropped aliases) to the surviving SELECT alias name. This ensures
// ORDER BY on a dropped alias (e.g., "group" when "groups" survived) resolves
// to the correct SQL alias.
func (tc *translateContext) buildGroupByAliasMap(q *Query) map[string]string {
	if q.GroupBy == nil {
		return nil
	}

	// Build canonical column → surviving field name
	canonToSurvivor := make(map[string]string)
	for _, f := range q.GroupBy.Fields {
		if f.Bin != nil {
			continue
		}
		col := f.Name()
		if len(f.Parts) == 1 {
			if fd, ok := LookupField(tc.entityType, f.Parts[0].Value); ok {
				col = fd.Column
			}
		}
		canonToSurvivor[col] = f.Name()
	}

	// Map every original name to the surviving alias
	aliasMap := make(map[string]string)
	for name := range q.GroupBy.AllFieldNames {
		col := name
		if fd, ok := LookupField(tc.entityType, name); ok {
			col = fd.Column
		}
		if survivor, ok := canonToSurvivor[col]; ok {
			aliasMap[name] = survivor
		}
	}
	// BIN and .count keys are named by GroupKeyAlias
	for _, f := range q.GroupBy.Fields {
		if f.Bin != nil || isCountPseudo(f) {
			aliasMap[GroupKeyAlias(f)] = GroupKeyAlias(f)
		}
	}
	// Also map aggregate output keys to themselves
	for _, agg := range q.GroupBy.Aggregates {
		key := AggregateAlias(agg)
		aliasMap[key] = key
	}
	return aliasMap
}

// groupByFieldExprs returns the SELECT expression and GROUP BY expression for a field.
func (tc *translateContext) groupByFieldExprs(fieldName string, pos int) (string, string, error) {
	// Meta fields
	if strings.HasPrefix(fieldName, "meta.") {
		segments := metaSubpathSegments(fieldName)
		expr := tc.metaJsonExpr(segments)
		return expr, expr, nil
	}

	// Date bucket pseudo-fields: created.month, updated.week, etc.
	if expr, ok := tc.dateBucketFieldExpr(fieldName); ok {
		return expr, expr, nil
	}

	if expr, ok := tc.sharedPresenceExpr(fieldName); ok {
		return expr, expr, nil
	}

	fd, ok := LookupField(tc.entityType, fieldName)
	if !ok {
		// Never pass an unknown name through as a column (share_token, #167).
		return "", "", unknownFieldError(fieldName, pos)
	}

	col := tc.qualifiedColumn(fd.Column)
	return col, col, nil
}

// sharedPresenceExpr returns the expression that stands in for the note-only
// `shared` field wherever a field becomes a SELECT, GROUP BY or ORDER BY
// expression. share_token is a bearer credential (#107): a GROUP BY key comes
// back as a plain row value, out of reach of the Note model's json:"-", so the
// raw column must never be selected. 1 when the note is shared, 0 otherwise,
// on both dialects; the presence test matches translateComparisonExpr's.
func (tc *translateContext) sharedPresenceExpr(fieldName string) (string, bool) {
	if !tc.isSharedField(fieldName) {
		return "", false
	}
	return tc.qualifiedColumn(shareTokenColumn), true
}

// dateBucketFieldExpr returns the bucket expression for a dotted field name
// like "created.month" if it is a valid date bucket pseudo-field.
func (tc *translateContext) dateBucketFieldExpr(fieldName string) (string, bool) {
	base, suffix, found := strings.Cut(fieldName, ".")
	if !found || !dateBucketSuffixes[suffix] {
		return "", false
	}
	fd, ok := LookupField(tc.entityType, base)
	if !ok || fd.Type != FieldDateTime {
		return "", false
	}
	return tc.dateBucketExpr(fd.Column, suffix), true
}

// dateBucketExpr builds the per-dialect date bucket expression. Labels are
// strings whose lexicographic order equals chronological order. Week buckets
// resolve to the Monday on or before the timestamp on both dialects. Buckets
// are UTC on both dialects.
func (tc *translateContext) dateBucketExpr(column string, suffix string) string {
	col := tc.qualifiedColumn(column)
	if tc.isPostgres() {
		// Every datetime column is a timestamptz, so AT TIME ZONE 'UTC' turns the
		// instant into UTC wall time. Without it to_char and date_trunc use the
		// session zone, while SQLite's strftime and date always bucket in UTC.
		utc := col + " AT TIME ZONE 'UTC'"
		switch suffix {
		case "day":
			return "to_char(" + utc + ", 'YYYY-MM-DD')"
		case "week":
			return "to_char(date_trunc('week', " + utc + "), 'YYYY-MM-DD')"
		case "month":
			return "to_char(" + utc + ", 'YYYY-MM')"
		case "year":
			return "to_char(" + utc + ", 'YYYY')"
		}
	}
	switch suffix {
	case "day":
		return "strftime('%Y-%m-%d', " + col + ")"
	case "week":
		// Back up six days, then advance to the next Monday — resolves to the
		// Monday on or before col, matching Postgres date_trunc('week', ...).
		return "date(" + col + ", '-6 days', 'weekday 1')"
	case "month":
		return "strftime('%Y-%m', " + col + ")"
	case "year":
		return "strftime('%Y', " + col + ")"
	}
	return col
}

// groupByRelExpr holds separate SELECT and GROUP BY expressions for a relation field.
// For tags, both are the same (tag name). For owner/groups, we GROUP BY the ID (unique)
// but SELECT the name (display), avoiding merges of distinct entities with the same name.
type groupByRelExpr struct {
	selectExpr string // what to show (e.g., _gb_owner.name)
	groupExpr  string // what to group by (e.g., _gb_owner.id)
}

// groupByRelationJoins modifies the db query to add JOINs for relation fields
// used in GROUP BY. Returns the db and a map of fieldName -> select/group expressions.
func (tc *translateContext) groupByRelationJoins(db *gorm.DB, fields []*FieldExpr) (*gorm.DB, map[string]groupByRelExpr) {
	exprMap := make(map[string]groupByRelExpr)
	for i, f := range fields {
		fieldName := f.Name()

		// Handle traversal paths: owner.name, owner.parent.name, parent.name, children.name, etc.
		if len(f.Parts) >= 2 {
			root := f.Parts[0].Value
			if traversalFieldNames[root] {
				var expr string
				db, expr = tc.groupByTraversalJoins(db, f, i)
				// Traversal leaves are scalar columns or meta extracts —
				// the expression is the same for SELECT and GROUP BY.
				exprMap[fieldName] = groupByRelExpr{selectExpr: expr, groupExpr: expr}
				continue
			}
		}

		fd, ok := LookupField(tc.entityType, fieldName)
		if !ok || fd.Type != FieldRelation {
			continue
		}

		switch fd.Column {
		case "tags":
			rel, _ := lookupJunction(tc.entityType, "tags")
			db = db.Joins(fmt.Sprintf("LEFT JOIN %s _gb_jt ON _gb_jt.%s = %s.id", rel.junctionTable, rel.entityCol, tc.tableName))
			db = db.Joins("LEFT JOIN tags _gb_t ON _gb_t.id = _gb_jt.tag_id")
			// Tags have unique names, so grouping by name is safe and produces
			// better output than opaque IDs.
			exprMap[fieldName] = groupByRelExpr{selectExpr: "_gb_t.name", groupExpr: "_gb_t.name"}

		case "owner_id":
			db = db.Joins(fmt.Sprintf("LEFT JOIN %s _gb_owner ON _gb_owner.id = %s.owner_id", tc.visibleTable("groups"), tc.tableName))
			// Group by the joined group's ID (unique per group) and display its name.
			// Group names are NOT unique, so grouping by name would merge distinct groups.
			// A group the caller cannot see joins nothing and falls in the NULL bucket.
			exprMap[fieldName] = groupByRelExpr{selectExpr: "_gb_owner.name", groupExpr: "_gb_owner.id"}

		case "groups":
			rel, _ := lookupJunction(tc.entityType, "groups")
			// A junction row to a group the caller cannot see is left out before
			// it joins, or it would add a row of its own to the NULL bucket.
			db = db.Joins(fmt.Sprintf("LEFT JOIN %s _gb_grp_jt ON _gb_grp_jt.%s = %s.id%s", rel.junctionTable, rel.entityCol, tc.tableName, tc.visibleRelated("_gb_grp_jt.group_id", "groups")))
			db = db.Joins(fmt.Sprintf("LEFT JOIN %s _gb_g ON _gb_g.id = _gb_grp_jt.group_id", tc.visibleTable("groups")))
			// Group by the joined group's ID (unique per group) and display name.
			exprMap[fieldName] = groupByRelExpr{selectExpr: "_gb_g.name", groupExpr: "_gb_g.id"}

		case "notes", "resources":
			rel, ok := lookupJunction(tc.entityType, fd.Column)
			if !ok {
				continue
			}
			jtAlias := "_gb_" + fd.Column + "_jt"
			relAlias := "_gb_" + fd.Column
			db = db.Joins(fmt.Sprintf("LEFT JOIN %s %s ON %s.%s = %s.id%s", rel.junctionTable, jtAlias, jtAlias, rel.entityCol, tc.tableName, tc.visibleRelated(jtAlias+"."+rel.relatedCol, rel.relatedTable)))
			db = db.Joins(fmt.Sprintf("LEFT JOIN %s %s ON %s.id = %s.%s", tc.visibleTable(rel.relatedTable), relAlias, relAlias, jtAlias, rel.relatedCol))
			// Names are not unique — group by the joined row's ID (identity) and display name.
			exprMap[fieldName] = groupByRelExpr{selectExpr: relAlias + ".name", groupExpr: relAlias + ".id"}

		case "parent_id":
			// parent on groups — logical Column is "parent_id", actual DB column is owner_id
			db = db.Joins(fmt.Sprintf("LEFT JOIN %s _gb_parent ON _gb_parent.id = %s.owner_id", tc.visibleTable("groups"), tc.tableName))
			exprMap[fieldName] = groupByRelExpr{selectExpr: "_gb_parent.name", groupExpr: "_gb_parent.id"}

		case "children":
			// children on groups — reverse FK: child.owner_id = parent.id
			db = db.Joins(fmt.Sprintf("LEFT JOIN %s _gb_child ON _gb_child.owner_id = %s.id", tc.visibleTable("groups"), tc.tableName))
			exprMap[fieldName] = groupByRelExpr{selectExpr: "_gb_child.name", groupExpr: "_gb_child.id"}

		case "own_resources", "own_notes":
			// reverse FK, like children: the row's owner_id names the group
			alias := "_gb_" + fd.Column
			db = db.Joins(fmt.Sprintf("LEFT JOIN %s %s ON %s.owner_id = %s.id", tc.visibleTable(ownedTables[fd.Column]), alias, alias, tc.tableName))
			exprMap[fieldName] = groupByRelExpr{selectExpr: alias + ".name", groupExpr: alias + ".id"}
		}
	}
	return db, exprMap
}

// groupByTraversalJoins builds LEFT JOIN chains for traversal paths in GROUP BY.
// For example, "owner.name" joins groups via owner_id; "owner.parent.name" chains
// two joins. Returns the modified db and the SQL expression for the leaf column.
func (tc *translateContext) groupByTraversalJoins(db *gorm.DB, f *FieldExpr, fieldIdx int) (*gorm.DB, string) {
	parts := f.Parts
	leaf := parts[len(parts)-1].Value

	// Handle meta subpath leaf: owner.meta.a.b, owner.parent.meta.x.y.z
	for i := 1; i < len(parts); i++ {
		if parts[i].Value == "meta" {
			segments := make([]string, 0, len(parts)-i-1)
			for j := i + 1; j < len(parts); j++ {
				segments = append(segments, parts[j].Value)
			}
			lastAlias := tc.groupByBuildChainJoins(&db, parts[:i], fieldIdx)
			return db, tc.metaJsonExprOn(lastAlias, segments)
		}
	}

	// Resolve the leaf field on the group entity (all traversals resolve to groups)
	leafFd, ok := LookupField(EntityGroup, leaf)
	if !ok && IsCommonField(leaf) {
		leafFd, _ = LookupField(EntityGroup, leaf)
	}

	// Handle leaf = "tags" (junction table on the final group)
	if ok && leafFd.Type == FieldRelation && leafFd.Column == "tags" {
		lastAlias := tc.groupByBuildChainJoins(&db, parts[:len(parts)-1], fieldIdx)
		tagAlias := fmt.Sprintf("_gbt_%d", fieldIdx)
		jtAlias := fmt.Sprintf("_gbjt_%d", fieldIdx)
		db = db.Joins(fmt.Sprintf("LEFT JOIN group_tags %s ON %s.group_id = %s.id", jtAlias, jtAlias, lastAlias))
		db = db.Joins(fmt.Sprintf("LEFT JOIN tags %s ON %s.id = %s.tag_id", tagAlias, tagAlias, jtAlias))
		return db, tagAlias + ".name"
	}

	// Scalar leaf: build chain JOINs then reference leaf column on last alias
	lastAlias := tc.groupByBuildChainJoins(&db, parts[:len(parts)-1], fieldIdx)
	return db, lastAlias + "." + leafFd.Column
}

// groupByBuildChainJoins adds LEFT JOINs for each step in a traversal chain.
// steps are the traversal tokens (e.g., [owner], [owner, parent]).
// Returns the alias of the last joined table.
func (tc *translateContext) groupByBuildChainJoins(db **gorm.DB, steps []Token, fieldIdx int) string {
	prevRef := tc.tableName
	var lastAlias string

	for i, step := range steps {
		alias := fmt.Sprintf("_gbr_%d_%d", fieldIdx, i)
		fieldName := step.Value

		if fieldName == "children" {
			// Reverse FK: children's owner_id points to parent's id
			*db = (*db).Joins(fmt.Sprintf("LEFT JOIN %s %s ON %s.owner_id = %s.id", tc.visibleTable("groups"), alias, alias, prevRef))
		} else {
			// Forward FK (owner/parent): source.owner_id = target.id
			*db = (*db).Joins(fmt.Sprintf("LEFT JOIN %s %s ON %s.id = %s.owner_id", tc.visibleTable("groups"), alias, alias, prevRef))
		}

		prevRef = alias
		lastAlias = alias
	}

	return lastAlias
}

// buildHavingClause renders a HAVING expression tree into one SQL string plus
// its bound values. Leaves render via aggregateExpr (dropping the alias).
func (tc *translateContext) buildHavingClause(q *Query, node Node) (string, []interface{}, error) {
	switch n := node.(type) {
	case *BinaryExpr:
		leftSQL, leftVals, err := tc.buildHavingClause(q, n.Left)
		if err != nil {
			return "", nil, err
		}
		rightSQL, rightVals, err := tc.buildHavingClause(q, n.Right)
		if err != nil {
			return "", nil, err
		}
		// Parenthesize nested boolean expressions to preserve the parsed structure.
		if _, ok := n.Left.(*BinaryExpr); ok {
			leftSQL = "(" + leftSQL + ")"
		}
		if _, ok := n.Right.(*BinaryExpr); ok {
			rightSQL = "(" + rightSQL + ")"
		}
		op := "AND"
		if n.Operator.Type == TokenOr {
			op = "OR"
		}
		return leftSQL + " " + op + " " + rightSQL, append(leftVals, rightVals...), nil

	case *NotExpr:
		innerSQL, innerVals, err := tc.buildHavingClause(q, n.Expr)
		if err != nil {
			return "", nil, err
		}
		return "NOT (" + innerSQL + ")", innerVals, nil

	case *HavingComparison:
		expr, vars, _, err := tc.aggregateSQL(q, n.Agg)
		if err != nil {
			return "", nil, err
		}
		val, err := tc.resolveHavingValue(n)
		if err != nil {
			return "", nil, err
		}
		if isNumericValue(val) && isMetaExtreme(n.Agg) {
			// MIN and MAX of a meta key are text on PostgreSQL, and text sorts
			// after every number on SQLite. A number is compared with the
			// smallest or largest number.
			expr = fmt.Sprintf("%s(%s)", n.Agg.Name, tc.numericMetaExpr(metaSubpathSegments(n.Agg.Field.Name())))
		}
		if isDateOperand(val) {
			// Only MIN and MAX take a date, and they bind nothing themselves.
			clause, vals := tc.dateClause(expr, n.Operator, val)
			return clause, vals, nil
		}
		operand := " ?"
		if _, fraction := val.(float64); fraction && tc.isPostgres() {
			// Beside a count or another integer, PostgreSQL would bind 2.5 as 2.
			operand = " CAST(? AS double precision)"
		}
		return expr + " " + tc.sqlOperator(n.Operator) + operand, append(vars, val), nil

	default:
		return "", nil, &TranslateError{
			Message: fmt.Sprintf("unsupported HAVING node type %T", node),
			Pos:     node.Pos(),
		}
	}
}

func isMetaExtreme(agg AggregateFunc) bool {
	return (agg.Name == "MIN" || agg.Name == "MAX") && agg.Field != nil && strings.HasPrefix(agg.Field.Name(), "meta.")
}

// resolveHavingValue resolves a HAVING comparison value using the aggregate
// field's definition, so size units convert to bytes for fileSize and date
// values resolve through the relative-date/function resolvers.
func (tc *translateContext) resolveHavingValue(hc *HavingComparison) (interface{}, error) {
	fd := FieldDef{Type: FieldNumber}
	// A count is a number whatever it counts.
	if hc.Agg.Field != nil && hc.Agg.Name != "COUNT" && hc.Agg.Name != "PERCENT" {
		if f, ok := LookupField(tc.entityType, hc.Agg.Field.Name()); ok {
			fd = f
		}
	}
	return tc.resolveDateValue(hc.Value, hc.Operator, fd)
}

// resolveAggregateColumn converts a field name to its SQL column expression.
// numericCast controls whether meta fields are cast to numeric on PostgreSQL.
// SUM/AVG require numeric (non-numeric → NULL). MIN/MAX use text extraction
// to include all values including non-numeric strings.
func (tc *translateContext) resolveAggregateColumn(fieldName string, numericCast bool) string {
	if strings.HasPrefix(fieldName, "meta.") {
		segments := metaSubpathSegments(fieldName)
		if numericCast {
			return tc.numericMetaExpr(segments)
		}
		return tc.metaJsonExpr(segments)
	}

	fd, ok := LookupField(tc.entityType, fieldName)
	if !ok {
		// aggregateSQL rejects unknown fields before getting here
		// (checkKnownField); never fall back to the raw name as a column.
		return "NULL"
	}
	return tc.qualifiedColumn(fd.Column)
}

// unknownFieldError is the translator's refusal of a field name that is not an
// MRQL field of the entity. The validator rejects these first; the translator
// repeats the refusal so a caller that skips Validate cannot reach a database
// column (share_token, #167) that the field table deliberately hides.
func unknownFieldError(name string, pos int) error {
	return &TranslateError{Message: fmt.Sprintf("unknown field %q", name), Pos: pos}
}

// checkKnownField returns an unknownFieldError unless f names something the
// translator can express: a meta key, a <relation>.count, a date bucket, or a
// field of the entity.
func (tc *translateContext) checkKnownField(f *FieldExpr) error {
	name := f.Name()
	if strings.HasPrefix(name, "meta.") {
		return nil
	}
	if isCountPseudo(f) {
		if _, ok := tc.relationCountExpr(f.Parts[0].Value); ok {
			return nil
		}
		return unknownFieldError(name, f.Pos())
	}
	if _, ok := tc.dateBucketFieldExpr(name); ok {
		return nil
	}
	if _, ok := LookupField(tc.entityType, name); ok {
		return nil
	}
	return unknownFieldError(name, f.Pos())
}
