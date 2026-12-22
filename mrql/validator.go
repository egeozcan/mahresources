package mrql

import (
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
)

// ValidationError is returned when semantic validation of a Query fails.
type ValidationError struct {
	Message string
	Pos     int
	Length  int
}

func (e *ValidationError) Error() string {
	return fmt.Sprintf("validation error at position %d: %s", e.Pos, e.Message)
}

// traversalRoots maps field names that can start a traversal chain to the entity
// types on which they are valid roots. "parent" and "children" are group-only;
// "owner" is valid on resources and notes.
var traversalRoots = map[string][]EntityType{
	"parent":   {EntityGroup},
	"children": {EntityGroup},
	"owner":    {EntityResource, EntityNote},
}

// traversalIntermediates are field names allowed in the middle of a traversal chain.
// Only parent and children can appear as intermediate steps — owner cannot because
// it references a group from a non-group entity and doesn't chain.
var traversalIntermediates = map[string]bool{
	"parent":   true,
	"children": true,
}

// countableRelation returns the FieldDef for fieldName if it is a relation on
// entityType that supports the .count pseudo-field: junction-backed relations
// (tags, groups/group, notes, resources) plus children, ownResources and
// ownNotes on group.
func countableRelation(entityType EntityType, fieldName string) (FieldDef, bool) {
	fd, ok := LookupField(entityType, fieldName)
	if !ok || fd.Type != FieldRelation {
		return FieldDef{}, false
	}
	if _, isJunction := lookupJunction(entityType, fd.Column); isJunction {
		return fd, true
	}
	if fd.Column == "children" || ownedTables[fd.Column] != "" {
		return fd, true
	}
	return FieldDef{}, false
}

// isCountField returns true if f is a valid <relation>.count pseudo-field for
// the given entity type.
func isCountField(f *FieldExpr, entityType EntityType) bool {
	if len(f.Parts) != 2 || f.Parts[1].Value != "count" {
		return false
	}
	_, ok := countableRelation(entityType, f.Parts[0].Value)
	return ok
}

// dateBucketSuffixes are the valid GROUP BY bucket suffixes on datetime fields.
var dateBucketSuffixes = map[string]bool{
	"day": true, "week": true, "month": true, "year": true,
}

// isDateBucketField returns true if f is a <datetime>.<bucket> pseudo-field
// (e.g. created.month) for the given entity type.
func isDateBucketField(f *FieldExpr, entityType EntityType) bool {
	if len(f.Parts) != 2 || !dateBucketSuffixes[f.Parts[1].Value] {
		return false
	}
	fd, ok := LookupField(entityType, f.Parts[0].Value)
	return ok && fd.Type == FieldDateTime
}

// dateBucketWhereError is the error for date bucket pseudo-fields used outside
// GROUP BY. A comparison with the period itself does what was meant.
func dateBucketWhereError(f *FieldExpr) *ValidationError {
	period := map[string]string{"day": `"2026-07-14"`, "week": "THIS_WEEK()", "month": `"2026-07"`, "year": `"2026"`}[f.Parts[1].Value]
	return &ValidationError{
		Message: fmt.Sprintf("date bucket fields are only valid in GROUP BY; in a filter use %s = %s", f.Parts[0].Value, period),
		Pos:     f.Pos(),
		Length:  len(f.Name()),
	}
}

// countOperatorError builds the standard error for unsupported operations on
// a count pseudo-field.
func countOperatorError(f *FieldExpr) *ValidationError {
	return &ValidationError{
		Message: fmt.Sprintf("%s only supports comparison operators (=, !=, >, >=, <, <=)", f.Name()),
		Pos:     f.Pos(),
		Length:  len(f.Name()),
	}
}

// isTraversalRoot returns true if fieldName is a valid traversal root for the
// given entity type.
func isTraversalRoot(fieldName string, entityType EntityType) bool {
	allowedTypes, ok := traversalRoots[fieldName]
	if !ok {
		return false
	}
	for _, et := range allowedTypes {
		if et == entityType {
			return true
		}
	}
	return false
}

// rejectFilterConstructs walks a filter-bar expression rejecting the two
// constructs ParseFilter forbids beyond the clause keywords the parser already
// catches: the `type` pseudo-field (implied by the page) and `$name` parameter
// placeholders (bar queries must be self-contained). Positions match the input.
func rejectFilterConstructs(node Node) error {
	switch n := node.(type) {
	case *BinaryExpr:
		if err := rejectFilterConstructs(n.Left); err != nil {
			return err
		}
		return rejectFilterConstructs(n.Right)
	case *NotExpr:
		return rejectFilterConstructs(n.Expr)
	case *ComparisonExpr:
		if isTypeField(n.Field) {
			return filterTypeFieldError(n.Field)
		}
		return rejectParamValue(n.Value)
	case *InExpr:
		if isTypeField(n.Field) {
			return filterTypeFieldError(n.Field)
		}
		for _, v := range n.Values {
			if err := rejectParamValue(v); err != nil {
				return err
			}
		}
	case *IsExpr:
		if isTypeField(n.Field) {
			return filterTypeFieldError(n.Field)
		}
	case *ScopeCondition:
		for _, v := range n.Values {
			if err := rejectParamValue(v); err != nil {
				return err
			}
		}
	}
	return nil
}

// filterTypeFieldError builds the positioned error for using the `type`
// pseudo-field inside a filter-bar expression.
func filterTypeFieldError(f *FieldExpr) *ValidationError {
	return &ValidationError{
		Message: "the type field is implied by the page and cannot be used in a filter expression",
		Pos:     f.Pos(),
		Length:  len(f.Name()),
	}
}

// rejectParamValue rejects a $name parameter placeholder appearing as a value.
func rejectParamValue(value Node) error {
	if pr, ok := value.(*ParamRef); ok {
		if isThisRef(pr.Name) {
			return thisOutsideShortcodeError(pr)
		}
		return &ValidationError{
			Message: fmt.Sprintf("parameter placeholder $%s is not allowed in a filter expression", pr.Name),
			Pos:     pr.Pos(),
			Length:  len(pr.Name) + 1,
		}
	}
	return nil
}

// Validate performs semantic validation of a parsed Query AST.
//
// It proceeds in two passes:
//  1. Extract the entity type from any `type = "resource|note|group"` comparison
//     found in the WHERE clause (if Query.EntityType is unset).
//  2. Walk the WHERE and ORDER BY fields, verifying that each referenced field
//     is valid for the resolved entity type.
//
// Returns *ValidationError on the first invalid field found, or nil if valid.
func Validate(q *Query) error {
	// A shortcode binds $this.<name> before it validates; anywhere else there
	// is no current entity to read.
	if pr := firstThisRef(q); pr != nil {
		return thisOutsideShortcodeError(pr)
	}

	// Determine the effective entity type.
	entityType := q.EntityType
	if entityType == EntityUnspecified && q.Where != nil {
		entityType = extractEntityTypeFromNode(q.Where)
	}

	// Validate WHERE clause fields.
	if q.Where != nil {
		if err := validateNode(q.Where, entityType); err != nil {
			return err
		}
	}

	// Validate ORDER BY fields — must be sortable (scalar or meta, not relation/traversal).
	// In aggregated GROUP BY mode, ORDER BY is validated by validateGroupBy instead.
	isAggregatedGroupBy := q.GroupBy != nil && len(q.GroupBy.Aggregates) > 0
	for _, ob := range q.OrderBy {
		// ORDER BY RANDOM(): no field to validate. Rejected with GROUP BY in
		// both modes (meaningless for aggregate buckets; clashes with the
		// alias-based ORDER BY of aggregated mode).
		if ob.Random {
			if q.GroupBy != nil {
				return &ValidationError{
					Message: "ORDER BY RANDOM() is not supported with GROUP BY",
					Pos:     0,
					Length:  0,
				}
			}
			continue
		}
		// "rank" is the full-text relevance sort key (context-sensitive, like
		// distance). No entity has a real rank column, so it always means the
		// relevance key here; validateRankOrderKey enforces the TEXT ~ predicate
		// and rejects GROUP BY with a specific message (checked before the
		// aggregated-mode ORDER BY path so the message is stable in both modes).
		if len(ob.Field.Parts) == 1 && strings.EqualFold(ob.Field.Parts[0].Value, "rank") {
			if err := validateRankOrderKey(q, entityType, ob.Field); err != nil {
				return err
			}
			continue
		}
		if !isAggregatedGroupBy {
			// "distance" is the SIMILAR TO sort key, not a real column.
			if len(ob.Field.Parts) == 1 && ob.Field.Parts[0].Value == "distance" {
				if err := validateDistanceOrderKey(q, entityType, ob.Field); err != nil {
					return err
				}
				continue
			}
			// In bucketed GROUP BY mode, a date bucket key that is also a
			// GROUP BY field is a valid sort key (constant within each bucket,
			// used to order the bucket keys).
			if q.GroupBy != nil && isDateBucketField(ob.Field, entityType) && groupByHasField(q.GroupBy, ob.Field.Name()) {
				continue
			}
			if err := validateFieldExpr(ob.Field, entityType); err != nil {
				return err
			}
			if err := validateSortable(ob.Field, entityType); err != nil {
				return err
			}
		}
	}

	// Validate GROUP BY clause
	if q.GroupBy != nil {
		if err := validateGroupBy(q.GroupBy, entityType, q.OrderBy); err != nil {
			return err
		}
	}

	return nil
}

