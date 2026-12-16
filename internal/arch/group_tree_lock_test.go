package arch

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// TestGroupOwnerWritersTakeTheTreeLock pins the rest of #113: every write that
// changes groups.owner_id is a re-parent (a clear is a re-parent to the root)
// and must take lockGroupTreeMutation. On Postgres a writer without it lets a
// stale scoped re-parent queue on the group's row behind the uncommitted
// change and overwrite it once it commits. SQLite serialises writers and
// cannot show the race, and lockGroupTreeMutation is a no-op there, so only
// this check and the _Postgres tests in application_context
// (subtree_scope_writes_pg_test.go, group_reparent_scope_pg_test.go) see it.
//
// Two checks, over comment-stripped bodies of *MahresourcesContext methods in
// application_context:
//   - every pinned writer calls lockGroupTreeMutation( itself;
//   - every other method whose body writes groups.owner_id, or calls the group
//     delete helper (which re-owns the deleted group's children), is pinned or
//     exempted with a reason.
func TestGroupOwnerWritersTakeTheTreeLock(t *testing.T) {
	pinned := map[string]bool{
		"UpdateGroup":      true,
		"MergeGroups":      true,
		"massEdit":         true, // the group owner op, set or clear
		"DeleteGroup":      true,
		"BulkDeleteGroups": true,
	}
	exempt := map[string]string{
		"deleteGroupInTransaction": "delete helper; its callers (DeleteGroup, BulkDeleteGroups, MergeGroups) take the lock first",
	}
	signatures := [][]string{
		{"UPDATE groups SET owner_id"},
		{"models.Group{}", `Update("owner_id"`},
		{"deleteGroupInTransaction("},
	}

	dir := filepath.Join(moduleRoot(t), "application_context")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read application_context: %v", err)
	}
	fset := token.NewFileSet()
	found := map[string]bool{}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		path := filepath.Join(dir, name)
		file, parseErr := parser.ParseFile(fset, path, nil, parser.ParseComments)
		if parseErr != nil {
			t.Fatalf("parse %s: %v", path, parseErr)
		}
		stripped := stripGoComments(readFileForGate(t, path))
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil || !isContextMethod(fn) {
				continue
			}
			fname := fn.Name.Name
			body := roleGuardSlice(t, fset, stripped, fn)
			if pinned[fname] {
				found[fname] = true
				if !strings.Contains(body, "lockGroupTreeMutation(") {
					t.Errorf("%s (%s) changes groups.owner_id but does not call lockGroupTreeMutation.\n"+
						"Take the tree lock before any group row is read (see group_tree_lock.go).", fname, name)
				}
				continue
			}
			if _, ok := exempt[fname]; ok {
				continue
			}
			for _, sig := range signatures {
				if containsAll(body, sig) {
					t.Errorf("%s (%s) contains %q, which changes groups.owner_id, but is neither pinned as a "+
						"tree-lock writer nor exempted.\nTake lockGroupTreeMutation and pin it here, or exempt it with a reason.",
						fname, name, sig)
					break
				}
			}
		}
	}

	var missing []string
	for fname := range pinned {
		if !found[fname] {
			missing = append(missing, fname)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("pinned tree-lock writers not found in application_context (renamed? update this list): %v", missing)
	}
}
