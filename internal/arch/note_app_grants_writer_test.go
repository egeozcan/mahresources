package arch

import (
	"go/ast"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// The note-app tables decide what a visitor may do. Only the store
// (note_app_store.go) and the dispatcher's context (note_app_context.go) may
// write them, so every change to a grant goes through ReplaceNoteAppGrants's
// state rules (docs/plans/2026-12-14-note-apps.md, guarantee G3).

var noteAppModelNames = map[string]bool{
	"NoteAppGrant": true, "NoteAppPublished": true, "AppEntry": true,
	"NoteAppHealth": true, "NoteAppCheck": true, "NoteAppControl": true,
}

var noteAppWriteVerbs = map[string]bool{
	"Create": true, "CreateInBatches": true, "Save": true, "Update": true,
	"Updates": true, "UpdateColumn": true, "UpdateColumns": true,
	"Delete": true, "Exec": true, "Clauses": true,
}

var noteAppTableSQL = regexp.MustCompile(`(?is)\b(insert\s+into|update|delete\s+from|replace\s+into)\s+"?(note_app_grants|note_app_published|note_app_controls|note_app_health|note_app_checks|app_entries)\b`)

var noteAppWriterFiles = map[string]bool{
	"application_context/note_app_context.go": true,
	"application_context/note_app_store.go":   true,
}

// modelNameOf returns the NoteApp model type named by e, handling
// models.X, &models.X{}, []models.X, []*models.X and new(models.X).
func modelNameOf(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.UnaryExpr:
		return modelNameOf(x.X)
	case *ast.StarExpr:
		return modelNameOf(x.X)
	case *ast.ArrayType:
		return modelNameOf(x.Elt)
	case *ast.CompositeLit:
		return modelNameOf(x.Type)
	case *ast.CallExpr:
		if id, ok := x.Fun.(*ast.Ident); ok && id.Name == "new" && len(x.Args) == 1 {
			return modelNameOf(x.Args[0])
		}
	case *ast.SelectorExpr:
		if id, ok := x.X.(*ast.Ident); ok && id.Name == "models" && noteAppModelNames[x.Sel.Name] {
			return x.Sel.Name
		}
	}
	return ""
}

func unwrapAddr(e ast.Expr) ast.Expr {
	if u, ok := e.(*ast.UnaryExpr); ok {
		return u.X
	}
	return e
}

// noteAppWriteOffenders reports writes to the note-app tables in one file.
func noteAppWriteOffenders(t *testing.T, name, src string) []string {
	_, f := parseSource(t, name, src)
	var out []string
	for _, d := range f.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok || fd.Body == nil {
			continue
		}
		// Local variables (and parameters) typed with a note-app model.
		typed := map[string]string{}
		note := func(names []*ast.Ident, typ ast.Expr) {
			if m := modelNameOf(typ); m != "" {
				for _, n := range names {
					typed[n.Name] = m
				}
			}
		}
		for _, p := range fd.Type.Params.List {
			note(p.Names, p.Type)
		}
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.ValueSpec:
				if x.Type != nil {
					note(x.Names, x.Type)
				}
				for i, v := range x.Values {
					if m := modelNameOf(v); m != "" && i < len(x.Names) {
						typed[x.Names[i].Name] = m
					}
				}
			case *ast.AssignStmt:
				for i, r := range x.Rhs {
					if m := modelNameOf(r); m != "" && i < len(x.Lhs) {
						if id, ok := x.Lhs[i].(*ast.Ident); ok {
							typed[id.Name] = m
						}
					}
				}
			}
			return true
		})
		// chainTargets reports a Model or Table call naming a note-app table
		// anywhere in the db chain cur, written through by verb.
		chainTargets := func(cur ast.Expr, verb string) {
			for {
				c, ok := cur.(*ast.CallExpr)
				if !ok {
					return
				}
				s, ok := c.Fun.(*ast.SelectorExpr)
				if !ok {
					return
				}
				if s.Sel.Name == "Model" || s.Sel.Name == "Table" {
					for _, a := range c.Args {
						if m := modelNameOf(a); m != "" {
							out = append(out, name+": "+fd.Name.Name+" calls "+verb+" on Model(models."+m+")")
						} else if id, ok := unwrapAddr(a).(*ast.Ident); ok && typed[id.Name] != "" {
							out = append(out, name+": "+fd.Name.Name+" calls "+verb+" on Model("+id.Name+")")
						} else if lit, ok := a.(*ast.BasicLit); ok {
							if s, err := strconv.Unquote(lit.Value); err == nil && (strings.HasPrefix(s, "note_app_") || s == "app_entries") {
								out = append(out, name+": "+fd.Name.Name+" calls "+verb+" on table "+s)
							}
						}
					}
				}
				cur = s.X
			}
		}
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			// saveExisting(db, value) (application_context/save_existing.go)
			// is the update path of Save as a plain function: its second
			// argument is the row it writes.
			if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "saveExisting" {
				// Its first argument is the handle it writes through, so a
				// Table or Model naming a note-app table there makes the write
				// one to that table whatever type the row has.
				if len(call.Args) >= 1 {
					chainTargets(call.Args[0], "saveExisting")
				}
				if len(call.Args) >= 2 {
					a := call.Args[1]
					if m := modelNameOf(a); m != "" {
						out = append(out, name+": "+fd.Name.Name+" calls saveExisting on models."+m)
					} else if v, ok := unwrapAddr(a).(*ast.Ident); ok && typed[v.Name] != "" {
						out = append(out, name+": "+fd.Name.Name+" calls saveExisting on a models."+typed[v.Name]+" value")
					}
				}
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || !noteAppWriteVerbs[sel.Sel.Name] {
				return true
			}
			for _, a := range call.Args {
				if m := modelNameOf(a); m != "" {
					out = append(out, name+": "+fd.Name.Name+" calls "+sel.Sel.Name+" on models."+m)
					continue
				}
				if id, ok := unwrapAddr(a).(*ast.Ident); ok && typed[id.Name] != "" {
					out = append(out, name+": "+fd.Name.Name+" calls "+sel.Sel.Name+" on a models."+typed[id.Name]+" value")
					continue
				}
				if lit, ok := a.(*ast.BasicLit); ok {
					if s, err := strconv.Unquote(lit.Value); err == nil && noteAppTableSQL.MatchString(s) {
						out = append(out, name+": "+fd.Name.Name+" writes a note-app table with raw SQL")
					}
				}
			}
			// Model(&models.X{}).Delete(...) and Table("note_app_grants").Update...
			chainTargets(sel.X, sel.Sel.Name)
			return true
		})
	}
	return out
}