// validateDistanceOrderKey validates ORDER BY distance: resource entity only,
// no GROUP BY, and exactly one SIMILAR TO predicate in the WHERE clause (its
// target defines the distance).
func validateDistanceOrderKey(q *Query, entityType EntityType, f *FieldExpr) error {
	if entityType != EntityResource {
		return &ValidationError{
			Message: "ORDER BY distance requires type = \"resource\" with a SIMILAR TO predicate",
			Pos:     f.Pos(),
			Length:  len("distance"),
		}
	}
	if q.GroupBy != nil {
		return &ValidationError{
			Message: "ORDER BY distance is not supported with GROUP BY",
			Pos:     f.Pos(),
			Length:  len("distance"),
		}
	}
	switch len(collectSimilarToExprs(q.Where)) {
	case 0:
		return &ValidationError{
			Message: "ORDER BY distance requires a SIMILAR TO predicate in the query",
			Pos:     f.Pos(),
			Length:  len("distance"),
		}
	case 1:
		return nil
	default:
		return &ValidationError{
			Message: "ORDER BY distance is ambiguous with multiple SIMILAR TO predicates; use exactly one",
			Pos:     f.Pos(),
			Length:  len("distance"),
		}
	}
}

// validateRankOrderKey validates ORDER BY RANK: a determined single entity type,
// no GROUP BY, and exactly one TEXT ~ predicate in the WHERE clause (its term
// defines the relevance). Mirrors validateDistanceOrderKey. Cross-entity is
// rejected because bm25/ts_rank scores are not comparable across corpora.
func validateRankOrderKey(q *Query, entityType EntityType, f *FieldExpr) error {
	rankLen := len(f.Name())
	if entityType == EntityUnspecified {
		return &ValidationError{
			Message: "ORDER BY RANK requires a single entity type (add a type = ... filter)",
			Pos:     f.Pos(),
			Length:  rankLen,
		}
	}
	if q.GroupBy != nil {
		return &ValidationError{
			Message: "ORDER BY RANK is not supported with GROUP BY",
			Pos:     f.Pos(),
			Length:  rankLen,
		}
	}
	switch len(collectTextSearchExprs(q.Where)) {
	case 0:
		return &ValidationError{
			Message: "ORDER BY RANK requires a TEXT ~ predicate in the query",
			Pos:     f.Pos(),
			Length:  rankLen,
		}
	case 1:
		return nil
	default:
		return &ValidationError{
			Message: "ORDER BY RANK is ambiguous with multiple TEXT predicates; use exactly one",
			Pos:     f.Pos(),
			Length:  rankLen,
		}
	}
}

// validateRegexTraversalLeaf rejects ~*/!~* on traversal (owner./parent./
// children.) and recursive (ancestors./descendants.) chain leaves that are not
// string-typed. All chains resolve their leaf on the group entity; tags leaves
// and numeric/datetime leaves do not support regex — without this check
// `owner.tags ~* "x"` would silently translate to an equality match on the
// pattern string. Meta subpaths (meta.<key>, owner.meta.<key>) are dynamically
// typed and stay allowed: "meta" anywhere before the leaf marks the rest of the
// chain as a JSON subpath.
func validateRegexTraversalLeaf(n *ComparisonExpr) error {
	parts := n.Field.Parts
	if len(parts) < 2 {
		return nil
	}
	for _, p := range parts[:len(parts)-1] {
		if p.Value == "meta" {
			return nil
		}
	}
	root := parts[0].Value
	if !recursiveRoots[root] {
		if _, ok := traversalRoots[root]; !ok {
			return nil
		}
	}
	leaf := parts[len(parts)-1].Value
	fd, ok := LookupField(EntityGroup, leaf)
	if !ok {
		return nil // unknown leaves are caught by the chain validators
	}
	if fd.Type == FieldRelation || fd.Type == FieldNumber || fd.Type == FieldDateTime {
		return &ValidationError{
			Message: fmt.Sprintf("field %q does not support regex match", n.Field.Name()),
			Pos:     n.Operator.Pos,
			Length:  n.Operator.Length,
		}
	}
	return nil
}

// ExtractEntityType is a public wrapper that extracts the entity type from the
// query's WHERE clause without performing full validation.
func ExtractEntityType(q *Query) EntityType {
	if q.EntityType != EntityUnspecified {
		return q.EntityType
	}
	if q.Where == nil {
		return EntityUnspecified
	}
	return extractEntityTypeFromNode(q.Where)
}

// extractEntityTypeFromNode extracts a single entity type only if a
// `type = "..."` comparison appears in a top-level AND chain (i.e.,
// reachable purely through AND from the root). A type comparison under
// OR or NOT does not constrain the whole query to one entity type —
// those queries run as cross-entity.
func extractEntityTypeFromNode(node Node) EntityType {
	types := collectTopLevelTypes(node)
	if len(types) == 0 {
		return EntityUnspecified
	}
	// All top-level type comparisons must agree
	first := types[0]
	for _, et := range types[1:] {
		if et != first {
			return EntityUnspecified
		}
	}
	return first
}

// collectTopLevelTypes finds `type = "..."` comparisons reachable only through
// AND from the root. It does NOT descend into OR or NOT branches, because a
// type comparison inside those doesn't constrain the entire query.
func collectTopLevelTypes(node Node) []EntityType {
	switch n := node.(type) {
	case *BinaryExpr:
		if n.Operator.Type == TokenAnd {
			// AND: both sides constrain the query
			left := collectTopLevelTypes(n.Left)
			right := collectTopLevelTypes(n.Right)
			return append(left, right...)
		}
		// OR: type comparisons inside OR don't constrain the whole query
		return nil

	case *NotExpr:
		// NOT type = "resource" doesn't mean "only resources"
		return nil

	case *ComparisonExpr:
		if isTypeField(n.Field) && n.Operator.Type == TokenEq {
			if sl, ok := n.Value.(*StringLiteral); ok {
				if et, valid := ValidEntityTypes[strings.ToLower(sl.Value)]; valid {
					return []EntityType{et}
				}
			}
		}
	}
	return nil
}

// isTypeField returns true if the FieldExpr refers to the "type" pseudo-field.
func isTypeField(f *FieldExpr) bool {
	return len(f.Parts) == 1 && f.Parts[0].Value == "type"
}

