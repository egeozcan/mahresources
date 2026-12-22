package mrql

import (
	"fmt"
	"slices"
	"strings"
)

// Table columns: every MRQL field of an entity is a column under the name a
// query gives it, plus "type", "<relation>.count" and "meta.<path>". The names
// come from the field lists in fields.go, so a new field is a column at once.

// MaxColumns is the most columns one table shows.
const MaxColumns = 12

// ColumnKind says what a column's cells hold.
type ColumnKind int

const (
	ColumnValue  ColumnKind = iota // a field of the row itself
	ColumnDate                     // a date and time field
	ColumnRecord                   // the name of one related record: owner, category, noteType
	ColumnList                     // the names of a relation's entities
	ColumnCount                    // how many a relation holds: tags.count
	ColumnMeta                     // a Meta value; Field is the path after "meta."
	ColumnType                     // resource, note or group
)

// Column is one parsed column.
type Column struct {
	Name  string // as written, e.g. "tags.count"
	Field string // the MRQL field, e.g. "tags"; for ColumnMeta the Meta path
	Kind  ColumnKind
}

// notColumns are fields a query can only test.
var notColumns = map[string]bool{"similarImages": true, "shared": true}

// AllEntityTypes are the types a query without `type =` returns.
var AllEntityTypes = []EntityType{EntityResource, EntityNote, EntityGroup}

// FieldOn returns the field the column shows on an entity type, or false when
// that type does not have it. ColumnMeta and ColumnType exist on every type and
// have no field.
func (c Column) FieldOn(entityType EntityType) (FieldDef, bool) {
	if c.Kind == ColumnMeta || c.Kind == ColumnType {
		return FieldDef{}, false
	}
	if c.Kind == ColumnCount {
		return countableRelation(entityType, c.Field)
	}
	return LookupField(entityType, c.Field)
}

// SplitColumns splits a comma-separated column list. It accepts any names; the
// limit and an empty name are errors.
func SplitColumns(spec string) ([]string, error) {
	names := strings.Split(spec, ",")
	if len(names) > MaxColumns {
		return nil, fmt.Errorf("columns= takes at most %d columns, not %d", MaxColumns, len(names))
	}
	for i := range names {
		if names[i] = strings.TrimSpace(names[i]); names[i] == "" {
			return nil, fmt.Errorf("columns= has an empty column name")
		}
	}
	return names, nil
}

// ParseColumns parses a comma-separated column list for a query over types. A
// column has to exist on at least one of them.
func ParseColumns(spec string, types ...EntityType) ([]Column, error) {
	names, err := SplitColumns(spec)
	if err != nil {
		return nil, err
	}
	columns := make([]Column, len(names))
	for i, name := range names {
		column, ok := lookupColumn(name, types)
		if !ok {
			return nil, unknownColumn(name, ColumnNames(types...), "a column is type, meta.<path> or a field of the query: ")
		}
		columns[i] = column
	}
	return columns, nil
}

// SelectColumns parses a column list that picks from the output columns of an
// aggregated query.
func SelectColumns(spec string, available []string) ([]string, error) {
	names, err := SplitColumns(spec)
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		if !slices.Contains(available, name) {
			return nil, unknownColumn(name, available, "this query returns ")
		}
	}
	return names, nil
}

// CheckColumns reports what is wrong with a column list for q.
func CheckColumns(spec string, q *Query) error {
	if aggregated := AggregatedColumns(q); aggregated != nil {
		_, err := SelectColumns(spec, aggregated)
		return err
	}
	_, err := ParseColumns(spec, ColumnTypes(ExtractEntityType(q))...)
	return err
}

// ColumnTypes are the entity types a result of entityType can hold.
func ColumnTypes(entityType EntityType) []EntityType {
	if entityType == EntityUnspecified {
		return AllEntityTypes
	}
	return []EntityType{entityType}
}

func lookupColumn(name string, types []EntityType) (Column, bool) {
	if name == "type" {
		return Column{Name: name, Field: name, Kind: ColumnType}, true
	}
	if path, ok := strings.CutPrefix(name, "meta."); ok {
		for _, part := range strings.Split(path, ".") {
			if part == "" {
				return Column{}, false
			}
		}
		return Column{Name: name, Field: path, Kind: ColumnMeta}, true
	}
	relation, isCount := strings.CutSuffix(name, ".count")
	for _, entityType := range types {
		if isCount {
			if _, ok := countableRelation(entityType, relation); ok {
				return Column{Name: name, Field: relation, Kind: ColumnCount}, true
			}
			continue
		}
		if field, ok := LookupField(entityType, name); ok && !notColumns[name] {
			return Column{Name: name, Field: name, Kind: columnKind(field)}, true
		}
	}
	return Column{}, false
}

