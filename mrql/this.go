package mrql

import (
	"fmt"
	"strconv"
	"strings"
)

// $this.<name> in a value position reads the entity a shortcode is rendered
// for: [mrql query='type = note AND owner = $this.id']. It parses as a
// ParamRef whose name starts with "this.", but it is never a parameter a caller
// supplies: the shortcode layer reads the values off its entity and binds them
// with BindThis, and Validate refuses a query that still holds one, which is
// what every other surface sees.

const (
	thisName   = "this"
	thisPrefix = thisName + "."
	thisMeta   = "meta."
)

const thisNamesText = "$this.id, $this.name, $this.owner, $this.category or $this.meta.<path>"

func isThisRef(name string) bool { return strings.HasPrefix(name, thisPrefix) }

// ThisRefs returns the distinct $this references of the query in
// first-appearance order, without the "$this." prefix: "id", "meta.camera".
func ThisRefs(q *Query) []string {
	if q == nil {
		return nil
	}
	var names []string
	seen := map[string]bool{}
	walkValueNodes(q, func(np *Node) {
		if pr, ok := (*np).(*ParamRef); ok && isThisRef(pr.Name) && !seen[pr.Name] {
			seen[pr.Name] = true
			names = append(names, strings.TrimPrefix(pr.Name, thisPrefix))
		}
	})
	return names
}

func firstThisRef(q *Query) *ParamRef {
	var first *ParamRef
	if q == nil {
		return nil
	}
	walkValueNodes(q, func(np *Node) {
		if pr, ok := (*np).(*ParamRef); ok && first == nil && isThisRef(pr.Name) {
			first = pr
		}
	})
	return first
}

func thisOutsideShortcodeError(pr *ParamRef) *ValidationError {
	return &ValidationError{
		Message: "$this only works in a shortcode's query= attribute",
		Pos:     pr.Pos(),
		Length:  len(pr.Name) + 1,
	}
}

// ThisMetaPath returns the Meta path of a ThisRefs name ("meta.a.b" gives
// "a.b"), and false for the other names.
func ThisMetaPath(name string) (string, bool) { return strings.CutPrefix(name, thisMeta) }

// CheckThisName returns the author's mistake in a ThisRefs name, or nil.
func CheckThisName(name string) error {
	if path, ok := ThisMetaPath(name); ok && path != "" {
		return nil
	}
	switch name {
	case "id", "name", "owner", "category":
		return nil
	}
	return fmt.Errorf("unknown $this.%s; use %s", name, thisNamesText)
}

// BindThis replaces the query's $this references with literals. values is keyed
// like ThisRefs and holds uint, float64, bool or string. A string becomes a
// string literal whatever it looks like: an entity named "-7d" is that text,
// not a date. Only where the field takes nothing but numbers is a string that
// writes one read as it. A reference with no value stays, and Validate refuses
// it.
func BindThis(q *Query, values map[string]any) error {
	var err error
	entityType := ExtractEntityType(q)
	bindThisNodes(q, func(field *FieldExpr, pr *ParamRef) Node {
		value, ok := values[strings.TrimPrefix(pr.Name, thisPrefix)]
		if !ok || err != nil {
			return pr
		}
		var n Node
		if n, err = thisLiteral(value, field, entityType, pr.Token); err != nil {
			return pr
		}
		return n
	})
	return err
}

func thisLiteral(value any, field *FieldExpr, entityType EntityType, tok Token) (Node, error) {
	switch v := value.(type) {
	case uint:
		return numberLiteralFromFloat(float64(v), tok), nil
	case float64:
		return numberLiteralFromFloat(v, tok), nil
	case bool:
		return &BooleanLiteral{Token: tok, Value: v}, nil
	case string:
		if fd := thisField(field, entityType); fd.Type == FieldNumber && lookupNameTables[fd.Column] == "" {
			if n, ok := coerceStringParam(v, tok).(*NumberLiteral); ok {
				return n, nil
			}
		}
		return &StringLiteral{Token: tok, Value: v}, nil
	}
	return nil, fmt.Errorf("unsupported $this value type %T", value)
}

// BindThisPlaceholders binds every $this reference to a stand-in of the kind a
// real entity would give, so a query can be checked without one. A Meta value
// can be anything, so it takes a kind the field it is compared with accepts.
// An unknown name is an error.
func BindThisPlaceholders(q *Query) error {
	for _, name := range ThisRefs(q) {
		if err := CheckThisName(name); err != nil {
			return err
		}
	}
	entityType := ExtractEntityType(q)
	bindThisNodes(q, func(field *FieldExpr, pr *ParamRef) Node {
		number := numberLiteralFromFloat(1, pr.Token)
		// Text that is also a date, for a datetime field.
		text := &StringLiteral{Token: pr.Token, Value: "2024-01-01"}
		switch name := strings.TrimPrefix(pr.Name, thisPrefix); name {
		case "id", "owner", "category":
			return number
		case "name":
			return text
		}
		if isSharedFieldExpr(field, entityType) {
			return &BooleanLiteral{Token: pr.Token, Value: true}
		}
		if thisField(field, entityType).Type == FieldNumber {
			return number
		}
		return text
	})
	return nil
}