// validateNode recursively validates all field references within a node.
// It also validates `type = "..."` values for invalid entity type strings.
func validateNode(node Node, entityType EntityType) error {
	if handled, err := validateLinkedNode(node, entityType); handled {
		return err
	}
	switch n := node.(type) {
	case *BinaryExpr:
		// For OR branches under an unspecified entity type, each branch may
		// declare its own type. Validate each against its own extracted type
		// so queries like (type=note AND noteType=1) OR (type=resource AND contentType~"image/*") work.
		leftType := entityType
		rightType := entityType
		if entityType == EntityUnspecified && n.Operator.Type == TokenOr {
			if lt := extractEntityTypeFromNode(n.Left); lt != EntityUnspecified {
				leftType = lt
			}
			if rt := extractEntityTypeFromNode(n.Right); rt != EntityUnspecified {
				rightType = rt
			}
		}
		if err := validateNode(n.Left, leftType); err != nil {
			return err
		}
		return validateNode(n.Right, rightType)

	case *NotExpr:
		// Re-resolve entity type inside NOT — NOT (type = "note" AND noteType = 1)
		// should validate noteType against the note entity type, not the parent's.
		innerType := entityType
		if entityType == EntityUnspecified {
			if it := extractEntityTypeFromNode(n.Expr); it != EntityUnspecified {
				innerType = it
			}
		}
		return validateNode(n.Expr, innerType)

	case *ComparisonExpr:
		if err := validateFieldExpr(n.Field, entityType); err != nil {
			return err
		}
		if isSharedFieldExpr(n.Field, entityType) && !sharedComparisonAllowed(n.Operator, n.Value) {
			return &ValidationError{
				Message: sharedOperatorMessage,
				Pos:     n.Field.Pos(),
				Length:  len(sharedFieldName),
			}
		}
		// Count pseudo-fields: only comparison operators against a non-negative integer.
		if isCountField(n.Field, entityType) {
			switch n.Operator.Type {
			case TokenEq, TokenNeq, TokenGt, TokenGte, TokenLt, TokenLte:
				// supported
			default:
				return countOperatorError(n.Field)
			}
			// Unbound parameter: defer the non-negative-integer check to bind time.
			if _, isParam := n.Value.(*ParamRef); isParam {
				return nil
			}
			nl, ok := n.Value.(*NumberLiteral)
			if !ok || nl.Unit != "" || nl.Value < 0 || nl.Value != float64(int64(nl.Value)) {
				return &ValidationError{
					Message: fmt.Sprintf("%s must be compared to a non-negative integer", n.Field.Name()),
					Pos:     n.Value.Pos(),
					Length:  0,
				}
			}
			return nil
		}
		// Validate type pseudo-field: only = and != with valid entity names allowed
		if isTypeField(n.Field) {
			if n.Operator.Type != TokenEq && n.Operator.Type != TokenNeq {
				return &ValidationError{
					Message: fmt.Sprintf("type field only supports = and != operators, got %q", n.Operator.Value),
					Pos:     n.Operator.Pos,
					Length:  n.Operator.Length,
				}
			}
			sl, ok := n.Value.(*StringLiteral)
			if !ok {
				return &ValidationError{
					Message: "type field requires resource, note, or group",
					Pos:     n.Value.Pos(),
				}
			}
			if _, valid := ValidEntityTypes[strings.ToLower(sl.Value)]; !valid {
				return &ValidationError{
					Message: fmt.Sprintf("invalid entity type value %q: must be one of resource, note, group", sl.Value),
					Pos:     sl.Pos(),
					Length:  len(sl.Value),
				}
			}
		}
		// Validate operators on relation fields: only =, !=, ~, !~ are supported.
		// Only apply to single-part fields — multi-part traversals validate their
		// own leaf field types in validateTraversalChain.
		if !isTypeField(n.Field) && len(n.Field.Parts) == 1 {
			fieldName := n.Field.Parts[0].Value
			fd, ok := LookupField(entityType, fieldName)
			if ok && fd.Type == FieldRelation {
				switch n.Operator.Type {
				case TokenEq, TokenNeq, TokenLike, TokenNotLike:
					// supported
				default:
					return &ValidationError{
						Message: fmt.Sprintf("field %q is a relation and only supports =, !=, ~, !~ operators", fieldName),
						Pos:     n.Operator.Pos,
						Length:  n.Operator.Length,
					}
				}
			}
		}
		// Regex match (~*/!~*): PostgreSQL-only (dialect enforced at translation),
		// requires a string pattern, and is not allowed on numeric/datetime fields
		// or relation fields. Single-part relation fields are already rejected
		// above (regex is not in their allowed set); traversal/recursive leaves
		// are checked here against the group entity so `owner.tags ~* "x"` fails
		// loudly instead of silently equality-matching the pattern string.
		// String fields, meta keys (any subpath), and traversal string leaves
		// are allowed.
		if isRegexOperator(n.Operator) {
			switch withParamText(n.Value, n.Operator, FieldDef{Type: FieldString}).(type) {
			case *StringLiteral, *ParamRef:
				// ok — ParamRef re-checked after BindParams substitutes a literal.
			default:
				return &ValidationError{
					Message: fmt.Sprintf("regex match requires a string pattern for field %q", n.Field.Name()),
					Pos:     n.Value.Pos(),
					Length:  0,
				}
			}
			if !isTypeField(n.Field) && len(n.Field.Parts) == 1 {
				if fd, ok := LookupField(entityType, n.Field.Parts[0].Value); ok {
					if fd.Type == FieldNumber || fd.Type == FieldDateTime {
						return &ValidationError{
							Message: fmt.Sprintf("field %q does not support regex match", n.Field.Parts[0].Value),
							Pos:     n.Operator.Pos,
							Length:  n.Operator.Length,
						}
					}
				}
			}
			if err := validateRegexTraversalLeaf(n); err != nil {
				return err
			}
		}
		if _, named := namedIDField(n.Field, entityType); named && n.Value != nil {
			return validateLookupValue(n.Field, n.Operator, n.Value)
		}
		// Validate value type compatibility with field type
		if !isTypeField(n.Field) && n.Value != nil {
			if err := validateValueType(n.Field, n.Value, entityType); err != nil {
				return err
			}
			if err := validateDateValue(n.Field, n.Operator, n.Value, entityType); err != nil {
				return err
			}
		}
		return nil

	case *InExpr:
		// Reject type IN (...) and traversal IN (...)
		if isTypeField(n.Field) {
			return &ValidationError{
				Message: "type field does not support IN operator; use type = \"...\" or type != \"...\"",
				Pos:     n.Field.Pos(),
				Length:  len(n.Field.Name()),
			}
		}
		// Count pseudo-fields do not support IN.
		if isCountField(n.Field, entityType) {
			return countOperatorError(n.Field)
		}
		// #167: IN would compare the raw share token. The translator refuses it
		// at execution; refuse it here so validate and saved-query creation agree.
		if isSharedFieldExpr(n.Field, entityType) {
			return &ValidationError{
				Message: sharedOperatorMessage,
				Pos:     n.Field.Pos(),
				Length:  len("shared"),
			}
		}
		// Reject traversal IN (multi-part chains like parent.name, owner.tags, etc.)
		if len(n.Field.Parts) >= 2 {
			prefix := n.Field.Parts[0].Value
			if recursiveRoots[prefix] {
				return &ValidationError{
					Message: fmt.Sprintf("%s does not support IN operator; use = or != instead", n.Field.Name()),
					Pos:     n.Field.Pos(),
					Length:  len(n.Field.Name()),
				}
			}
			if _, isRoot := traversalRoots[prefix]; isRoot {
				return &ValidationError{
					Message: fmt.Sprintf("%s does not support IN operator; use = or != instead", n.Field.Name()),
					Pos:     n.Field.Pos(),
					Length:  len(n.Field.Name()),
				}
			}
			if traversalIntermediates[prefix] {
				return &ValidationError{
					Message: fmt.Sprintf("%s does not support IN operator; use = or != instead", n.Field.Name()),
					Pos:     n.Field.Pos(),
					Length:  len(n.Field.Name()),
				}
			}
		}
		// Reject bare parent/children/owner IN — translator only supports tags/groups IN
		if len(n.Field.Parts) == 1 {
			fieldName := n.Field.Parts[0].Value
			if fieldName == "parent" || fieldName == "children" || fieldName == "owner" {
				return &ValidationError{
					Message: fmt.Sprintf("%s does not support IN operator; use %s = \"...\" or %s IS EMPTY instead", fieldName, fieldName, fieldName),
					Pos:     n.Field.Pos(),
					Length:  len(fieldName),
				}
			}
		}
		if err := validateFieldExpr(n.Field, entityType); err != nil {
			return err
		}
		_, named := namedIDField(n.Field, entityType)
		for _, v := range n.Values {
			if named {
				if err := validateLookupValue(n.Field, Token{Type: TokenIn}, v); err != nil {
					return err
				}
			}
			if err := validateDateValue(n.Field, Token{Type: TokenEq}, v, entityType); err != nil {
				return err
			}
		}
		return nil

	case *IsExpr:
		// Count pseudo-fields do not support IS EMPTY / IS NULL.
		if isCountField(n.Field, entityType) {
			return countOperatorError(n.Field)
		}
		// Recursive roots (ancestors/descendants) support neither IS EMPTY nor
		// IS NULL — they are existential predicates over a group set.
		if len(n.Field.Parts) >= 2 && recursiveRoots[n.Field.Parts[0].Value] {
			return &ValidationError{
				Message: fmt.Sprintf("%s does not support IS EMPTY/IS NULL; compare a group field instead (e.g. %s = \"...\")", n.Field.Name(), n.Field.Name()),
				Pos:     n.Field.Pos(),
				Length:  len(n.Field.Name()),
			}
		}
		// Reject traversal IS EMPTY (not translatable as a subfield check),
		// but allow traversal IS NULL / IS NOT NULL (translatable via subquery).
		if len(n.Field.Parts) >= 2 {
			prefix := n.Field.Parts[0].Value
			isRoot := isTraversalRoot(prefix, entityType)
			isIntermediate := traversalIntermediates[prefix]
			if isRoot || isIntermediate {
				if !n.IsNull {
					return &ValidationError{
						Message: fmt.Sprintf("%s does not support IS EMPTY; use the base traversal field IS EMPTY or %s = \"...\" instead", n.Field.Name(), n.Field.Name()),
						Pos:     n.Field.Pos(),
						Length:  len(n.Field.Name()),
					}
				}
				// IS NULL on chains longer than 2 parts is not supported
				if len(n.Field.Parts) > 2 {
					return &ValidationError{
						Message: fmt.Sprintf("%s IS NULL is not supported for multi-level traversals", n.Field.Name()),
						Pos:     n.Field.Pos(),
						Length:  len(n.Field.Name()),
					}
				}
				// IS NULL on junction-table relations (tags) is not supported.
				// FK-based relations (parent, owner, children) are fine — they
				// translate to checking the FK column IS NULL on the joined group.
				if len(n.Field.Parts) == 2 {
					subField := n.Field.Parts[1].Value
					if subField == "tags" {
						return &ValidationError{
							Message: fmt.Sprintf("%s.tags IS NULL is not supported; use %s.tags = \"...\" for tag comparisons", prefix, prefix),
							Pos:     n.Field.Pos(),
							Length:  len(n.Field.Name()),
						}
					}
				}
			}
		}
		// Reject IS NULL on relation fields (tags, groups) — use IS EMPTY instead.
		// parent/children/owner IS NULL are handled by the IS EMPTY path.
		if n.IsNull && len(n.Field.Parts) == 1 {
			fieldName := n.Field.Parts[0].Value
			fd, ok := LookupField(entityType, fieldName)
			if ok && fd.Type == FieldRelation && fieldName != "parent" && fieldName != "children" && fieldName != "owner" {
				return &ValidationError{
					Message: fmt.Sprintf("use \"%s IS EMPTY\" instead of \"%s IS NULL\" for relation fields", fieldName, fieldName),
					Pos:     n.Field.Pos(),
					Length:  len(fieldName),
				}
			}
		}
		// For traversal IS NULL on FK relation leaves (parent, owner, children),
		// skip validateFieldExpr — it would reject them as unsupported leaf fields,
		// but they're valid for IS NULL checks (checking FK column IS NULL).
		if n.IsNull && len(n.Field.Parts) == 2 {
			subField := n.Field.Parts[1].Value
			if subField == "parent" || subField == "owner" || subField == "children" {
				prefix := n.Field.Parts[0].Value
				if isTraversalRoot(prefix, entityType) || traversalIntermediates[prefix] {
					return nil
				}
			}
		}
		return validateFieldExpr(n.Field, entityType)

	case *ScopeCondition:
		return validateScopeCondition(n)

	case *TextSearchExpr:
		// TEXT ~ "..." has no field reference to validate
		return nil

	case *SimilarToExpr:
		// SIMILAR TO reads resource perceptual-hash pairs — resource-only.
		// In type-guarded OR branches the BinaryExpr case above re-derives
		// the entity type per branch, so this sees the branch's type.
		if entityType != EntityResource {
			return &ValidationError{
				Message: "SIMILAR TO requires type = \"resource\" — only resources have perceptual hashes",
				Pos:     n.Pos(),
				Length:  len("SIMILAR TO"),
			}
		}
		if n.TargetID <= 0 {
			return &ValidationError{
				Message: "SIMILAR TO requires a positive resource ID",
				Pos:     n.Pos(),
				Length:  len("SIMILAR TO"),
			}
		}
		if n.Within > MaxSimilarityDistance {
			return &ValidationError{
				Message: fmt.Sprintf("WITHIN %d exceeds the maximum similarity distance %d — pairs are only stored up to distance %d", n.Within, MaxSimilarityDistance, MaxSimilarityDistance),
				Pos:     n.Pos(),
				Length:  len("SIMILAR TO"),
			}
		}
		return nil
	}
	return nil
}

