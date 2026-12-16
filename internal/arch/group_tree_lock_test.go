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

// TestGroupImportOwnerWritersTakeTheTreeLock is the groupio half of the same
// pin. Group import re-parents an existing group on a GUID merge or replace,
// and groupio cannot import application_context, so the lock arrives as
// Deps.LockGroupTree and the facade wires it to lockGroupTreeMutation. Three
// checks over comment-stripped bodies:
//   - the facade passes LockGroupTree: ctx.lockGroupTreeMutation;
//   - updateGroupRow takes the lock in a transaction, and mergeGroup and
//     replaceGroup write through it and never update the row directly;
//   - any other groupio function that writes an "owner_id" is exempted with a
//     reason (a new one fails until it is pinned or exempted).
func TestGroupImportOwnerWritersTakeTheTreeLock(t *testing.T) {
	root := moduleRoot(t)

	facade := stripGoComments(readFileForGate(t, filepath.Join(root, "application_context", "groupio_facade.go")))
	if !strings.Contains(facade, "LockGroupTree: ctx.lockGroupTreeMutation") {
		t.Error("groupioDeps must pass LockGroupTree: ctx.lockGroupTreeMutation, or the import re-parents groups without the tree lock")
	}

	viaHelper := map[string]bool{"mergeGroup": true, "replaceGroup": true}
	exempt := map[string]string{
		"mergeResource":   "writes resources.owner_id, not groups.owner_id",
		"replaceResource": "writes resources.owner_id, not groups.owner_id",
		"mergeNote":       "writes notes.owner_id, not groups.owner_id",
		"replaceNote":     "writes notes.owner_id, not groups.owner_id",
	}

	dir := filepath.Join(root, "groupio")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read groupio: %v", err)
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
			if !ok || fn.Body == nil {
				continue
			}
			fname := fn.Name.Name
			body := roleGuardSlice(t, fset, stripped, fn)
			switch {
			case fname == "updateGroupRow":
				found[fname] = true
				if !strings.Contains(body, "lockGroupTree(") || !strings.Contains(body, ".Transaction(") {
					t.Errorf("updateGroupRow (%s) must take lockGroupTree inside its own transaction before writing the row", name)
				}
			case viaHelper[fname]:
				found[fname] = true
				if !strings.Contains(body, "updateGroupRow(") || strings.Contains(body, "Model(existing).Updates(") {
					t.Errorf("%s (%s) re-parents an existing group and must write it through updateGroupRow, never directly", fname, name)
				}
			default:
				if _, ok := exempt[fname]; ok {
					continue
				}
				if strings.Contains(body, `"owner_id"`) {
					t.Errorf("%s (%s) writes an owner_id but is neither a pinned group-tree writer nor exempted.\n"+
						"If it changes groups.owner_id, route it through updateGroupRow; otherwise exempt it with a reason.", fname, name)
				}
			}
		}
	}
	for _, want := range []string{"updateGroupRow", "mergeGroup", "replaceGroup"} {
		if !found[want] {
			t.Errorf("%s not found in groupio (renamed? update this test)", want)
		}
	}
}

// TestGroupTreeLockTakesUserManagementLockFirst pins the global advisory order
// (user-management, then tree, then rows) at its single source: no transaction
// may hold the tree lock without the user-management lock, or a plugin
// transaction running UpdateGroup then DeleteGroup deadlocks (40P01) against a
// standalone delete. lockGroupTreeMutation must call lockUserManagementMutation
// before it executes the tree advisory lock.
func TestGroupTreeLockTakesUserManagementLockFirst(t *testing.T) {
	src, err := os.ReadFile(filepath.Join(moduleRoot(t), "application_context", "group_tree_lock.go"))
	if err != nil {
		t.Fatal(err)
	}
	file, err := parser.ParseFile(token.NewFileSet(), "group_tree_lock.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "lockGroupTreeMutation" {
			continue
		}
		body := string(src[fn.Body.Pos()-1 : fn.Body.End()-1])
		um := strings.Index(body, "lockUserManagementMutation(")
		tree := strings.Index(body, "pg_advisory_xact_lock(")
		if um < 0 || tree < 0 || um > tree {
			t.Fatal("lockGroupTreeMutation must take lockUserManagementMutation before the tree advisory lock")
		}
		return
	}
	t.Fatal("lockGroupTreeMutation not found")
}
