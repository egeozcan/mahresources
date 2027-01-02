package arch

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Something of a plugin's leaves for an AI provider along one path: the send route,
// PluginAgents.Send, ask, callProvider. Each step has the one caller named here, so
// that no hook, job or page render can come to start a call.
func TestPluginAgentSendsFromOneRouteOnly(t *testing.T) {
	const (
		service = "application_context/plugin_agent.go"
		call    = "application_context/plugin_agent_call.go"
		routes  = "server/plugin_agent_handlers.go"
		// The assistant's own way out, which no plugin reaches (assistant_reach_test.go).
		assistant = "application_context/assistant_turn.go callProvider"
	)
	steps := map[string][]string{
		"conversationTo":   {"application_context/ai_destinations.go destinationsIn", assistant, service + " Send"},
		"ask":              {service + " Send"},
		"callProvider":     {call + " ask", call + " ask"},
		"Converse":         {"application_context/template_run.go callProvider", "internal/templateeval/recorder.go Converse", assistant, call + " callProvider"},
		"Send":             {routes + " send"},
		"Prepare":          {routes + " prepare"},
		"Finish":           {routes + " finish"},
		"PrepareAgentTask": {service + " Prepare"},
		"FinishAgentTask":  {service + " Finish"},
	}
	// Methods of the same name that are something else.
	other := func(receiver, name string) bool {
		switch name {
		case "callProvider", "ask":
			return receiver != "s"
		case "Send", "Prepare", "Finish":
			return receiver != "agents"
		}
		return false
	}
	got := map[string][]string{}
	root := moduleRoot(t)
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if slices.Contains([]string{"node_modules", ".git", "vendor", "docs-site", "e2e"}, d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			ast.Inspect(fn, func(n ast.Node) bool {
				// Every mention counts, so a method handed on as a value does too.
				use, ok := n.(*ast.SelectorExpr)
				if !ok || steps[use.Sel.Name] == nil {
					return true
				}
				receiver := ""
				switch x := use.X.(type) {
				case *ast.Ident:
					receiver = x.Name
				case *ast.SelectorExpr:
					receiver = x.Sel.Name
				}
				if !other(receiver, use.Sel.Name) {
					got[use.Sel.Name] = append(got[use.Sel.Name], filepath.ToSlash(rel)+" "+fn.Name.Name)
				}
				return true
			})
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range steps {
		slices.Sort(got[name])
		slices.Sort(want)
		if !slices.Equal(got[name], want) {
			t.Errorf("%s is used by %v, want %v", name, got[name], want)
		}
	}
}

// Send tokens are minted where the review window is made, and nowhere else.
func TestPluginAgentTokensAreMintedForTheWindowOnly(t *testing.T) {
	root := moduleRoot(t)
	files, err := filepath.Glob(filepath.Join(root, "application_context", "plugin_agent*.go"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no files: %v", err)
	}
	var got []string
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok {
				ast.Inspect(fn, func(n ast.Node) bool {
					if use, ok := n.(*ast.SelectorExpr); ok && use.Sel.Name == "mintLocked" {
						got = append(got, filepath.Base(path)+" "+fn.Name.Name)
					}
					return true
				})
			}
		}
	}
	if want := []string{"plugin_agent_view.go Review"}; !slices.Equal(got, want) {
		t.Errorf("tokens are minted by %v, want %v", got, want)
	}
}

// The page for authors promises that its example runs; the end-to-end suite runs this file.
func TestPluginAgentDocsExampleIsTheTestedPlugin(t *testing.T) {
	root := moduleRoot(t)
	read := func(name string) string {
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	plugin := read("e2e/test-plugins/contacts/plugin.lua")
	_, example, found := strings.Cut(plugin, "ordinary plugin code.\n")
	if !found || !strings.Contains(read("docs-site/docs/features/plugin-agent.md"), "```lua\n"+example+"```") {
		t.Error("the example in docs-site/docs/features/plugin-agent.md differs from e2e/test-plugins/contacts/plugin.lua")
	}
}