func TestNoteAppTablesWrittenOnlyByTheStore(t *testing.T) {
	root := moduleRoot(t)
	var offenders []string
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			switch info.Name() {
			case "node_modules", ".git", "vendor", ".worktrees":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if noteAppWriterFiles[rel] {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		s := string(src)
		if !strings.Contains(s, "NoteApp") && !strings.Contains(s, "AppEntry") && !strings.Contains(s, "note_app_") && !strings.Contains(s, "app_entries") {
			return nil
		}
		offenders = append(offenders, noteAppWriteOffenders(t, rel, s)...)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(offenders) > 0 {
		sort.Strings(offenders)
		t.Fatalf("only note_app_store.go and note_app_context.go may write the note-app tables:\n  %s", strings.Join(offenders, "\n  "))
	}
}

func TestNoteAppWriterRuleFixtures(t *testing.T) {
	bad := map[string]string{
		"create literal": `package p
func f(db D) { db.Create(&models.NoteAppGrant{}) }`,
		"save typed var": `package p
func f(db D) { var g models.NoteAppGrant; db.Save(&g) }`,
		"assigned literal": `package p
func f(db D) { g := &models.AppEntry{}; db.Delete(g) }`,
		"model chain": `package p
func f(db D) { db.Model(&models.NoteAppPublished{}).Where("a").Updates(m) }`,
		"table chain": `package p
func f(db D) { db.Table("note_app_controls").Where("a").Delete(nil) }`,
		"raw sql": `package p
func f(db D) { db.Exec("DELETE FROM app_entries WHERE note_id = ?", 1) }`,
		"slice param": `package p
func f(db D, rows []models.NoteAppHealth) { db.Create(rows) }`,
		"saveExisting typed var": `package p
func f(tx D) error { var g models.NoteAppGrant; return saveExisting(tx, &g) }`,
		"saveExisting literal": `package p
func f(tx D) error { return saveExisting(tx, &models.NoteAppControl{ID: 1}) }`,
		"saveExisting through Table": `package p
type grantState struct{ ID uint; State string }
func f(db D) error { return saveExisting(db.Table("note_app_grants"), &grantState{ID: 1, State: "granted"}) }`,
		"saveExisting through Model": `package p
type grantState struct{ ID uint; State string }
func f(db D) error { row := grantState{ID: 1}; return saveExisting(db.Model(&models.NoteAppGrant{}), &row) }`,
		"saveExisting through a chained Table": `package p
type entry struct{ ID uint }
func f(db D) error { return saveExisting(db.Table("app_entries").Where("id = ?", 1), &entry{ID: 1}) }`,
	}
	for name, src := range bad {
		t.Run("flags "+name, func(t *testing.T) {
			if got := noteAppWriteOffenders(t, "x.go", src); len(got) == 0 {
				t.Fatalf("expected an offender in:\n%s", src)
			}
		})
	}
	good := map[string]string{
		"read": `package p
func f(db D) { var g []models.NoteAppGrant; db.Where("a").Find(&g); db.Model(&models.AppEntry{}).Count(&n) }`,
		"other table": `package p
func f(db D) { db.Exec("DELETE FROM notes WHERE id = ?", 1); db.Create(&models.Note{}) }`,
		"select sql": `package p
func f(db D) { db.Raw("SELECT * FROM note_app_grants").Scan(&x) }`,
		"saveExisting other model": `package p
func f(tx D, g models.NoteAppGrant) error { var n models.Note; _ = g; return saveExisting(tx, &n) }`,
		"saveExisting through another table": `package p
type noteRow struct{ ID uint }
func f(db D) error { return saveExisting(db.Table("notes"), &noteRow{ID: 1}) }`,
	}
	for name, src := range good {
		t.Run("passes "+name, func(t *testing.T) {
			if got := noteAppWriteOffenders(t, "x.go", src); len(got) != 0 {
				t.Fatalf("flagged a clean source: %v", got)
			}
		})
	}
}