// thisField is the definition of the field a value is compared with, as far as
// it decides the kind of the value. field is nil for a HAVING aggregate without
// one (COUNT()), which is a number.
func thisField(field *FieldExpr, entityType EntityType) FieldDef {
	number := FieldDef{Type: FieldNumber}
	if field == nil {
		return number
	}
	if len(field.Parts) == 0 || field.Parts[0].Value == "meta" {
		return FieldDef{Type: FieldMeta}
	}
	leaf := field.Parts[len(field.Parts)-1].Value
	if len(field.Parts) > 1 {
		for _, part := range field.Parts {
			if part.Value == "meta" {
				return FieldDef{Type: FieldMeta}
			}
		}
		if leaf == "count" {
			return number
		}
		if link, ok := lookupLinkedRoot(entityType, field.Parts[0].Value); ok {
			return thisField(linkedLeaf(field), link.entity)
		}
		entityType = EntityGroup // a traversal ends on a group field
	}
	types := []EntityType{entityType}
	if entityType == EntityUnspecified {
		types = []EntityType{EntityResource, EntityNote, EntityGroup}
	}
	for _, et := range types {
		if fd, ok := LookupField(et, leaf); ok {
			return fd
		}
	}
	return FieldDef{Type: FieldString}
}

// bindThisNodes replaces each $this reference with what bind returns for it.
// field is what the value is compared with: the aggregated field in HAVING, nil
// for an aggregate that has none.
func bindThisNodes(q *Query, bind func(field *FieldExpr, pr *ParamRef) Node) {
	if q == nil {
		return
	}
	set := func(field *FieldExpr, np *Node) {
		if pr, ok := (*np).(*ParamRef); ok && isThisRef(pr.Name) {
			*np = bind(field, pr)
		}
	}
	entityType := ExtractEntityType(q)
	var walk func(Node)
	walk = func(node Node) {
		switch n := node.(type) {
		case *BinaryExpr:
			walk(n.Left)
			walk(n.Right)
		case *NotExpr:
			walk(n.Expr)
		case *ComparisonExpr:
			set(n.Field, &n.Value)
		case *InExpr:
			for i := range n.Values {
				set(n.Field, &n.Values[i])
			}
		case *ScopeCondition:
			for i := range n.Values {
				set(&FieldExpr{Parts: []Token{n.Token}}, &n.Values[i])
			}
		case *HavingComparison:
			walk(n.Agg.Condition)
			set(havingValueField(n.Agg, entityType), &n.Value)
		}
	}
	walk(q.Where)
	if q.GroupBy != nil {
		for i := range q.GroupBy.Aggregates {
			walk(q.GroupBy.Aggregates[i].Condition)
		}
		walk(q.GroupBy.Having)
	}
}

// havingValueField is the field a HAVING value is shaped like, or nil for a
// number, which every aggregate accepts. Only MIN and MAX of a date or a Meta
// value take anything else (validateHavingValue).
func havingValueField(agg AggregateFunc, entityType EntityType) *FieldExpr {
	if (agg.Name != "MIN" && agg.Name != "MAX") || agg.Field == nil {
		return nil
	}
	if fd, ok := LookupField(entityType, agg.Field.Name()); strings.HasPrefix(agg.Field.Name(), thisMeta) || ok && fd.Type == FieldDateTime {
		return agg.Field
	}
	return nil
}

// InlineThis writes the values into the query text as the literals BindThis
// binds, for a link to a page that has no entity to read. ok is false when the
// query language cannot write one of them (it has no negative numbers), so
// there is no such link.
func InlineThis(query string, values map[string]any) (string, bool) {
	parsed, err := Parse(query)
	if err != nil {
		return "", false
	}
	entityType := ExtractEntityType(parsed)
	literals := map[int]string{} // by the reference's place in query
	bindThisNodes(parsed, func(field *FieldExpr, pr *ParamRef) Node {
		value := values[strings.TrimPrefix(pr.Name, thisPrefix)]
		if n, err := thisLiteral(value, field, entityType, pr.Token); err == nil {
			if text, ok := thisLiteralText(value, n); ok {
				literals[pr.Token.Pos] = text
			}
		}
		return pr
	})
	var b strings.Builder
	last := 0
	lex := NewLexer(query)
	for {
		tok := lex.Next()
		if tok.Type == TokenEOF {
			break
		}
		if tok.Type != TokenParam || !isThisRef(tok.Value) {
			continue
		}
		text, ok := literals[tok.Pos]
		if !ok {
			return "", false
		}
		b.WriteString(query[last:tok.Pos])
		b.WriteString(text)
		last = tok.Pos + tok.Length
	}
	b.WriteString(query[last:])
	out := b.String()
	if _, err := Parse(out); err != nil {
		return "", false // over the query size limit
	}
	return out, true
}

// thisLiteralText is the source text that reads back as exactly value, which
// binds as n.
func thisLiteralText(value any, n Node) (string, bool) {
	var text string
	switch v := value.(type) {
	case uint:
		return strconv.FormatUint(uint64(v), 10), true
	case bool:
		return strconv.FormatBool(v), true
	case float64:
		text = strconv.FormatFloat(v, 'f', -1, 64)
		tok := NewLexer(text).Next()
		return text, tok.Type == TokenNumber && tok.Length == len(text)
	case string:
		if _, isNumber := n.(*NumberLiteral); isNumber {
			return strings.TrimSpace(v), true
		}
		text = `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(v) + `"`
		tok := NewLexer(text).Next()
		return text, tok.Type == TokenString && tok.Value == v && tok.Length == len(text)
	}
	return "", false
}
