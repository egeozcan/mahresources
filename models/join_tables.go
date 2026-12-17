package models

import (
	"fmt"
	"sort"

	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

// JoinTable is a many2many join table: two columns, each pointing at a row of
// another table.
type JoinTable struct {
	Name string
	// Columns is sorted by column name.
	Columns [2]JoinColumn
}

// JoinColumn is one side of a JoinTable: the join table's column, and the
// table and key column of the row it points at.
type JoinColumn struct {
	Column    string
	RefTable  string
	RefColumn string
}

// joinTableRoots are the models the walk in ManyToManyJoinTables starts from.
// Every relationship reachable from them is followed, so a join table declared
// on any model they reach is found. TestManyToManyJoinTablesCoversEveryDeclaredJoinTable
// fails when a `many2many:` tag in this package is not reached.
var joinTableRoots = []any{&Resource{}, &Note{}, &Group{}, &Tag{}}

// ManyToManyJoinTables returns every many2many join table of the models,
// sorted by name, read from their GORM schemas rather than listed by hand.
// On Postgres the migrations create no foreign keys on these tables (see #124
// in PR #222), so a row can outlive the row on either side; a SQLite join table
// created by GORM has ON DELETE CASCADE foreign keys. DeleteDanglingJoinRows
// uses this list to find such rows.
func ManyToManyJoinTables(db *gorm.DB) ([]JoinTable, error) {
	found := map[string]JoinTable{}
	seen := map[string]bool{}
	var walk func(s *schema.Schema) error
	walk = func(s *schema.Schema) error {
		if seen[s.Table] {
			return nil
		}
		seen[s.Table] = true
		for _, rel := range s.Relationships.Relations {
			if rel.JoinTable != nil {
				jt, err := joinTableOf(rel)
				if err != nil {
					return err
				}
				if prev, ok := found[jt.Name]; ok && prev != jt {
					return fmt.Errorf("join table %s is declared with different columns: %+v and %+v", jt.Name, prev.Columns, jt.Columns)
				}
				found[jt.Name] = jt
			}
			if err := walk(rel.FieldSchema); err != nil {
				return err
			}
		}
		return nil
	}
	for _, root := range joinTableRoots {
		stmt := &gorm.Statement{DB: db}
		if err := stmt.Parse(root); err != nil {
			return nil, fmt.Errorf("parse %T: %w", root, err)
		}
		if err := walk(stmt.Schema); err != nil {
			return nil, err
		}
	}
	tables := make([]JoinTable, 0, len(found))
	for _, jt := range found {
		tables = append(tables, jt)
	}
	sort.Slice(tables, func(i, j int) bool { return tables[i].Name < tables[j].Name })
	return tables, nil
}

func joinTableOf(rel *schema.Relationship) (JoinTable, error) {
	jt := JoinTable{Name: rel.JoinTable.Table}
	if len(rel.References) != 2 {
		return jt, fmt.Errorf("join table %s has %d key columns, want 2", jt.Name, len(rel.References))
	}
	for i, ref := range rel.References {
		jt.Columns[i] = JoinColumn{
			Column:    ref.ForeignKey.DBName,
			RefTable:  ref.PrimaryKey.Schema.Table,
			RefColumn: ref.PrimaryKey.DBName,
		}
	}
	if jt.Columns[0].Column > jt.Columns[1].Column {
		jt.Columns[0], jt.Columns[1] = jt.Columns[1], jt.Columns[0]
	}
	return jt, nil
}
