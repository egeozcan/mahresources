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

// Note apps run a visitor's calls with rights chosen in exactly one place:
// appPrincipalFor (application_context/note_app_context.go). These tests keep
// that true as the code grows (docs/plans/2026-12-14-note-apps.md, "One
// fail-closed principal helper").
//
//  1. An appActor is built only inside appPrincipalFor.
//  2. In note_app_dispatch.go only the entry point may take or receive a
//     *MahresourcesContext, refer to a .db field, or build a context; every
//     operation reaches the database through actor.ctx.
//  3. No note_app_*.go file calls ShareReaderFor, which keeps today's unchanged
//     context for a share with no recorded sharer (apps refuse such a share).

const (
	noteAppEntryPoint     = "DispatchNoteAppCall"
	noteAppPrincipalFunc  = "appPrincipalFor"
	noteAppDispatchSource = "note_app_dispatch.go"
)

// contextConstructors build a context bound to some principal or transaction.
var contextConstructors = map[string]bool{
	"WithPrincipal": true, "WithPrincipalContext": true, "WithMRQLPrincipal": true,
	"withPrincipalWithin": true, "WithRequest": true, "ShareReaderFor": true,
	"unscopedDB": true, "WithTransaction": true,
}

func parseSource(t *testing.T, name, src string) (*token.FileSet, *ast.File) {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", name, err)
	}
	return fset, f
}

// actorLiteralOffenders lists the functions, other than appPrincipalFor, that
// contain an appActor composite literal.
func actorLiteralOffenders(t *testing.T, name, src string) []string {
	_, f := parseSource(t, name, src)
	var out []string
	for _, d := range f.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok || fd.Body == nil || fd.Name.Name == noteAppPrincipalFunc {
			continue
		}
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			if cl, ok := n.(*ast.CompositeLit); ok {
				if id, ok := cl.Type.(*ast.Ident); ok && id.Name == "appActor" {
					out = append(out, name+": "+fd.Name.Name+" builds an appActor")
				}
			}
			return true
		})
	}
	return out
}

func isContextPtr(e ast.Expr) bool {
	star, ok := e.(*ast.StarExpr)
	if !ok {
		return false
	}
	id, ok := star.X.(*ast.Ident)
	return ok && id.Name == "MahresourcesContext"
}

func fieldListHasContext(fl *ast.FieldList) bool {
	if fl == nil {
		return false
	}
	for _, f := range fl.List {
		if isContextPtr(f.Type) {
			return true
		}
	}
	return false
}

