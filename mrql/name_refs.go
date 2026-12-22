package mrql

import (
	"strconv"
	"strings"
)

// NameKind is the table a name in a query refers to.
type NameKind int

const (
	NameTag NameKind = iota
	NameGroup
	NameCategory         // group categories
	NameResourceCategory // resource categories
	NameNoteType
)

// NameRef is one name a query compares exactly: the string after =, != or
// inside IN on a relation or a taxonomy field. Pos and Length are the literal's
// place in the query text.
type NameRef struct {
	Kind   NameKind
	Name   string
	Pos    int
	Length int
}

// NameRefs lists the names a validated query compares exactly, in source order.
// A name that names nothing makes the comparison match nothing (or, negated,
// everything), which is legal and easy to miss, so callers check them against
// the stored names. Patterns (~) are not names, and neither is the name of a
// resource or a note, which is commonly searched for without being known.
func NameRefs(q *Query) []NameRef {
	if q == nil {
		return nil
	}
	entityType := ExtractEntityType(q)
	refs := nameRefsIn(q.Where, entityType, nil)
	if q.GroupBy != nil {
		for _, agg := range q.GroupBy.Aggregates {
			refs = nameRefsIn(agg.Condition, entityType, refs)
		}
		refs = havingNameRefs(q.GroupBy.Having, entityType, refs)
	}
	return refs
}

func havingNameRefs(node Node, entityType EntityType, refs []NameRef) []NameRef {
	switch n := node.(type) {
	case *BinaryExpr:
		return havingNameRefs(n.Right, entityType, havingNameRefs(n.Left, entityType, refs))
	case *NotExpr:
		return havingNameRefs(n.Expr, entityType, refs)
	case *HavingComparison:
		return nameRefsIn(n.Agg.Condition, entityType, refs)
	}
	return refs
}

// nameRefsIn walks an expression with the entity type validateNode gives each
// branch, because `category` names different tables on a group and a resource.
func nameRefsIn(node Node, entityType EntityType, refs []NameRef) []NameRef {
	branchType := func(branch Node) EntityType {
		if entityType == EntityUnspecified {
			return extractEntityTypeFromNode(branch)
		}
		return entityType
	}
	switch n := node.(type) {
	case *BinaryExpr:
		left, right := entityType, entityType
		if n.Operator.Type == TokenOr {
			left, right = branchType(n.Left), branchType(n.Right)
		}
		refs = nameRefsIn(n.Left, left, refs)
		return nameRefsIn(n.Right, right, refs)
	case *NotExpr:
		return nameRefsIn(n.Expr, branchType(n.Expr), refs)
	case *ComparisonExpr:
		if n.Operator.Type != TokenEq && n.Operator.Type != TokenNeq {
			return refs
		}
		if kind, ok := nameKindOf(n.Field, entityType); ok {
			refs = appendNameRef(refs, kind, n.Value)
		}
	case *InExpr:
		if kind, ok := nameKindOf(n.Field, entityType); ok {
			for _, v := range n.Values {
				refs = appendNameRef(refs, kind, v)
			}
		}
	}
	return refs
}

func appendNameRef(refs []NameRef, kind NameKind, value Node) []NameRef {
	s, ok := value.(*StringLiteral)
	if !ok || strings.TrimSpace(s.Value) == "" {
		return refs
	}
	// A quoted ID on a taxonomy field is an ID, not a name.
	if kind != NameTag && kind != NameGroup {
		if _, err := strconv.ParseUint(s.Value, 10, 64); err == nil {
			return refs
		}
	}
	return append(refs, NameRef{Kind: kind, Name: s.Value, Pos: s.Token.Pos, Length: s.Token.Length})
}

// nameKindOf reports which names a field holds.
func nameKindOf(f *FieldExpr, entityType EntityType) (NameKind, bool) {
	leaf := f.Parts[len(f.Parts)-1].Value
	if isLinkedField(f) {
		// notes.noteType names what the linked note does, except its own name
		// when it is a resource or a note.
		link, ok := lookupLinkedRoot(entityType, f.Parts[0].Value)
		if !ok || len(f.Parts) != 2 {
			return 0, false
		}
		if leaf == "name" {
			return NameGroup, link.entity == EntityGroup
		}
		return nameKindOf(linkedLeaf(f), link.entity)
	}
	if len(f.Parts) > 1 {
		// owner.name, parent.children.tags, ancestors.category: every step is a
		// group. A meta path is a stored value, not a name.
		root := f.Parts[0].Value
		if !recursiveRoots[root] && !isTraversalRoot(root, entityType) {
			return 0, false
		}
		for _, p := range f.Parts[1:] {
			if p.Value == "meta" {
				return 0, false
			}
		}
		switch leaf {
		case "name":
			return NameGroup, true
		case "tags":
			return NameTag, true
		case "category":
			return NameCategory, true
		}
		return 0, false
	}
	if _, ok := LookupField(entityType, leaf); !ok {
		return 0, false
	}
	switch leaf {
	case "tags":
		return NameTag, true
	case "groups", "group", "owner", "parent", "children":
		return NameGroup, true
	case "category":
		if entityType == EntityResource {
			return NameResourceCategory, true
		}
		return NameCategory, true
	case "noteType":
		return NameNoteType, true
	}
	return 0, false
}
