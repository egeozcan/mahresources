package mrql

import "fmt"

// ownFieldFor names the own-contents field beside a related one on a group.
var ownFieldFor = map[string]string{"resources": "ownResources", "notes": "ownNotes"}

// relatedNotOwnHints reports the related `resources` and `notes` of a group
// where the group's own items were probably meant: an IS EMPTY test, a count
// and a field of the linked items. A query that already uses the own field
// knows the difference.
func relatedNotOwnHints(q *Query) []Hint {
	type candidate struct {
		own  string
		hint Hint
	}
	var found []candidate
	seen := map[string]bool{}
	used := map[string]bool{}
	visitFields(q, func(node Node, f *FieldExpr, entityType EntityType) {
		if entityType != EntityGroup {
			return
		}
		root := f.Parts[0].Value
		used[root] = true
		own, ambiguous := ownFieldFor[root]
		if !ambiguous {
			return
		}
		message := ""
		if isCountField(f, entityType) {
			message = fmt.Sprintf("%s.count counts related %s only; for %s owned by the group use %s.count", root, root, root, own)
		} else if _, isTest := node.(*IsExpr); isTest && len(f.Parts) == 1 {
			message = fmt.Sprintf("%s looks at related %s only; for %s owned by the group use %s", root, root, root, own)
		}
		if isLinkedField(f) {
			leaf := linkedLeaf(f).Name()
			message = fmt.Sprintf("%s.%s looks at related %s; for %s in this group use %s.%s", root, leaf, root, root, own, leaf)
		}
		if message != "" && !seen[message] {
			seen[message] = true
			found = append(found, candidate{own, Hint{Message: message, Pos: f.Pos(), Length: len(f.Name())}})
		}
	})
	var hints []Hint
	for _, c := range found {
		if !used[c.own] {
			hints = append(hints, c.hint)
		}
	}
	return hints
}

// visitFields calls visit for every field a query names, outside HAVING, which
// repeats an aggregate of the list. node is the condition that holds the field,
// or nil for an ORDER BY key, a GROUP BY key or an aggregate argument.
// entityType is the type the field is read on: a type-guarded OR branch or NOT
// has its own, as in validateNode.
func visitFields(q *Query, visit func(node Node, f *FieldExpr, entityType EntityType)) {
	entityType := ExtractEntityType(q)
	visitNodeFields(q.Where, entityType, visit)
	if q.GroupBy != nil {
		for _, f := range q.GroupBy.Fields {
			visit(nil, f, entityType)
		}
		for _, agg := range q.GroupBy.Aggregates {
			if agg.Field != nil {
				visit(nil, agg.Field, entityType)
			}
			visitNodeFields(agg.Condition, entityType, visit)
		}
	}
	for _, ob := range q.OrderBy {
		if ob.Field != nil {
			visit(nil, ob.Field, entityType)
		}
	}
}

func visitNodeFields(node Node, entityType EntityType, visit func(Node, *FieldExpr, EntityType)) {
	switch n := node.(type) {
	case *BinaryExpr:
		visitNodeFields(n.Left, guardedType(n.Left, entityType), visit)
		visitNodeFields(n.Right, guardedType(n.Right, entityType), visit)
	case *NotExpr:
		visitNodeFields(n.Expr, guardedType(n.Expr, entityType), visit)
	case *ComparisonExpr:
		visit(n, n.Field, entityType)
	case *InExpr:
		visit(n, n.Field, entityType)
	case *IsExpr:
		visit(n, n.Field, entityType)
	}
}

// guardedType is the entity type a branch declares for itself when the query
// has none.
func guardedType(node Node, entityType EntityType) EntityType {
	if entityType != EntityUnspecified {
		return entityType
	}
	return extractEntityTypeFromNode(node)
}