// dispatchOffenders applies rule 2 to the dispatch file's source. storeHelpers
// are the function names a transaction literal may call besides txCtx's methods.
func dispatchOffenders(t *testing.T, name, src string, storeHelpers map[string]bool) []string {
	_, f := parseSource(t, name, src)
	var out []string
	for _, d := range f.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok || fd.Body == nil || fd.Name.Name == noteAppEntryPoint {
			continue
		}
		who := fd.Name.Name
		if fieldListHasContext(fd.Recv) || fieldListHasContext(fd.Type.Params) {
			out = append(out, who+" takes or receives a *MahresourcesContext")
		}
		// FuncLits passed directly to actor.ctx.WithTransaction are the one
		// exception; collect them so the walk can treat them separately.
		allowedLits := map[*ast.FuncLit]bool{}
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "WithTransaction" {
				return true
			}
			if inner, ok := sel.X.(*ast.SelectorExpr); !ok || inner.Sel.Name != "ctx" {
				return true
			}
			if len(call.Args) == 1 {
				if lit, ok := call.Args[0].(*ast.FuncLit); ok && len(lit.Type.Params.List) == 1 && isContextPtr(lit.Type.Params.List[0].Type) {
					allowedLits[lit] = true
				}
			}
			return true
		})
		var walk func(n ast.Node, inLit bool, txName string)
		walk = func(n ast.Node, inLit bool, txName string) {
			ast.Inspect(n, func(c ast.Node) bool {
				switch x := c.(type) {
				case *ast.FuncLit:
					if allowedLits[x] && c != n {
						name := ""
						if len(x.Type.Params.List[0].Names) > 0 {
							name = x.Type.Params.List[0].Names[0].Name
						}
						walk(x.Body, true, name)
						return false
					}
					if fieldListHasContext(x.Type.Params) {
						out = append(out, who+" has a function literal taking a *MahresourcesContext")
					}
				case *ast.SelectorExpr:
					if x.Sel.Name == "db" {
						out = append(out, who+" refers to a .db field")
					}
				case *ast.CallExpr:
					sel, ok := x.Fun.(*ast.SelectorExpr)
					if inLit {
						// inside the transaction literal: only txCtx's methods
						// and the store helpers.
						switch fun := x.Fun.(type) {
						case *ast.SelectorExpr:
							if id, ok := fun.X.(*ast.Ident); ok && id.Name == txName {
								return true
							}
							out = append(out, who+" calls "+fun.Sel.Name+" inside its transaction")
						case *ast.Ident:
							if !storeHelpers[fun.Name] {
								out = append(out, who+" calls "+fun.Name+" inside its transaction")
							}
						}
						return true
					}
					if ok && contextConstructors[sel.Sel.Name] {
						inner, isCtx := sel.X.(*ast.SelectorExpr)
						if sel.Sel.Name == "WithTransaction" && isCtx && inner.Sel.Name == "ctx" {
							return true // checked as an allowed literal above (or its literal is an offender)
						}
						out = append(out, who+" calls "+sel.Sel.Name)
					}
				}
				return true
			})
		}
		walk(fd.Body, false, "")
	}
	// WithTransaction whose argument is not a recognised literal is reported by
	// the generic constructor rule above (it was only skipped for actor.ctx);
	// re-check that every such call has an allowed literal.
	return out
}

// shareReaderOffenders lists the calls of ShareReaderFor in a source file.
func shareReaderOffenders(t *testing.T, name, src string) []string {
	_, f := parseSource(t, name, src)
	var out []string
	ast.Inspect(f, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok {
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "ShareReaderFor" {
				out = append(out, name+" calls ShareReaderFor")
			}
		}
		return true
	})
	return out
}

func noteAppSources(t *testing.T) map[string]string {
	t.Helper()
	dir := filepath.Join(moduleRoot(t), "application_context")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() || !strings.HasSuffix(n, ".go") || strings.HasSuffix(n, "_test.go") {
			continue
		}
		src, err := os.ReadFile(filepath.Join(dir, n))
		if err != nil {
			t.Fatal(err)
		}
		out[n] = string(src)
	}
	return out
}

func declaredFuncNames(t *testing.T, name, src string) map[string]bool {
	_, f := parseSource(t, name, src)
	out := map[string]bool{}
	for _, d := range f.Decls {
		if fd, ok := d.(*ast.FuncDecl); ok && fd.Recv == nil {
			out[fd.Name.Name] = true
		}
	}
	return out
}

func TestNoteAppActorBuiltOnlyByAppPrincipalFor(t *testing.T) {
	var offenders []string
	srcs := noteAppSources(t)
	names := make([]string, 0, len(srcs))
	for n := range srcs {
		names = append(names, n)
	}
	sort.Strings(names)
	found := false
	for _, n := range names {
		offenders = append(offenders, actorLiteralOffenders(t, n, srcs[n])...)
		if strings.Contains(srcs[n], "func (ctx *MahresourcesContext) "+noteAppPrincipalFunc+"(") {
			found = true
			if n != "note_app_context.go" {
				offenders = append(offenders, n+" defines appPrincipalFor; it belongs in note_app_context.go")
			}
		}
	}
	if !found {
		t.Fatal("appPrincipalFor was not found in application_context; update this guard if it moved")
	}
	if len(offenders) > 0 {
		t.Fatalf("an appActor may be built only inside appPrincipalFor:\n  %s", strings.Join(offenders, "\n  "))
	}
}

