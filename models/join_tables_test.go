package models

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func openJoinTablesTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "join.db")), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	return db
}

// manyToManyTagsInSource returns every join table named by a `many2many:` struct
// tag in this package's non-test source, so a join table added on any model is
// checked, not only one on a model the enumeration already walks.
func manyToManyTagsInSource(t *testing.T) map[string]bool {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatalf("glob: %v", err)
	}
	found := map[string]bool{}
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			field, ok := n.(*ast.Field)
			if !ok || field.Tag == nil {
				return true
			}
			// Read the tag as GORM does: decode the Go literal (raw or
			// interpreted), then parse the gorm settings with GORM's own
			// parser, whose keys are case-insensitive (Many2Many: counts).
			lit, err := strconv.Unquote(field.Tag.Value)
			if err != nil {
				t.Fatalf("%s: decode tag %s: %v", fset.Position(field.Tag.Pos()), field.Tag.Value, err)
			}
			settings := schema.ParseTagSetting(reflect.StructTag(lit).Get("gorm"), ";")
			if v := settings["MANY2MANY"]; v != "" {
				found[v] = true
			}
			return true
		})
	}
	return found
}

// Every join table the models declare is enumerated, and nothing else is.
func TestManyToManyJoinTablesCoversEveryDeclaredJoinTable(t *testing.T) {
	tables, err := ManyToManyJoinTables(openJoinTablesTestDB(t))
	if err != nil {
		t.Fatalf("ManyToManyJoinTables: %v", err)
	}
	var got []string
	for _, jt := range tables {
		got = append(got, jt.Name)
	}
	var want []string
	for name := range manyToManyTagsInSource(t) {
		want = append(want, name)
	}
	sort.Strings(want)
	if len(want) == 0 {
		t.Fatal("found no many2many tags in the models source; the scan is broken")
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ManyToManyJoinTables = %v, want every declared join table %v", got, want)
	}
}

// Each join table names the column on each side and the row it points at,
// including a table that joins a model to itself.
func TestManyToManyJoinTablesNamesBothSides(t *testing.T) {
	tables, err := ManyToManyJoinTables(openJoinTablesTestDB(t))
	if err != nil {
		t.Fatalf("ManyToManyJoinTables: %v", err)
	}
	byName := map[string]JoinTable{}
	for _, jt := range tables {
		byName[jt.Name] = jt
	}
	cases := map[string][2]JoinColumn{
		"group_related_groups": {
			{Column: "group_id", RefTable: "groups", RefColumn: "id"},
			{Column: "related_group_id", RefTable: "groups", RefColumn: "id"},
		},
		"resource_notes": {
			{Column: "note_id", RefTable: "notes", RefColumn: "id"},
			{Column: "resource_id", RefTable: "resources", RefColumn: "id"},
		},
		"resource_tags": {
			{Column: "resource_id", RefTable: "resources", RefColumn: "id"},
			{Column: "tag_id", RefTable: "tags", RefColumn: "id"},
		},
	}
	for name, want := range cases {
		jt, ok := byName[name]
		if !ok {
			t.Errorf("%s not enumerated", name)
			continue
		}
		if jt.Columns != want {
			t.Errorf("%s columns = %+v, want %+v", name, jt.Columns, want)
		}
	}
}