// validateSortable rejects ORDER BY on fields that don't map to scalar columns
// (relation fields like tags/groups, and traversal paths like parent.name).
func validateSortable(f *FieldExpr, entityType EntityType) error {
	// Multi-part fields: allow meta.X, reject all traversal ORDER BY
	if len(f.Parts) >= 2 {
		prefix := f.Parts[0].Value
		if prefix == "meta" {
			// meta.X is sortable
			return nil
		}
		// <relation>.count is sortable (correlated scalar subquery)
		if isCountField(f, entityType) {
			return nil
		}
		// Any traversal field (parent.X, children.X, owner.X, ancestors.X, etc.) is not sortable
		if recursiveRoots[prefix] {
			return &ValidationError{
				Message: fmt.Sprintf("cannot ORDER BY %s: traversal fields are not sortable", f.Name()),
				Pos:     f.Pos(),
				Length:  len(f.Name()),
			}
		}
		if _, isRoot := traversalRoots[prefix]; isRoot {
			return &ValidationError{
				Message: fmt.Sprintf("cannot ORDER BY %s: traversal fields are not sortable", f.Name()),
				Pos:     f.Pos(),
				Length:  len(f.Name()),
			}
		}
		if traversalIntermediates[prefix] {
			return &ValidationError{
				Message: fmt.Sprintf("cannot ORDER BY %s: traversal fields are not sortable", f.Name()),
				Pos:     f.Pos(),
				Length:  len(f.Name()),
			}
		}
		return nil
	}

	name := f.Parts[0].Value
	if name == "type" {
		return &ValidationError{
			Message: "cannot ORDER BY type",
			Pos:     f.Pos(),
			Length:  len(name),
		}
	}

	fd, ok := LookupField(entityType, name)
	if !ok {
		return nil // unknown field already caught by validateFieldExpr
	}
	if fd.Type == FieldRelation {
		msg := fmt.Sprintf("cannot ORDER BY %s: relation fields are not sortable", name)
		if _, countable := countableRelation(entityType, name); countable {
			msg += fmt.Sprintf("; sort by %s.count", name)
		}
		return &ValidationError{
			Message: msg,
			Pos:     f.Pos(),
			Length:  len(name),
		}
	}
	return nil
}

// validateValueType checks that the comparison value is compatible with the field type.
// Number fields reject string values; datetime fields reject plain numbers;
// meta fields and string fields accept anything (meta is dynamically typed).
func validateValueType(field *FieldExpr, value Node, entityType EntityType) error {
	fieldName := field.Parts[0].Value

	// Unbound parameter placeholder: accepted against any field type here; the
	// concrete value's type is re-checked after BindParams substitutes a literal.
	if _, ok := value.(*ParamRef); ok {
		return nil
	}

	// Meta fields are dynamically typed — any value is fine
	if len(field.Parts) >= 2 && field.Parts[0].Value == "meta" {
		return nil
	}
	// Traversal subfields — validated by the translator
	if len(field.Parts) >= 2 {
		prefix := field.Parts[0].Value
		if recursiveRoots[prefix] {
			return nil
		}
		if _, isRoot := traversalRoots[prefix]; isRoot {
			return nil
		}
		if traversalIntermediates[prefix] {
			return nil
		}
	}

	fd, ok := LookupField(entityType, fieldName)
	if !ok {
		return nil // field lookup errors caught elsewhere
	}

	switch fd.Type {
	case FieldNumber:
		// Number fields only accept numeric values. category and noteType also
		// take a name and are checked by validateLookupValue instead.
		switch value.(type) {
		case *NumberLiteral:
			// ok
		default:
			return nonNumericValueError(fieldName, value)
		}
	case FieldDateTime:
		// DateTime fields accept strings (date literals), relative dates, and functions
		switch withYearText(value).(type) {
		case *StringLiteral, *RelDateLiteral, *FuncCall:
			// ok
		default:
			return &ValidationError{
				Message: notADateProblem(fieldName),
				Pos:     value.Pos(),
				Length:  valueToken(value).Length,
			}
		}
	}
	// FieldString, FieldRelation, FieldMeta — accept any value type
	return nil
}

