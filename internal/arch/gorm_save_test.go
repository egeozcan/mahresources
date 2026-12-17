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
// No type in this module declares a Save method, so any call of a method
// named Save with one argument is GORM's. saveExisting is the one caller.
func TestNoGormSaveInProductionCode(t *testing.T) {
	root := moduleRoot(t)
	allowed := map[string]string{
		filepath.Join("application_context", "save_existing.go") + ":saveExisting": "Save's update path with Select(\"*\"), which turns the insert fallback off",
	}
	used := map[string]bool{}
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case "node_modules", ".git", "e2e", "docs-site", "public":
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
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok || len(call.Args) != 1 {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || sel.Sel.Name != "Save" {
					return true
				}
				key := rel + ":" + fn.Name.Name
				if _, ok := allowed[key]; ok {
					used[key] = true
					return true
				}
				t.Errorf("%s: %s calls GORM's Save, which inserts a row again when it was deleted under the write.\n"+
					"Use Create for a new row, saveExisting for one read earlier, or Clauses(clause.OnConflict{...}).Create for an upsert.",
					fset.Position(call.Pos()), fn.Name.Name)
				return true
			})
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}
	for key, why := range allowed {
		if !used[key] {
			t.Errorf("%s is allowed to call Save (%s) but no longer does; drop the entry", key, why)
		}
	}
}
