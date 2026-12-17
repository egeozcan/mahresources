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
//   - every pinned writer calls lockGroupTreeMutation( (or its bounded form) itself;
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
				if !strings.Contains(body, "lockGroupTreeMutation(") && !strings.Contains(body, "lockGroupTreeMutationBounded(") {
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

// TestNoteAndResourceOwnerWritersTakeTheTreeLock pins the follow-up to #113
// (R3-1 in #222): a write that places a note or a resource in a group (an
// owner set or clear) is judged against where that group sits, so on Postgres
// it takes the group tree lock in shared mode (lockGroupTreeShared), and a
// group move, merge or delete in flight commits before the write reads the
// tree. Like UpdateGroup it takes the lock only when the owner changes, reads
// the stored owner again under it, and a save that keeps the owner writes no
// owner column. SQLite serialises writers and cannot show the race, so only
// this check and the _Postgres tests in application_context
// (owner_tree_lock_scope_pg_test.go) see it.
//
// Three checks, over *MahresourcesContext methods in application_context:
//   - writeNote (CreateOrUpdateNote's transaction) and EditResource have an
//     `if ownerChanged { ... }` branch that starts with the shared tree lock
//     followed by a storedOwner() re-read, and leave "OwnerId" out of the save
//     when the owner is unchanged; CreateNoteApp, which calls writeNote inside
//     a transaction of its own, takes the shared lock as that transaction's
//     first statement (checkSharedTreeLockFirstInTransaction);
//   - massEdit takes the shared lock (its note and resource owner op);
//   - every other method whose comment-stripped body writes notes.owner_id or
//     resources.owner_id takes the exclusive tree lock itself (which also
//     excludes placements) or is exempted with a reason.
//
// Not covered: resource creates (upload, local and remote add, version fork,
// crop and the other derived resources) place a new resource by the request's
// allow-list snapshot, as CreateGroup places a new group, which
// docs/architecture/authentication-and-roles.md accepts; group import's note
// and resource GUID merge is refused to group-limited principals at the route.
func TestNoteAndResourceOwnerWritersTakeTheTreeLock(t *testing.T) {
	gated := map[string]bool{"writeNote": true, "EditResource": true}
	pinned := map[string]bool{"writeNote": true, "EditResource": true, "massEdit": true, "CreateNoteApp": true}
	// Methods whose transaction must take the shared lock before anything
	// else it does (sharedTreeLockFirstProblems).
	lockFirst := map[string]bool{"CreateNoteApp": true}
	exempt := map[string]string{
		"deleteGroupInTransaction": "group delete helper that re-owns the deleted group's notes and resources; its callers (DeleteGroup, BulkDeleteGroups, MergeGroups) take the exclusive tree lock first",
	}
	signatures := [][]string{
		{"UPDATE notes SET owner_id"},
		{"UPDATE resources SET owner_id"},
		{"models.Note{}", `Update("owner_id"`},
		{"models.Resource{}", `Update("owner_id"`},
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
				if !strings.Contains(body, "lockGroupTreeShared(") && !strings.Contains(body, "lockGroupTreeSharedBounded(") {
					t.Errorf("%s (%s) changes a note or resource owner but does not call lockGroupTreeShared.\n"+
						"Take the shared tree lock before any row is locked (see group_tree_lock.go).", fname, name)
				}
				if gated[fname] {
					checkOwnerChangeTakesSharedTreeLock(t, fn, name)
				}
				if lockFirst[fname] {
					for _, p := range sharedTreeLockFirstProblems(fn) {
						t.Errorf("%s (%s): %s", fname, name, p)
					}
				}
				continue
			}
			if _, ok := exempt[fname]; ok {
				continue
			}
			if strings.Contains(body, "lockGroupTreeMutation(") {
				continue // the exclusive lock excludes every placement too
			}
			for _, sig := range signatures {
				if containsAll(body, sig) {
					t.Errorf("%s (%s) contains %q, which changes a note or resource owner, but takes no tree lock and "+
						"is neither pinned nor exempted.\nTake lockGroupTreeShared and pin it here, or exempt it with a reason.",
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
		t.Errorf("pinned note and resource owner writers not found in application_context (renamed? update this list): %v", missing)
	}
}

// checkOwnerChangeTakesSharedTreeLock requires, somewhere in fn, an
// `if ownerChanged { ... }` whose first two statements take the shared tree
// lock and re-read the stored owner, and a branch on ownerChanged that leaves
// the "OwnerId" column out of the save when the owner is unchanged.
func checkOwnerChangeTakesSharedTreeLock(t *testing.T, fn *ast.FuncDecl, file string) {
	t.Helper()
	isIdent := func(e ast.Expr, name string) bool {
		id, ok := e.(*ast.Ident)
		return ok && id.Name == name
	}
	hasOwnerIDLit := func(n ast.Node) bool {
		if n == nil {
			return false
		}
		hit := false
		ast.Inspect(n, func(n ast.Node) bool {
			if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING && lit.Value == `"OwnerId"` {
				hit = true
			}
			return !hit
		})
		return hit
	}
	locks, omits := false, false
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		ifStmt, ok := n.(*ast.IfStmt)
		if !ok {
			return true
		}
		if isIdent(ifStmt.Cond, "ownerChanged") {
			list := ifStmt.Body.List
			if len(list) >= 2 && isSharedTreeLockStmt(list[0]) && callsFunc(list[1], "storedOwner") {
				locks = true
			}
			if hasOwnerIDLit(ifStmt.Else) {
				omits = true
			}
		}
		if not, ok := ifStmt.Cond.(*ast.UnaryExpr); ok && not.Op == token.NOT && isIdent(not.X, "ownerChanged") && hasOwnerIDLit(ifStmt.Body) {
			omits = true
		}
		return true
	})
	if !locks {
		t.Errorf("%s (%s) must have an `if ownerChanged { ... }` branch that starts with the shared tree lock "+
			"(`if err := ctx.lockGroupTreeSharedBounded(...); err != nil { ... }`) followed by a `storedOwner()` re-read.\n"+
			"An owner change (a clear included) must judge the tree under the lock.", fn.Name.Name, file)
	}
	if !omits {
		t.Errorf("%s (%s) must leave \"OwnerId\" out of its save when the owner is unchanged (a branch on ownerChanged).\n"+
			"A save that took no tree lock must not write the owner it read back over a concurrent re-own.", fn.Name.Name, file)
	}
}

// isSharedTreeLockStmt reports whether stmt is
// `if err := <x>.lockGroupTreeShared(...); ...` or its bounded form.
func isSharedTreeLockStmt(stmt ast.Stmt) bool {
	ifStmt, ok := stmt.(*ast.IfStmt)
	if !ok {
		return false
	}
	assign, ok := ifStmt.Init.(*ast.AssignStmt)
	if !ok || len(assign.Rhs) != 1 {
		return false
	}
	call, ok := assign.Rhs[0].(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	return ok && (sel.Sel.Name == "lockGroupTreeShared" || sel.Sel.Name == "lockGroupTreeSharedBounded")
}

// sharedTreeLockFirstProblems checks that every function literal fn passes to
// a WithTransaction call starts with the shared tree lock taken on the
// transaction's own handle: `if err := <tx>.lockGroupTreeSharedBounded(<tx>.db);
// ...` (or lockGroupTreeShared), <tx> being the literal's parameter. A
// statement ahead of the lock could read the tree, or run a hook, before the
// transaction is ordered behind a group move, merge or delete in flight.
//
// The only statements allowed ahead of it are these two, which install the
// transaction's deferred after-hooks and touch no database:
//   - `<tx>.deferredHooks = <identifier or nil>`;
//   - `if <tx>.deferredHooks == nil { <tx>.deferredHooks = <identifier> }`
//     (no init, no else, and only such assignments in the body).
//
// It reports a problem when fn has no such literal at all.
func sharedTreeLockFirstProblems(fn *ast.FuncDecl) []string {
	var problems []string
	literals := 0
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "WithTransaction" {
			return true
		}
		for _, arg := range call.Args {
			lit, ok := arg.(*ast.FuncLit)
			if !ok {
				continue
			}
			literals++
			if p := sharedTreeLockFirstProblem(lit); p != "" {
				problems = append(problems, p)
			}
		}
		return true
	})
	if literals == 0 {
		problems = append(problems, "has no function literal passed to WithTransaction; the check expects the transaction body inline")
	}
	return problems
}