// isBoundNonNumber reports whether value is text or a boolean that a $param or
// $this reference stood for, and fd holds nothing but numbers. SQLite would
// compare the two and PostgreSQL would fail in words that are not the query's.
func isBoundNonNumber(value Node, fd FieldDef) bool {
	if fd.Type != FieldNumber || valueToken(value).Type != TokenParam {
		return false
	}
	switch value.(type) {
	case *StringLiteral:
		return lookupNameTables[fd.Column] == ""
	case *BooleanLiteral:
		return true
	}
	return false
}

func nonNumericValueError(name string, value Node) error {
	return &ValidationError{
		Message: fmt.Sprintf("field %q is numeric but got a non-numeric value", name),
		Pos:     value.Pos(),
		Length:  valueToken(value).Length,
	}
}

// validateFieldExpr checks that the referenced field (or traversal) is valid for
// the given entity type.
func validateFieldExpr(f *FieldExpr, entityType EntityType) error {
	if len(f.Parts) == 0 {
		return nil
	}

	firstName := f.Parts[0].Value

	// "type" is always a valid pseudo-field for entity type filtering.
	if firstName == "type" && len(f.Parts) == 1 {
		return nil
	}

	// Multi-part fields: meta.key, count/bucket pseudo-fields, or traversal chains
	if len(f.Parts) >= 2 {
		prefix := firstName

		// meta.* is always valid (2-part only)
		if prefix == "meta" {
			return nil
		}

		// Date bucket pseudo-fields are only valid in GROUP BY (handled by
		// validateGroupBy before it calls this function) and as aggregated-mode
		// ORDER BY keys (validated against the key allowlist instead).
		if isDateBucketField(f, entityType) {
			return dateBucketWhereError(f)
		}

		// <relation>.count pseudo-field
		if len(f.Parts) == 2 && f.Parts[1].Value == "count" {
			if _, ok := countableRelation(entityType, prefix); ok {
				return nil
			}
			if fd, ok := LookupField(entityType, prefix); ok && fd.Type == FieldRelation {
				// Single-reference relations (owner, parent) get a targeted error.
				if fd.Column == "owner_id" || fd.Column == "parent_id" {
					return &ValidationError{
						Message: fmt.Sprintf("%s is a single reference and cannot be counted; use %s IS NULL / IS NOT NULL", prefix, prefix),
						Pos:     f.Pos(),
						Length:  len(f.Name()),
					}
				}
				// Countable relations need a concrete entity to resolve the
				// junction table — cross-entity queries cannot use .count.
				if entityType == EntityUnspecified {
					return &ValidationError{
						Message: fmt.Sprintf("%s requires an explicit entity type (e.g. type = \"resource\")", f.Name()),
						Pos:     f.Pos(),
						Length:  len(f.Name()),
					}
				}
			}
		}

		// A field of linked items has many values per row, so it is only a
		// filter; validateNode checks it there.
		if isLinkedField(f) {
			if _, err := checkLinkedField(f, entityType); err != nil {
				return err
			}
			return linkedFieldKeyError(f)
		}
		if prefix == "tags" {
			return &ValidationError{
				Message: "tags match by name; use tags = \"x\"",
				Pos:     f.Pos(),
				Length:  len(f.Name()),
			}
		}

		// Recursive hierarchy traversal: ancestors.X / descendants.X.
		if recursiveRoots[prefix] {
			return validateRecursiveChain(f, entityType)
		}

		// Traversal chain: root.intermediate...leaf
		return validateTraversalChain(f, entityType)
	}

	// Single-part field name lookup
	fieldName := firstName
	_, ok := LookupField(entityType, fieldName)
	if !ok {
		return &ValidationError{
			Message: fmt.Sprintf("unknown or invalid field %q for entity type %s", fieldName, entityType),
			Pos:     f.Pos(),
			Length:  len(fieldName),
		}
	}
	return nil
}

// validateTraversalChain validates a multi-part field expression as a traversal
// chain. The chain is classified as: root . [intermediate...] . leaf
//
// Rules:
//   - Root must be a valid traversal root for the entity type (parent/children
//     for groups, owner for resources/notes).
//   - Intermediates must be parent or children only (owner is not valid as an
//     intermediate because it references a group from a non-group entity).
//   - Leaf must be a valid group field: scalar fields or tags. Meta and other
//     relation fields (parent, children, groups) are not supported as leaves.
//   - For 2-part chains (root.leaf), the leaf is validated directly.
//   - For 3+ part chains, all parts between root and leaf are intermediates.
func validateTraversalChain(f *FieldExpr, entityType EntityType) error {
	root := f.Parts[0].Value

	// Validate root is a known traversal field for this entity type
	if !isTraversalRoot(root, entityType) {
		// Check if it's a known traversal root on some other entity type
		if _, anyRoot := traversalRoots[root]; anyRoot {
			return &ValidationError{
				Message: fmt.Sprintf("field %q: %s traversal is not valid for entity type %s", f.Name(), root, entityType),
				Pos:     f.Pos(),
				Length:  len(f.Name()),
			}
		}
		return &ValidationError{
			Message: fmt.Sprintf("unknown field prefix %q in %q; not a traversal field", root, f.Name()),
			Pos:     f.Pos(),
			Length:  len(f.Name()),
		}
	}

	// For chains with 3+ parts, validate intermediates (all parts except first and last).
	// Special case: "meta" followed by a key (e.g., owner.meta.abc) is a meta leaf,
	// not an intermediate — stop validating intermediates at that point.
	for i := 1; i < len(f.Parts)-1; i++ {
		part := f.Parts[i].Value

		// meta subpath leaf: once we see "meta", everything after it is the JSON
		// subpath — stop validating intermediates. Handles owner.meta.a.b.c etc.
		if part == "meta" && i < len(f.Parts)-1 {
			return nil
		}

		if !traversalIntermediates[part] {
			// Check if it's a known traversal root but not valid as intermediate
			if _, anyRoot := traversalRoots[part]; anyRoot {
				return &ValidationError{
					Message: fmt.Sprintf("%q is not valid as intermediate in traversal chain %q; only parent/children can appear in the middle", part, f.Name()),
					Pos:     f.Parts[i].Pos,
					Length:  len(part),
				}
			}
			return &ValidationError{
				Message: fmt.Sprintf("%q is not a traversal field; cannot appear in traversal chain %q", part, f.Name()),
				Pos:     f.Parts[i].Pos,
				Length:  len(part),
			}
		}
	}

	// Validate the leaf (last part) — must be a valid group field
	leaf := f.Parts[len(f.Parts)-1].Value

	// Bare "meta" as leaf requires a key — suggest the correct syntax.
	if leaf == "meta" {
		chainPrefix := f.Parts[0].Value
		for i := 1; i < len(f.Parts)-1; i++ {
			chainPrefix += "." + f.Parts[i].Value
		}
		return &ValidationError{
			Message: fmt.Sprintf("%s.meta requires a key (e.g. %s.meta.mykey)", chainPrefix, chainPrefix),
			Pos:     f.Pos(),
			Length:  len(f.Name()),
		}
	}

	// Look up the leaf field on group entity (all traversals resolve to groups)
	subFd, ok := LookupField(EntityGroup, leaf)
	if !ok && !IsCommonField(leaf) {
		return &ValidationError{
			Message: fmt.Sprintf("unknown field %q for traversal; valid fields: name, description, tags, category, url, id, created, updated", leaf),
			Pos:     f.Parts[len(f.Parts)-1].Pos,
			Length:  len(leaf),
		}
	}

	// Resolve the field def if it came from common fields
	if !ok {
		subFd, _ = LookupField(EntityGroup, leaf)
	}

	// Only tags is supported as a relation leaf field for comparisons.
	// Parent/owner/children as leaves are handled by IS NULL validation separately.
	if subFd.Type == FieldRelation && leaf != "tags" {
		return &ValidationError{
			Message: fmt.Sprintf("%s is not supported; only scalar fields and tags are valid as traversal leaf fields", f.Name()),
			Pos:     f.Pos(),
			Length:  len(f.Name()),
		}
	}

	return nil
}