// columnKind reads a field's kind off its definition: a foreign key is shown as
// the record it names, any other relation as a list.
func columnKind(field FieldDef) ColumnKind {
	switch {
	case strings.HasSuffix(field.Column, "_id"):
		return ColumnRecord
	case field.Type == FieldRelation:
		return ColumnList
	case field.Type == FieldDateTime:
		return ColumnDate
	}
	return ColumnValue
}

// ColumnNames lists every column of types, in the order of the field lists.
func ColumnNames(types ...EntityType) []string {
	seen := map[string]bool{"type": true}
	names := []string{"type"}
	add := func(name string) {
		if !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	for _, entityType := range types {
		var own []FieldDef
		switch entityType {
		case EntityResource:
			own = resourceFields
		case EntityNote:
			own = noteFields
		case EntityGroup:
			own = groupFields
		}
		for _, fields := range [][]FieldDef{commonFields, own} {
			for _, field := range fields {
				if notColumns[field.Name] {
					continue
				}
				add(field.Name)
				if _, ok := countableRelation(entityType, field.Name); ok {
					add(field.Name + ".count")
				}
			}
		}
	}
	return names
}

func unknownColumn(name string, names []string, list string) error {
	if near := nearestName(name, names); near != "" {
		return fmt.Errorf("%q is not a column; did you mean %q?", name, near)
	}
	return fmt.Errorf("%q is not a column; %s%s", name, list, strings.Join(names, ", "))
}

// nearestName is the name a misspelled one most likely meant: the same letters
// in another case, the start of a path ("owner.name" for owner), or the closest
// spelling within a third of its length. "" when none is close.
func nearestName(name string, names []string) string {
	for _, n := range names {
		if strings.EqualFold(n, name) {
			return n
		}
	}
	if head, _, dotted := strings.Cut(name, "."); dotted && slices.Contains(names, head) {
		return head
	}
	best, bestDistance := "", max(1, len(name)/3)+1
	for _, n := range names {
		if d := editDistance(strings.ToLower(name), strings.ToLower(n), bestDistance); d < bestDistance {
			best, bestDistance = n, d
		}
	}
	return best
}

// editDistance is the Levenshtein distance of a and b, or limit when it is at
// least that much.
func editDistance(a, b string, limit int) int {
	if len(a)-len(b) >= limit || len(b)-len(a) >= limit {
		return limit
	}
	row := make([]int, len(b)+1)
	for j := range row {
		row[j] = j
	}
	for i := 1; i <= len(a); i++ {
		diagonal := row[0]
		row[0] = i
		for j := 1; j <= len(b); j++ {
			cost := diagonal
			if a[i-1] != b[j-1] {
				cost++
			}
			diagonal = row[j]
			row[j] = min(cost, row[j]+1, row[j-1]+1)
		}
	}
	return min(row[len(b)], limit)
}

// RelationLink says where the pairs of a relation are stored: Table holds the
// id of the entity that has the relation in EntityColumn and the id of the
// related row, a row of RelatedTable, in RelatedColumn.
type RelationLink struct {
	Table, EntityColumn         string
	RelatedTable, RelatedColumn string
}

// heldTable returns the table of the rows a relation holds by naming the entity
// as their owner, or "" for a relation that is stored another way.
func heldTable(column string) string {
	if column == "children" {
		return "groups"
	}
	return ownedTables[column]
}

// LookupRelationLink returns the link behind a relation field that lists
// entities. A reference to one record (owner, parent) has none.
func LookupRelationLink(entityType EntityType, field string) (RelationLink, bool) {
	fd, ok := LookupField(entityType, field)
	if !ok || fd.Type != FieldRelation {
		return RelationLink{}, false
	}
	if j, ok := lookupJunction(entityType, fd.Column); ok {
		return RelationLink{j.junctionTable, j.entityCol, j.relatedTable, j.relatedCol}, true
	}
	if table := heldTable(fd.Column); table != "" {
		return RelationLink{table, "owner_id", table, "id"}, true
	}
	return RelationLink{}, false
}
