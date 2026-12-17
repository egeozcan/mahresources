package arch

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// TestNoGormSaveInProductionCode keeps GORM's Save out of production code.
//
// On a row that has a primary key, Save runs an UPDATE, and when the UPDATE
// matches no row it falls back to INSERT ... ON CONFLICT DO UPDATE. A row
// deleted while a writer held it (a tag deleted under UpdateTag, a block under
// UpdateBlockState, a preview under EditResource's preloaded associations)
// therefore came back under its old id, and the delete was silently undone. A
// write now says which of three things it means:
//
//   - a new row: Create;
//   - a row read earlier: saveExisting (application_context/save_existing.go),
//     which is Save's update with the fallback turned off and reports a row
//     that is gone as gorm.ErrRecordNotFound;
//   - an insert-or-overwrite: Clauses(clause.OnConflict{...}).Create.
//
// The check is syntactic: every selector named Save anywhere in a non-test
// file is GORM's, whether it is called (with any number of arguments), taken
// as a method value (save := db.Save), or sits in a package-level initializer
// or a func literal. That holds because no type or package in this module
// declares a method, field or function named Save; one that did would have to
// be renamed, or this check taught to tell the two apart. The one exemption is
// a single direct call X.Save(value) inside saveExisting in
// application_context/save_existing.go.
func TestNoGormSaveInProductionCode(t *testing.T) {
	root := moduleRoot(t)
	used := map[string]int{}
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case "node_modules", ".git", ".worktrees", "vendor", "e2e", "docs-site", "public":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		for _, v := range gormSaveViolations(rel, file, gormSaveAllowed, used) {
			t.Errorf("%s: %s uses GORM's Save, which inserts a row again when it was deleted under the write.\n"+
				"Use Create for a new row, saveExisting for one read earlier, or Clauses(clause.OnConflict{...}).Create for an upsert.",
				fset.Position(v.pos), v.where)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}
	for key, why := range gormSaveAllowed {
		if used[key] == 0 {
			t.Errorf("%s is allowed to call Save (%s) but no longer does; drop the entry", key, why)
		}
	}
}

// gormSaveAllowed maps "<file relative to the module root>:<func>" to why that
// function may call Save. Each entry covers one direct call X.Save(value).
var gormSaveAllowed = map[string]string{
	filepath.Join("application_context", "save_existing.go") + ":saveExisting": "Save's update path with Select(\"*\"), which turns the insert fallback off",
}

type gormSaveViolation struct {
	pos   token.Pos
	where string // the enclosing function, or "a package-level declaration"
}

// gormSaveViolations reports every selector named Save in file, which is at
// rel relative to the module root. The first direct one-argument call inside a
// function allowed lists is exempt and counted in used; anything else there (a
// second call, a method value) is reported like a use anywhere else.
func gormSaveViolations(rel string, file *ast.File, allowed map[string]string, used map[string]int) []gormSaveViolation {
	// The selectors that are the callee of a one-argument call.
	directCall := map[*ast.SelectorExpr]bool{}
	var sels []*ast.SelectorExpr
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CallExpr:
			if sel, ok := n.Fun.(*ast.SelectorExpr); ok && len(n.Args) == 1 {
				directCall[sel] = true
			}
		case *ast.SelectorExpr:
			if n.Sel.Name == "Save" {
				sels = append(sels, n)
			}
		}
		return true
	})
	var out []gormSaveViolation
	for _, sel := range sels {
		where := "a package-level declaration"
		fnName := ""
		for _, decl := range file.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Pos() <= sel.Pos() && sel.End() <= fn.End() {
				fnName = fn.Name.Name
				where = fnName
				break
			}
		}
		if fnName != "" && directCall[sel] {
			key := rel + ":" + fnName
			if _, ok := allowed[key]; ok && used[key] == 0 {
				used[key]++
				continue
			}
		}
		out = append(out, gormSaveViolation{pos: sel.Pos(), where: where})
	}
	return out
}

func TestGormSaveViolationsFixtures(t *testing.T) {
	helperFile := filepath.Join("application_context", "save_existing.go")
	otherFile := filepath.Join("application_context", "tag_context.go")
	cases := []struct {
		name string
		rel  string
		src  string
		want int // violations
	}{
		{"call in a func body", otherFile, `package p
func f(db DB, x T) { db.Save(&x) }`, 1},
		{"call with two arguments", otherFile, `package p
func f(db DB, x T) { db.Save(&x, 1) }`, 1},
		{"chained call", otherFile, `package p
func f(db DB, x T) { db.Model(&x).Save(&x) }`, 1},
		{"package-level initializer", otherFile, `package p
var _ = db.Save(&x)`, 1},
		{"method value", otherFile, `package p
func f(db DB, x T) { save := db.Save; save(&x) }`, 1},
		{"package-level method value", otherFile, `package p
var save = db.Save`, 1},
		{"inside a func literal", otherFile, `package p
func f(db DB, x T) { g := func() { db.Save(&x) }; g() }`, 1},
		{"func literal in a package-level var", otherFile, `package p
var g = func() { db.Save(&x) }`, 1},
		{"saveExisting in another file", otherFile, `package p
func saveExisting(db DB, v any) error { return db.Select("*").Save(v).Error }`, 1},
		{"other func in the helper's file", helperFile, `package p
func other(db DB, v any) { db.Save(v) }`, 1},
		{"second call in saveExisting", helperFile, `package p
func saveExisting(db DB, v any) error { db.Save(v); return db.Select("*").Save(v).Error }`, 1},
		{"method value in saveExisting", helperFile, `package p
func saveExisting(db DB, v any) error { save := db.Save; return save(v).Error }`, 1},

		{"the helper's call", helperFile, `package p
func saveExisting(db DB, v any) error { return db.Select("*").Save(v).Error }`, 0},
		{"function named SaveAll", otherFile, `package p
func SaveAll() {}
func f(db DB) { SaveAll(); db.SaveAll(1) }`, 0},
		{"local var named save", otherFile, `package p
func f(save func(int)) { save(1) }`, 0},
		{"unqualified identifier Save", otherFile, `package p
func Save(int) {}
func f() { Save(1) }`, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, tc.rel, tc.src, 0)
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			used := map[string]int{}
			got := gormSaveViolations(tc.rel, file, gormSaveAllowed, used)
			if len(got) != tc.want {
				var at []string
				for _, v := range got {
					at = append(at, fset.Position(v.pos).String()+" in "+v.where)
				}
				t.Errorf("got %d violations %v, want %d", len(got), at, tc.want)
			}
			if tc.name == "the helper's call" && used[helperFile+":saveExisting"] != 1 {
				t.Errorf("the helper's call was not counted as the allowed use: %v", used)
			}
		})
	}
}