// validateRecursiveChain validates an ancestors.X / descendants.X field
// expression. Recursive roots are valid on all entity types and take exactly one
// group-field leaf: a scalar field, tags, or a meta subpath. Further chaining
// (ancestors.parent.name) is not supported.
func validateRecursiveChain(f *FieldExpr, entityType EntityType) error {
	root := f.Parts[0].Value

	// Recursive roots resolve against the group hierarchy and need a concrete
	// entity table (groups.id vs <table>.owner_id). Cross-entity mode, which
	// only permits common fields, cannot express them.
	if entityType == EntityUnspecified {
		return &ValidationError{
			Message: fmt.Sprintf("%s requires an explicit entity type (e.g. type = \"group\")", f.Name()),
			Pos:     f.Pos(),
			Length:  len(f.Name()),
		}
	}

	if len(f.Parts) < 2 {
		return &ValidationError{
			Message: fmt.Sprintf("%s requires a group field (e.g. %s.category, %s.tags, %s.meta.key)", root, root, root, root),
			Pos:     f.Pos(),
			Length:  len(f.Name()),
		}
	}

	// Meta subpath leaf: root.meta.key[.key...]
	if f.Parts[1].Value == "meta" {
		if len(f.Parts) < 3 {
			return &ValidationError{
				Message: fmt.Sprintf("%s.meta requires a key (e.g. %s.meta.mykey)", root, root),
				Pos:     f.Pos(),
				Length:  len(f.Name()),
			}
		}
		return nil // meta segments validated by the translator
	}

	// Otherwise exactly root.leaf — no intermediate chaining.
	if len(f.Parts) != 2 {
		return &ValidationError{
			Message: fmt.Sprintf("%s does not support multi-level chains; use %s.<group field> or %s.meta.<key>", root, root, root),
			Pos:     f.Pos(),
			Length:  len(f.Name()),
		}
	}

	leaf := f.Parts[1].Value
	// LookupField checks common fields first, so a miss covers those too.
	subFd, ok := LookupField(EntityGroup, leaf)
	if !ok {
		return &ValidationError{
			Message: fmt.Sprintf("unknown field %q for %s; valid fields: name, description, tags, category, url, id, created, updated, meta.<key>", leaf, root),
			Pos:     f.Parts[1].Pos,
			Length:  len(leaf),
		}
	}
	// Only tags is supported as a relation leaf; parent/children/resources/notes are not.
	if subFd.Type == FieldRelation && leaf != "tags" {
		return &ValidationError{
			Message: fmt.Sprintf("%s is not supported; only scalar fields, tags, and meta are valid as %s leaf fields", f.Name(), root),
			Pos:     f.Pos(),
			Length:  len(f.Name()),
		}
	}
	return nil
}

// validateGroupBy validates the GROUP BY clause: entity type required, field
// types, no traversals, aggregate field type constraints, ORDER BY interaction.
func validateGroupBy(gb *GroupByClause, entityType EntityType, orderBy []OrderByClause) error {
	summary := len(gb.Fields) == 0
	if entityType == EntityUnspecified {
		pos := 0
		if len(gb.Fields) > 0 {
			pos = gb.Fields[0].Pos()
		}
		if summary {
			if len(gb.Aggregates) > 0 {
				pos = gb.Aggregates[0].Token.Pos
			}
			return &ValidationError{
				Message: "a summary needs an explicit entity type, e.g. type = resource COUNT()",
				Pos:     pos,
				Length:  0,
			}
		}
		return &ValidationError{
			Message: "GROUP BY requires an explicit entity type (e.g. type = \"resource\")",
			Pos:     pos,
			Length:  0,
		}
	}

	// Validate each GROUP BY field
	// Validate, normalize, and deduplicate GROUP BY fields.
	// Aliases like "group" and "groups" resolve to the same column —
	// keep the first occurrence and silently drop duplicates.
	// All original names (including dropped aliases) remain valid for ORDER BY.
	seenColumns := make(map[string]bool)
	allFieldNames := make(map[string]bool) // all names seen, including aliases
	deduped := make([]*FieldExpr, 0, len(gb.Fields))
	for _, f := range gb.Fields {
		// Reject the "type" pseudo-field — it's a filter, not a real column.
		if len(f.Parts) == 1 && f.Parts[0].Value == "type" {
			return &ValidationError{
				Message: "cannot GROUP BY type: it is a filter pseudo-field, not a data column",
				Pos:     f.Pos(),
				Length:  len("type"),
			}
		}

		// Reject recursive traversal roots (ancestors/descendants) — they are
		// existential filter predicates, not groupable columns.
		if len(f.Parts) >= 2 && recursiveRoots[f.Parts[0].Value] {
			return &ValidationError{
				Message: fmt.Sprintf("cannot GROUP BY %s: ancestors/descendants are filter-only and not groupable", f.Name()),
				Pos:     f.Pos(),
				Length:  len(f.Name()),
			}
		}

		// BIN(field, width) keys have their own checks; the binned field is a
		// numeric field, a numeric meta key or a <relation>.count.
		if f.Bin != nil {
			if err := validateBinKey(f, entityType); err != nil {
				return err
			}
		} else if !isDateBucketField(f, entityType) {
			// Date bucket pseudo-fields (created.month etc.) are valid GROUP BY
			// keys; validateFieldExpr would reject them as WHERE-only.
			// Validate field exists for entity type (handles traversals, meta, scalars)
			if err := validateFieldExpr(f, entityType); err != nil {
				return err
			}
		}

		allFieldNames[GroupKeyAlias(f)] = true

		// Resolve to canonical column for deduplication
		resolvedCol := f.Name()
		if len(f.Parts) == 1 {
			if fd, ok := LookupField(entityType, f.Parts[0].Value); ok {
				resolvedCol = fd.Column
			}
		}
		if f.Bin != nil {
			// The same field binned at two widths is two keys, and fails the
			// duplicate output key check below instead of being merged here.
			resolvedCol = "bin:" + resolvedCol + ":" + strconv.FormatFloat(f.Bin.Width, 'f', -1, 64)
		}
		if seenColumns[resolvedCol] {
			continue // silently drop duplicate
		}
		seenColumns[resolvedCol] = true
		deduped = append(deduped, f)
	}
	gb.Fields = deduped
	gb.AllFieldNames = allFieldNames

	// Validate aggregate functions
	for _, agg := range gb.Aggregates {
		if err := validateAggregateFunc(agg, entityType); err != nil {
			return err
		}
	}
	if err := validateOutputKeys(gb); err != nil {
		return err
	}

	// Validate HAVING expression
	if gb.Having != nil {
		if len(gb.Aggregates) == 0 {
			return &ValidationError{
				Message: "HAVING requires at least one aggregate function in GROUP BY (e.g. GROUP BY hash COUNT() HAVING COUNT() > 1)",
				Pos:     gb.Having.Pos(),
				Length:  0,
			}
		}
		if err := validateHavingNode(gb.Having, entityType); err != nil {
			return err
		}
	}

	// Validate ORDER BY interaction in aggregated mode
	if len(gb.Aggregates) > 0 && len(orderBy) > 0 {
		validOrderKeys := buildAggregateOrderKeys(gb)
		for _, ob := range orderBy {
			obName := ob.Field.Name()
			if !validOrderKeys[obName] {
				msg := fmt.Sprintf("ORDER BY %q is not valid in aggregated GROUP BY; use a group-by field or aggregate key (e.g. count, sum_fileSize)", obName)
				if summary {
					msg = fmt.Sprintf("ORDER BY %q is not valid in a summary; use an aggregate key (e.g. count, sum_fileSize)", obName)
				}
				return &ValidationError{
					Message: msg,
					Pos:     ob.Field.Pos(),
					Length:  len(obName),
				}
			}
		}
	}

	return nil
}

// numericStatisticAggregates take a numeric argument (a numeric field, a meta
// key or a <relation>.count) and have no datetime form.
var numericStatisticAggregates = map[string]bool{
	"SUM": true, "AVG": true,
	"MEDIAN": true, "PERCENTILE": true, "IQR": true,
	"STDDEV": true, "STDDEV_POP": true, "VARIANCE": true, "VARIANCE_POP": true,
	"PERCENT": true,
}

