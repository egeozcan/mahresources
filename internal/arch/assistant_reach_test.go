package arch

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The assistant reads through the context bindAssistantReach makes, and no
// other code makes one (docs/adr/0016). A second maker would be a second
// definition of what a chat may read.
func TestAssistantReachHasOneMaker(t *testing.T) {
	root := moduleRoot(t)
	files, err := filepath.Glob(filepath.Join(root, "application_context", "*.go"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no files: %v", err)
	}
	var makers []string
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			ast.Inspect(fn, func(n ast.Node) bool {
				lit, ok := n.(*ast.CompositeLit)
				if !ok {
					return true
				}
				if name, ok := lit.Type.(*ast.Ident); ok && (name.Name == "reachRows" || name.Name == "assistantReach") {
					makers = append(makers, filepath.Base(path)+" "+fn.Name.Name)
				}
				return true
			})
		}
	}
	slices.Sort(makers)
	if got, want := slices.Compact(makers), []string{"assistant_access.go bindAssistantReach"}; !slices.Equal(got, want) {
		t.Errorf("a reach is made by %v, want %v", got, want)
	}
}
