package arch

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// Plugins cannot touch the note-app tables (docs/plans/2026-12-14-note-apps.md,
// "Edge cases": plugins see visitor input). mah.db offers typed entity functions
// and an MRQL executor, no raw SQL, and nothing in the plugin runtime or the
// adapter behind mah.db may name a note-app model or table or run a raw
// statement, so a function added later that reaches a grant, an approval, the
// published code or a visitor hash fails here.

func TestPluginsCannotReachTheNoteAppTables(t *testing.T) {
	root := moduleRoot(t)
	var files []string
	pluginFiles, err := filepath.Glob(filepath.Join(root, "plugin_system", "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	adapterFiles, err := filepath.Glob(filepath.Join(root, "application_context", "plugin_db_adapter*.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range append(pluginFiles, adapterFiles...) {
		if !strings.HasSuffix(f, "_test.go") {
			files = append(files, f)
		}
	}
	if len(files) < 5 {
		t.Fatalf("found %d plugin runtime files, the glob is wrong", len(files))
	}

	rawVerbs := map[string]bool{"Raw": true, "Exec": true, "Table": true}
	var offenders []string
	for _, path := range files {
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, src, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		rel, _ := filepath.Rel(root, path)
		ast.Inspect(f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.SelectorExpr:
				if id, ok := x.X.(*ast.Ident); ok && id.Name == "models" && noteAppModelNames[x.Sel.Name] {
					offenders = append(offenders, rel+": models."+x.Sel.Name)
				}
				if strings.HasPrefix(x.Sel.Name, "NoteApp") || strings.Contains(x.Sel.Name, "NoteAppGrant") {
					offenders = append(offenders, rel+": ."+x.Sel.Name)
				}
			case *ast.BasicLit:
				if x.Kind == token.STRING {
					s, _ := strconv.Unquote(x.Value)
					if noteAppTableSQL.MatchString(s) || strings.Contains(s, "note_app_") || strings.Contains(s, "app_entries") {
						offenders = append(offenders, rel+": string "+x.Value)
					}
				}
			case *ast.CallExpr:
				if sel, ok := x.Fun.(*ast.SelectorExpr); ok && rawVerbs[sel.Sel.Name] && rel != "" && strings.HasPrefix(rel, "application_context") {
					offenders = append(offenders, rel+": raw statement via ."+sel.Sel.Name)
				}
			}
			return true
		})
	}
	sort.Strings(offenders)
	if len(offenders) > 0 {
		t.Errorf("plugin code reaches note-app storage:\n  %s", strings.Join(offenders, "\n  "))
	}
}