// sharedTreeLockFirstProblem is sharedTreeLockFirstProblems for one
// transaction body; it returns "" when the body is in order.
func sharedTreeLockFirstProblem(lit *ast.FuncLit) string {
	params := lit.Type.Params.List
	if len(params) != 1 || len(params[0].Names) != 1 {
		return "its transaction body must take the transaction's context as its one parameter"
	}
	tx := params[0].Names[0].Name
	isTxField := func(e ast.Expr, field string) bool {
		sel, ok := e.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != field {
			return false
		}
		id, ok := sel.X.(*ast.Ident)
		return ok && id.Name == tx
	}
	isHookInstall := func(stmt ast.Stmt) bool {
		a, ok := stmt.(*ast.AssignStmt)
		if !ok || a.Tok != token.ASSIGN || len(a.Lhs) != 1 || len(a.Rhs) != 1 || !isTxField(a.Lhs[0], "deferredHooks") {
			return false
		}
		_, ok = a.Rhs[0].(*ast.Ident)
		return ok
	}
	isGuardedHookInstall := func(stmt ast.Stmt) bool {
		ifStmt, ok := stmt.(*ast.IfStmt)
		if !ok || ifStmt.Init != nil || ifStmt.Else != nil || len(ifStmt.Body.List) == 0 {
			return false
		}
		cond, ok := ifStmt.Cond.(*ast.BinaryExpr)
		if !ok || cond.Op != token.EQL || !isTxField(cond.X, "deferredHooks") {
			return false
		}
		if id, ok := cond.Y.(*ast.Ident); !ok || id.Name != "nil" {
			return false
		}
		for _, s := range ifStmt.Body.List {
			if !isHookInstall(s) {
				return false
			}
		}
		return true
	}
	isLockOnTx := func(stmt ast.Stmt) bool {
		if !isSharedTreeLockStmt(stmt) {
			return false
		}
		call := stmt.(*ast.IfStmt).Init.(*ast.AssignStmt).Rhs[0].(*ast.CallExpr)
		recv, ok := call.Fun.(*ast.SelectorExpr).X.(*ast.Ident)
		return ok && recv.Name == tx && len(call.Args) == 1 && isTxField(call.Args[0], "db")
	}
	for _, stmt := range lit.Body.List {
		if isLockOnTx(stmt) {
			return ""
		}
		if isHookInstall(stmt) || isGuardedHookInstall(stmt) {
			continue
		}
		return "its transaction must take the shared tree lock " +
			"(`if err := " + tx + ".lockGroupTreeSharedBounded(" + tx + ".db); err != nil { ... }`) before any other statement; " +
			"only installing " + tx + ".deferredHooks may precede it (see sharedTreeLockFirstProblems)"
	}
	return "its transaction never takes the shared tree lock on " + tx + ".db"
}