// validateAggregateFunc checks one aggregate function against the entity type.
// Shared between the GROUP BY aggregate list and HAVING leaves.
func validateAggregateFunc(agg AggregateFunc, entityType EntityType) error {
	if agg.Name == "COUNT_IF" || agg.Name == "PERCENT_IF" {
		return validateAggregateCondition(agg, entityType)
	}

	if agg.Distinct && agg.Name != "COUNT" {
		pos := agg.Token.Pos
		if agg.Field != nil {
			pos = agg.Field.Pos()
		}
		return &ValidationError{
			Message: fmt.Sprintf("DISTINCT is only supported in COUNT(DISTINCT field), not in %s", agg.Name),
			Pos:     pos,
			Length:  0,
		}
	}

	if agg.Name == "PERCENTILE" && agg.Percentile != nil {
		if p := agg.Percentile.Value; p < 0 || p > 100 {
			return &ValidationError{
				Message: fmt.Sprintf("PERCENTILE's percentage must be between 0 and 100, got %s", agg.Percentile.Token.Value),
				Pos:     agg.Percentile.Token.Pos,
				Length:  agg.Percentile.Token.Length,
			}
		}
	}

	if agg.Field == nil {
		return nil // COUNT() and PERCENT() take no field
	}

	// Validate the field exists
	if err := validateFieldExpr(agg.Field, entityType); err != nil {
		return err
	}

	fieldName := agg.Field.Name()

	// <relation>.count is a number: every aggregate over numbers accepts it,
	// COUNT(DISTINCT) does not (its argument is a scalar or meta value).
	if isCountField(agg.Field, entityType) {
		if agg.Distinct {
			return &ValidationError{
				Message: fmt.Sprintf("COUNT(DISTINCT %s) is not supported; DISTINCT takes a scalar or meta field", fieldName),
				Pos:     agg.Field.Pos(),
				Length:  len(fieldName),
			}
		}
		return nil
	}

	fd, ok := LookupField(entityType, fieldName)
	if !ok {
		// Meta fields are always ok
		if !strings.HasPrefix(fieldName, "meta.") {
			return &ValidationError{
				Message: fmt.Sprintf("unknown field %q for aggregate %s", fieldName, agg.Name),
				Pos:     agg.Field.Pos(),
				Length:  len(fieldName),
			}
		}
		return nil
	}

	// SUM/AVG and the statistics functions require numeric fields
	if numericStatisticAggregates[agg.Name] {
		if fd.Type != FieldNumber && fd.Type != FieldMeta {
			msg := fmt.Sprintf("%s requires a numeric field, but %q is %s", agg.Name, fieldName, fieldTypeName(fd.Type))
			if fd.Type == FieldDateTime && agg.Name != "SUM" && agg.Name != "AVG" {
				msg += "; use MIN or MAX for datetime fields"
			}
			return &ValidationError{Message: msg, Pos: agg.Field.Pos(), Length: len(fieldName)}
		}
	}
	// MIN/MAX allow numeric and datetime
	if agg.Name == "MIN" || agg.Name == "MAX" {
		if fd.Type != FieldNumber && fd.Type != FieldDateTime && fd.Type != FieldMeta {
			return &ValidationError{
				Message: fmt.Sprintf("%s requires a numeric or datetime field, but %q is %s", agg.Name, fieldName, fieldTypeName(fd.Type)),
				Pos:     agg.Field.Pos(),
				Length:  len(fieldName),
			}
		}
	}
	// COUNT(field) and COUNT(DISTINCT field) take any scalar or meta field,
	// but not a relation.
	if agg.Name == "COUNT" && fd.Type == FieldRelation {
		msg := fmt.Sprintf("COUNT(%s) does not accept a relation field", fieldName)
		if _, countable := countableRelation(entityType, fieldName); countable {
			msg += fmt.Sprintf("; use COUNT(%s.count) or AVG(%s.count) to work with the number of related rows", fieldName, fieldName)
		}
		return &ValidationError{Message: msg, Pos: agg.Field.Pos(), Length: len(fieldName)}
	}
	return nil
}

// validateAggregateCondition validates the filter expression of COUNT_IF /
// PERCENT_IF against the entity like a WHERE clause. The entity type comes
// from the query, so the condition cannot restate it.
func validateAggregateCondition(agg AggregateFunc, entityType EntityType) error {
	if agg.Condition == nil {
		return &ValidationError{
			Message: fmt.Sprintf("%s requires a condition", agg.Name),
			Pos:     agg.Token.Pos,
			Length:  len(agg.Token.Value),
		}
	}
	if f := firstTypeField(agg.Condition); f != nil {
		return &ValidationError{
			Message: fmt.Sprintf("the type field cannot be used inside %s; the entity type comes from the query's type filter", agg.Name),
			Pos:     f.Pos(),
			Length:  len(f.Name()),
		}
	}
	return validateNode(agg.Condition, entityType)
}

// firstTypeField returns the first `type` pseudo-field named in a filter
// expression, or nil.
func firstTypeField(node Node) *FieldExpr {
	switch n := node.(type) {
	case *BinaryExpr:
		if f := firstTypeField(n.Left); f != nil {
			return f
		}
		return firstTypeField(n.Right)
	case *NotExpr:
		return firstTypeField(n.Expr)
	case *ComparisonExpr:
		if isTypeField(n.Field) {
			return n.Field
		}
	case *InExpr:
		if isTypeField(n.Field) {
			return n.Field
		}
	case *IsExpr:
		if isTypeField(n.Field) {
			return n.Field
		}
	}
	return nil
}

// maxOutputKeyBytes is PostgreSQL's identifier limit. A longer output key would
// be truncated by PostgreSQL and could silently merge with another key, so it
// is rejected on both dialects.
const maxOutputKeyBytes = 63

// isLegacyAggregate reports whether agg is one of the five aggregates that
// existed before statistics (COUNT(), SUM, AVG, MIN, MAX with a field) with no
// alias. Repeating one of those was always accepted, so it stays accepted.
func isLegacyAggregate(agg AggregateFunc) bool {
	if agg.Alias != "" || agg.Distinct || agg.Condition != nil || agg.Percentile != nil {
		return false
	}
	switch agg.Name {
	case "COUNT":
		return agg.Field == nil
	case "SUM", "AVG", "MIN", "MAX":
		return true
	}
	return false
}

// validateOutputKeys checks every output key of an aggregated query: the
// length limit, an alias or derived key that is also a GROUP BY key, a
// COUNT_IF/PERCENT_IF whose key cannot be derived, and duplicate keys. Keys are
// compared case-insensitively: SQLite resolves column names that way, so
// "n" and "N" would make ORDER BY n ambiguous.
func validateOutputKeys(gb *GroupByClause) error {
	type owner struct {
		legacy bool
		desc   string
	}
	seen := make(map[string]owner)

	for _, f := range gb.Fields {
		key := GroupKeyAlias(f)
		if len(key) > maxOutputKeyBytes {
			return &ValidationError{
				Message: fmt.Sprintf("output key %q is %d bytes long; keys longer than %d bytes are truncated by PostgreSQL", key, len(key), maxOutputKeyBytes),
				Pos:     f.Pos(),
				Length:  len(f.Name()),
			}
		}
		if prev, dup := seen[strings.ToLower(key)]; dup {
			return &ValidationError{
				Message: fmt.Sprintf("duplicate output key %q: it is already used by %s", key, prev.desc),
				Pos:     f.Pos(),
				Length:  len(f.Name()),
			}
		}
		seen[strings.ToLower(key)] = owner{desc: "a GROUP BY key"}
	}

	for _, agg := range gb.Aggregates {
		key := AggregateAlias(agg)
		pos, length := agg.Token.Pos, len(agg.Token.Value)
		if agg.Alias != "" {
			pos, length = agg.AliasToken.Pos, len(agg.AliasToken.Value)
		}
		if (agg.Name == "COUNT_IF" || agg.Name == "PERCENT_IF") && agg.Alias == "" && firstConditionField(agg.Condition) == "" {
			return &ValidationError{
				Message: fmt.Sprintf("%s's output key comes from the first field its condition names, and this condition names none; name the result with AS, e.g. %s(...) AS matches", agg.Name, agg.Name),
				Pos:     agg.Token.Pos,
				Length:  len(agg.Token.Value),
			}
		}
		if len(key) > maxOutputKeyBytes {
			return &ValidationError{
				Message: fmt.Sprintf("output key %q is %d bytes long; keys longer than %d bytes are truncated by PostgreSQL; shorten it with AS, e.g. %s(...) AS short_name", key, len(key), maxOutputKeyBytes, agg.Name),
				Pos:     pos,
				Length:  length,
			}
		}
		prev, dup := seen[strings.ToLower(key)]
		if dup && prev.legacy && isLegacyAggregate(agg) {
			continue // repeating COUNT() or SUM(x) has always been accepted
		}
		if dup {
			msg := fmt.Sprintf("duplicate output key %q: it is already used by %s; name one of them with AS, e.g. %s(...) AS other_name", key, prev.desc, agg.Name)
			if agg.Alias != "" && prev.desc == "a GROUP BY key" {
				msg = fmt.Sprintf("alias %q is already a GROUP BY key; choose another name", key)
			}
			return &ValidationError{Message: msg, Pos: pos, Length: length}
		}
		seen[strings.ToLower(key)] = owner{legacy: isLegacyAggregate(agg), desc: "another aggregate"}
	}
	return nil
}