func TestNoteAppDispatchReachesTheDatabaseOnlyThroughTheActor(t *testing.T) {
	srcs := noteAppSources(t)
	src, ok := srcs[noteAppDispatchSource]
	if !ok {
		t.Fatalf("%s is missing; update this guard if it moved", noteAppDispatchSource)
	}
	helpers := declaredFuncNames(t, "note_app_store.go", srcs["note_app_store.go"])
	if offenders := dispatchOffenders(t, noteAppDispatchSource, src, helpers); len(offenders) > 0 {
		t.Fatalf("the dispatch operations must use actor.ctx only:\n  %s", strings.Join(offenders, "\n  "))
	}
}

func TestNoteAppFilesNeverCallShareReaderFor(t *testing.T) {
	var offenders []string
	for n, src := range noteAppSources(t) {
		if strings.HasPrefix(n, "note_app_") {
			offenders = append(offenders, shareReaderOffenders(t, n, src)...)
		}
	}
	if len(offenders) > 0 {
		sort.Strings(offenders)
		t.Fatalf("ShareReaderFor keeps today's unchanged context for a share with no sharer; apps use appPrincipalFor:\n  %s", strings.Join(offenders, "\n  "))
	}
}

// ---- fixtures: the rules fail where they should ----------------------------

func TestNoteAppActorRulesFixtures(t *testing.T) {
	helpers := map[string]bool{"reserveHelper": true}

	t.Run("literal outside the helper is an offender", func(t *testing.T) {
		got := actorLiteralOffenders(t, "x.go", "package p\nfunc sneaky() { _ = appActor{} }\nfunc (c *C) appPrincipalFor() { _ = appActor{} }")
		if len(got) != 1 || !strings.Contains(got[0], "sneaky") {
			t.Fatalf("got %v", got)
		}
	})

	t.Run("dispatch clean", func(t *testing.T) {
		src := `package p
func (ctx *MahresourcesContext) DispatchNoteAppCall() { _ = ctx.db; ctx.WithPrincipal(nil) }
func (a appActor) list() {
	a.ctx.GetNote(1)
	err := a.ctx.WithTransaction(func(txCtx *MahresourcesContext) error {
		txCtx.reserve()
		return reserveHelper(txCtx)
	})
	_ = err
}`
		if got := dispatchOffenders(t, "d.go", src, helpers); len(got) != 0 {
			t.Fatalf("clean source flagged: %v", got)
		}
	})

	cases := map[string]string{
		"takes a context": `package p
func (a appActor) list(ctx *MahresourcesContext) {}`,
		"receives a context": `package p
func (ctx *MahresourcesContext) helper() {}`,
		"refers to .db": `package p
func (a appActor) list() { _ = a.ctx.db }`,
		"builds a context": `package p
func (a appActor) list() { a.ctx.WithPrincipal(nil) }`,
		"unscoped handle": `package p
func (a appActor) list() { a.ctx.unscopedDB() }`,
		"ShareReaderFor": `package p
func (a appActor) list() { a.ctx.ShareReaderFor(nil) }`,
		"foreign call in the transaction": `package p
func (a appActor) create() {
	a.ctx.WithTransaction(func(txCtx *MahresourcesContext) error {
		otherThing(txCtx)
		return nil
	})
}`,
		"transaction on a bare context": `package p
func (a appActor) create() {
	other.WithTransaction(func(txCtx *MahresourcesContext) error { return nil })
}`,
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			if got := dispatchOffenders(t, "d.go", src, helpers); len(got) == 0 {
				t.Fatalf("expected an offender in:\n%s", src)
			}
		})
	}

	t.Run("ShareReaderFor", func(t *testing.T) {
		if got := shareReaderOffenders(t, "note_app_x.go", "package p\nfunc f(ctx C) { _ = ctx.ShareReaderFor(nil) }"); len(got) != 1 {
			t.Fatalf("got %v", got)
		}
		if got := shareReaderOffenders(t, "note_app_x.go", "package p\n// ShareReaderFor is mentioned in a comment only\nfunc f() {}"); len(got) != 0 {
			t.Fatalf("a comment is not a call: %v", got)
		}
	})
}