func TestSharedTreeLockFirstFixtures(t *testing.T) {
	wrap := func(body string) string {
		return `package p
func (ctx *MahresourcesContext) CreateNoteApp(in X) error {
	hooks := &deferredPluginHooks{}
	return ctx.WithTransaction(func(tx *MahresourcesContext) error {
` + body + `
		return nil
	})
}`
	}
	const lock = `		if err := tx.lockGroupTreeSharedBounded(tx.db); err != nil {
			return err
		}
`
	const guardedInstall = `		if tx.deferredHooks == nil {
			tx.deferredHooks = hooks
		}
`
	firstFunc := func(t *testing.T, src string) *ast.FuncDecl {
		_, f := parseSource(t, "x.go", src)
		for _, d := range f.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok {
				return fn
			}
		}
		t.Fatal("no function in fixture")
		return nil
	}
	good := map[string]string{
		"the lock first":                    wrap(lock + `		tx.db.First(&n, 1)`),
		"a guarded hook install, then lock": wrap(guardedInstall + lock + `		tx.db.First(&n, 1)`),
		"a plain hook install, then lock": wrap(`		tx.deferredHooks = hooks
` + lock),
	}
	for name, src := range good {
		t.Run("passes "+name, func(t *testing.T) {
			if got := sharedTreeLockFirstProblems(firstFunc(t, src)); len(got) != 0 {
				t.Fatalf("flagged an ordered transaction: %v\n%s", got, src)
			}
		})
	}
	bad := map[string]string{
		"a query before the lock": wrap(guardedInstall + `		var n Note
		if err := tx.db.First(&n, 1).Error; err != nil {
			return err
		}
` + lock),
		"a before-hook loop before the lock": wrap(guardedInstall + `		for _, g := range grants {
			if err := ctx.prepareGroupCreate(g); err != nil {
				return err
			}
		}
` + lock),
		"a call inside the hook guard": wrap(`		if tx.deferredHooks == nil {
			tx.deferredHooks = hooks
			tx.db.Exec("SELECT 1")
		}
` + lock),
		"the hook guard with an init": wrap(`		if err := tx.db.Exec("SELECT 1").Error; tx.deferredHooks == nil {
			tx.deferredHooks = hooks
		}
` + lock),
		"a hook install from a call": wrap(`		tx.deferredHooks = newHooks(tx.db)
` + lock),
		"the lock on the outer handle": wrap(`		if err := ctx.lockGroupTreeSharedBounded(ctx.db); err != nil {
			return err
		}
`),
		"no lock": wrap(guardedInstall + `		tx.db.First(&n, 1)`),
		"no transaction literal": `package p
func (ctx *MahresourcesContext) CreateNoteApp(in X) error { return ctx.WithTransaction(body) }`,
	}
	for name, src := range bad {
		t.Run("flags "+name, func(t *testing.T) {
			if got := sharedTreeLockFirstProblems(firstFunc(t, src)); len(got) == 0 {
				t.Fatalf("expected a problem in:\n%s", src)
			}
		})
	}
}