// validateBinKey validates BIN(field, width): a positive width, a numeric
// field (scalar, meta key or <relation>.count), and size units only on
// fileSize.
func validateBinKey(f *FieldExpr, entityType EntityType) error {
	bin := f.Bin
	if bin.Width <= 0 {
		return &ValidationError{
			Message: fmt.Sprintf("BIN's width must be greater than zero, got %s", bin.Token.Value),
			Pos:     bin.Token.Pos,
			Length:  bin.Token.Length,
		}
	}

	if err := validateBinWidthRange(bin); err != nil {
		return err
	}

	name := f.Name()
	fieldErr := func(msg string) error {
		return &ValidationError{Message: msg, Pos: f.Pos(), Length: len(name)}
	}

	switch {
	case len(f.Parts) >= 2 && f.Parts[0].Value == "meta":
		// Any meta key; non-numeric values fall in the NULL bin.
		if bin.Unit != "" {
			return unitError(bin, name)
		}
		return nil
	case isCountField(f, entityType):
		if bin.Unit != "" {
			return unitError(bin, name)
		}
		return nil
	case isDateBucketField(f, entityType):
		return fieldErr(fmt.Sprintf("BIN requires a numeric field, but %q is a datetime bucket; group dates with %s directly", name, name))
	case len(f.Parts) != 1:
		if len(f.Parts) == 2 && f.Parts[1].Value == "count" {
			if err := validateFieldExpr(f, entityType); err != nil {
				return err
			}
		}
		return fieldErr(fmt.Sprintf("BIN requires a numeric field of the entity, a meta key or a <relation>.count, not %q", name))
	}

	fd, ok := LookupField(entityType, name)
	if !ok {
		return fieldErr(fmt.Sprintf("unknown or invalid field %q for entity type %s", name, entityType))
	}
	switch fd.Type {
	case FieldNumber:
	case FieldDateTime:
		return fieldErr(fmt.Sprintf("BIN requires a numeric field, but %q is a datetime field; group dates with %s.day, %s.week, %s.month or %s.year", name, name, name, name, name))
	case FieldRelation:
		msg := fmt.Sprintf("BIN requires a numeric field, but %q is a relation field", name)
		if _, countable := countableRelation(entityType, name); countable {
			msg += fmt.Sprintf("; use BIN(%s.count, width) to bin the number of related rows", name)
		}
		return fieldErr(msg)
	default:
		return fieldErr(fmt.Sprintf("BIN requires a numeric field, but %q is %s", name, fieldTypeName(fd.Type)))
	}
	if bin.Unit != "" && fd.Column != "file_size" {
		return unitError(bin, name)
	}
	return nil
}

// maxBinDecimals and maxBinScaledWidth bound a BIN width so the SQL built from
// it stays exact: the translator scales by S = 10^decimals and divides by the
// integer W = width*S, and both must fit the 2^53 range that doubles (SQLite)
// and the bin-index guard share. Past that, the Go int64 conversion overflows
// (a 22-decimal width gave W = 0, "division by zero" on PostgreSQL and a NULL
// bin on SQLite) or the width silently rounds.
const (
	maxBinDecimals     = 9
	maxBinScaledWidth  = 9007199254740992 // 2^53; W must be below it
	maxBinScaledWidthS = "9007199254740992"
)

func validateBinWidthRange(bin *BinSpec) error {
	tokErr := func(msg string) error {
		return &ValidationError{Message: msg, Pos: bin.Token.Pos, Length: bin.Token.Length}
	}
	if bin.Decimals > maxBinDecimals {
		return tokErr(fmt.Sprintf("BIN's width may have at most %d decimal places, got %d", maxBinDecimals, bin.Decimals))
	}
	tooLarge := tokErr(fmt.Sprintf("BIN's width is too large: the width times 10^decimals must be below 2^53 (%s)", maxBinScaledWidthS))
	if bin.Unit != "" {
		if bin.Width >= maxBinScaledWidth {
			return tooLarge
		}
		return nil
	}
	// Check the literal's digits: a float64 cannot tell 9007199254740991
	// from 2^53.
	r, ok := new(big.Rat).SetString(bin.Token.Value)
	if !ok {
		if bin.Width*math.Pow10(bin.Decimals) >= maxBinScaledWidth {
			return tooLarge
		}
		return nil
	}
	r.Mul(r, new(big.Rat).SetInt(new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(bin.Decimals)), nil)))
	if r.Cmp(new(big.Rat).SetInt64(maxBinScaledWidth)) >= 0 {
		return tooLarge
	}
	return nil
}

func unitError(bin *BinSpec, name string) error {
	return &ValidationError{
		Message: fmt.Sprintf("size units (kb, mb, gb) are only valid for fileSize, not %s; write the width as a plain number", name),
		Pos:     bin.Token.Pos,
		Length:  bin.Token.Length,
	}
}

// validateHavingNode recursively validates a HAVING expression tree.
func validateHavingNode(node Node, entityType EntityType) error {
	switch n := node.(type) {
	case *BinaryExpr:
		if err := validateHavingNode(n.Left, entityType); err != nil {
			return err
		}
		return validateHavingNode(n.Right, entityType)
	case *NotExpr:
		return validateHavingNode(n.Expr, entityType)
	case *HavingComparison:
		if err := validateAggregateFunc(n.Agg, entityType); err != nil {
			return err
		}
		return validateHavingValue(n, entityType)
	default:
		return &ValidationError{
			Message: fmt.Sprintf("unsupported expression %T in HAVING", node),
			Pos:     node.Pos(),
			Length:  0,
		}
	}
}

// validateHavingValue checks that the comparison value matches the aggregate:
// numeric for COUNT/SUM/AVG and MIN/MAX on numeric fields; date values
// (string, relative date, function) additionally allowed for MIN/MAX on
// datetime fields, and any value for MIN/MAX on dynamically-typed meta fields.
func validateHavingValue(hc *HavingComparison, entityType EntityType) error {
	// Unbound parameter: defer the numeric-value check to bind time.
	if _, ok := hc.Value.(*ParamRef); ok {
		return nil
	}

	isMinMax := hc.Agg.Name == "MIN" || hc.Agg.Name == "MAX"
	allowDateValue := false
	if isMinMax && hc.Agg.Field != nil {
		fieldName := hc.Agg.Field.Name()
		if strings.HasPrefix(fieldName, "meta.") {
			allowDateValue = true
		} else if fd, ok := LookupField(entityType, fieldName); ok && fd.Type == FieldDateTime {
			allowDateValue = true
		}
	}

	switch hc.Value.(type) {
	case *NumberLiteral:
		if allowDateValue {
			return validateDateValue(hc.Agg.Field, hc.Operator, hc.Value, entityType)
		}
		return nil
	case *StringLiteral, *RelDateLiteral, *FuncCall:
		if allowDateValue {
			return validateDateValue(hc.Agg.Field, hc.Operator, hc.Value, entityType)
		}
	}

	aggLabel := hc.Agg.Name + "()"
	if hc.Agg.Field != nil {
		aggLabel = hc.Agg.Name + "(" + hc.Agg.Field.Name() + ")"
	}
	return &ValidationError{
		Message: fmt.Sprintf("HAVING %s requires a numeric value", aggLabel),
		Pos:     hc.Value.Pos(),
		Length:  0,
	}
}

// buildAggregateOrderKeys returns the set of valid ORDER BY keys for an
// aggregated GROUP BY query: group field names + aggregate output keys.
func buildAggregateOrderKeys(gb *GroupByClause) map[string]bool {
	keys := make(map[string]bool)
	// Accept any original field name (including dropped aliases) for ORDER BY
	for name := range gb.AllFieldNames {
		keys[name] = true
	}
	// Also add deduplicated field names (in case AllFieldNames is not set)
	for _, f := range gb.Fields {
		keys[GroupKeyAlias(f)] = true
	}
	for _, agg := range gb.Aggregates {
		keys[AggregateAlias(agg)] = true
	}
	return keys
}

// groupByHasField returns true if the GROUP BY clause contains the field name.
func groupByHasField(gb *GroupByClause, name string) bool {
	for _, f := range gb.Fields {
		if f.Bin == nil && f.Name() == name {
			return true
		}
	}
	return false
}

// fieldTypeName returns a human-readable name for a FieldType.
func fieldTypeName(ft FieldType) string {
	switch ft {
	case FieldString:
		return "a string field"
	case FieldNumber:
		return "a numeric field"
	case FieldDateTime:
		return "a datetime field"
	case FieldRelation:
		return "a relation field"
	case FieldMeta:
		return "a meta field"
	default:
		return "unknown"
	}
}
