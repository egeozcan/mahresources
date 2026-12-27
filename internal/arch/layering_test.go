// Package arch holds architecture tests: rules about how packages may depend on
// each other, enforced by the test suite rather than by convention.
//
// AGENTS.md describes the intended layering as
//
//	server/ (HTTP) -> application_context/ (business logic) -> models/ (GORM)
//
// That claim used to be false. server/interfaces/ held the contracts that
// application_context implements, so the business layer imported a package
// nested under the HTTP layer, and the two directories depended on each other.
// Those contracts now live in the top-level contracts/ package, and the tests
// below keep it that way. A layering rule nobody checks is a comment.
package arch

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

const modulePath = "mahresources"

// directories that hold no Go source we care about, or a second copy of the tree
var skipDirs = map[string]bool{
	".git": true, ".worktrees": true, "node_modules": true,
	"docs-site": true, "e2e": true, "public": true, "files": true,
	"docs": true, "templates": true, "plugins": true, "test-assets": true,
}

// pkgImports maps a package directory (slash-separated, relative to the module
// root, "." for the root package) to the set of intra-module packages it imports.
func pkgImports(t *testing.T) map[string]map[string]bool {
	t.Helper()

	root := moduleRoot(t)
	out := map[string]map[string]bool{}
	fset := token.NewFileSet()

	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			if path != root && (skipDirs[info.Name()] || strings.HasPrefix(info.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}

		// ImportsOnly keeps this fast and immune to build-tag variation: a file
		// excluded from a build still declares dependencies we want to police.
		f, perr := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if perr != nil {
			return nil // unparseable file is not this test's problem
		}

		rel, rerr := filepath.Rel(root, filepath.Dir(path))
		if rerr != nil {
			return rerr
		}
		dir := filepath.ToSlash(rel)

		for _, spec := range f.Imports {
			imp := strings.Trim(spec.Path.Value, `"`)
			if imp != modulePath && !strings.HasPrefix(imp, modulePath+"/") {
				continue // third-party or stdlib
			}
			if out[dir] == nil {
				out[dir] = map[string]bool{}
			}
			out[dir][imp] = true
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walking module: %v", err)
	}
	if len(out) == 0 {
		t.Fatal("found no intra-module imports; the walk is broken, not the architecture")
	}
	return out
}

func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("could not find go.mod above the test directory")
		}
		dir = parent
	}
}

// under reports whether pkgDir is prefix, or nested inside it.
func under(pkgDir, prefix string) bool {
	return pkgDir == prefix || strings.HasPrefix(pkgDir, prefix+"/")
}

// TestServerIsALeaf is the rule that the contracts/ extraction bought us.
//
// server/ is the outermost layer. Nothing beneath it may reach back up. The
// only packages allowed to import it are the composition roots that wire the
// application together (the root main package and cmd/...) and the internal/
// harnesses that boot a real server to benchmark it.
func TestServerIsALeaf(t *testing.T) {
	for dir, imports := range pkgImports(t) {
		if under(dir, "server") || dir == "." || under(dir, "cmd") || under(dir, "internal") {
			continue
		}
		for _, imp := range sorted(imports) {
			if strings.HasPrefix(imp, modulePath+"/server") {
				t.Errorf("%s imports %s\n"+
					"\tOnly composition roots (main, cmd/..., internal/...) may depend on server/.\n"+
					"\tIf a lower layer needs a type or an interface from the HTTP layer, that\n"+
					"\tcontract belongs in contracts/ instead.", dir, imp)
			}
		}
	}
}

// TestModelsAreSelfContained keeps the bottom layer at the bottom. models/ is
// imported by 15 packages; letting it reach upward would make the dependency
// graph a cycle in everything but name.
func TestModelsAreSelfContained(t *testing.T) {
	allowed := func(imp string) bool {
		return imp == modulePath+"/constants" ||
			imp == modulePath+"/models" ||
			strings.HasPrefix(imp, modulePath+"/models/")
	}
	for dir, imports := range pkgImports(t) {
		if !under(dir, "models") {
			continue
		}
		for _, imp := range sorted(imports) {
			if !allowed(imp) {
				t.Errorf("%s imports %s\n"+
					"\tmodels/ may only depend on constants/ and other models/ packages.",
					dir, imp)
			}
		}
	}
}

// TestContractsStayBelowTheLayersThatUseThem guards the package this whole
// refactor created. contracts/ describes what the business layer offers the
// HTTP layer; the moment it imports either of them, it stops being a boundary
// and becomes another knot.
func TestContractsStayBelowTheLayersThatUseThem(t *testing.T) {
	allowed := func(imp string) bool {
		return imp == modulePath+"/constants" ||
			imp == modulePath+"/models" ||
			strings.HasPrefix(imp, modulePath+"/models/")
	}
	for dir, imports := range pkgImports(t) {
		if !under(dir, "contracts") {
			continue
		}
		for _, imp := range sorted(imports) {
			if !allowed(imp) {
				t.Errorf("%s imports %s\n"+
					"\tcontracts/ may only depend on models/ and constants/. It is the\n"+
					"\tboundary between application_context/ and server/, so it cannot\n"+
					"\tdepend on either of them.", dir, imp)
			}
		}
	}
}

// TestGroupioStaysBelowApplicationContext pins the seam the groupio extraction
// created. groupio/ owns group import/export and is consumed by
// application_context through a facade; the moment it reaches back up, the
// extraction has been undone and the facade's whole point — that the service
// receives a *gorm.DB per call rather than capturing context state — is
// available to be bypassed.
func TestGroupioStaysBelowApplicationContext(t *testing.T) {
	forbidden := []string{
		modulePath + "/application_context",
		modulePath + "/server",
		modulePath + "/contracts",
	}
	for dir, imports := range pkgImports(t) {
		if !under(dir, "groupio") {
			continue
		}
		for _, imp := range sorted(imports) {
			for _, bad := range forbidden {
				if imp == bad || strings.HasPrefix(imp, bad+"/") {
					t.Errorf("%s imports %s\n"+
						"\tgroupio/ sits below application_context/ and server/. It may depend on\n"+
						"\tarchive/, models/, download_queue/ and constants/ only.", dir, imp)
				}
			}
		}
	}
}

// TestSearchStaysBelowApplicationContext pins the second extraction, for the
// same reason as the first: search/ is consumed by application_context through
// a facade, and reaching back up would let a caller bypass the per-call handle
// that is the only thing confining a group-limited principal's search.
func TestSearchStaysBelowApplicationContext(t *testing.T) {
	forbidden := []string{
		modulePath + "/application_context",
		modulePath + "/server",
		modulePath + "/contracts",
		modulePath + "/groupio",
	}
	for dir, imports := range pkgImports(t) {
		if !under(dir, "search") {
			continue
		}
		for _, imp := range sorted(imports) {
			for _, bad := range forbidden {
				if imp == bad || strings.HasPrefix(imp, bad+"/") {
					t.Errorf("%s imports %s\n"+
						"\tsearch/ sits below application_context/ and server/. It may depend on\n"+
						"\tfts/, models/ and constants/ only.", dir, imp)
				}
			}
		}
	}
}

// TestHLSStaysBelowItsConsumers pins the third extraction of this shape. hls/
// assembles a streaming playlist into one file and is called from *both* fetch
// paths -- application_context's synchronous downloader and the download
// queue's worker, which sits below it. That is the whole reason it is its own
// package, and an import back up would make it unusable from the lower one:
// download_queue cannot import application_context, so an hls/ that did could
// never be called from the queue at all.
//
// It may not import plugin_system either. The policy it applies is the
// caller's, arriving as an *http.Client already decorated; reaching for the
// policy itself would let it build one, and a package that can build a policy
// can build the wrong one.
// TestPluginCommandsStaysBelowItsConsumers keeps command declarations and
// execution contracts usable from both plugin_system and application_context.
// The package may depend on shared leaf contracts, but never reach back into a
// consumer that imports it.
func TestPluginCommandsStaysBelowItsConsumers(t *testing.T) {
	allowed := func(imp string) bool {
		return imp == modulePath+"/constants" ||
			imp == modulePath+"/contracts" ||
			imp == modulePath+"/models" ||
			strings.HasPrefix(imp, modulePath+"/models/")
	}
	for dir, imports := range pkgImports(t) {
		if !under(dir, "plugin_commands") {
			continue
		}
		for _, imp := range sorted(imports) {
			if !allowed(imp) {
				t.Errorf("%s imports %s\n"+
					"\tplugin_commands/ is shared below plugin_system and application_context; "+
					"it may depend only on contracts/, models/ and constants/.", dir, imp)
			}
		}
	}
}

func TestHLSStaysBelowItsConsumers(t *testing.T) {
	forbidden := []string{
		modulePath + "/application_context",
		modulePath + "/server",
		modulePath + "/contracts",
		modulePath + "/download_queue",
		modulePath + "/plugin_system",
		modulePath + "/groupio",
		modulePath + "/search",
	}
	for dir, imports := range pkgImports(t) {
		if !under(dir, "hls") {
			continue
		}
		for _, imp := range sorted(imports) {
			for _, bad := range forbidden {
				if imp == bad || strings.HasPrefix(imp, bad+"/") {
					t.Errorf("%s imports %s\n"+
						"\thls/ sits below application_context/ and download_queue/, both of which\n"+
						"\tcall it. It takes its http.Client and ffmpeg path per call and needs\n"+
						"\tnothing from the layers above.", dir, imp)
				}
			}
		}
	}
}

// TestJobsStaysBelowItsConsumers pins the seam the Job control plane is built
// on. jobs/ owns durable Job lifecycle, and application_context consumes it
// through adapters and facades; every executor that publishes into it
// (download_queue, plugin_system, plugin_commands) sits below it too.
//
// The import that would undo the seam is the tempting one: jobs/ reaching back
// up for the context that would give it a scoped handle, or into a specific
// executor for a type it needs. Both would make the module undependable from
// below — plugin_commands and download_queue cannot import application_context,
// so a jobs/ that did could never be used by them — and would let a lifecycle
// write escape the caller's transaction and scope.
//
// It may not import contracts/ either: contracts/ is the boundary between
// application_context and server, and a Job type living there would be a second
// spelling of the same concepts.
func TestJobsStaysBelowItsConsumers(t *testing.T) {
	forbidden := []string{
		modulePath + "/application_context",
		modulePath + "/server",
		modulePath + "/contracts",
		modulePath + "/download_queue",
		modulePath + "/plugin_system",
		modulePath + "/plugin_commands",
	}
	for dir, imports := range pkgImports(t) {
		if !under(dir, "jobs") {
			continue
		}
		for _, imp := range sorted(imports) {
			for _, bad := range forbidden {
				if imp == bad || strings.HasPrefix(imp, bad+"/") {
					t.Errorf("%s imports %s\n"+
						"\tjobs/ sits below application_context/ and every executor that publishes\n"+
						"\tinto it. It may depend on models/, constants/ and standard tooling only.", dir, imp)
				}
			}
		}
	}
}

func sorted(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// TestNoteAppLintStaysBelowItsConsumers keeps noteapplint a leaf. Both
// application_context (CreateBlock, UpdateBlockContent) and server/mcpserver
// call it, so it may import nothing of this module but constants/: not
// application_context, server, models or contracts.
func TestNoteAppLintStaysBelowItsConsumers(t *testing.T) {
	// A leaf with no intra-module imports has no entry in pkgImports, so the
	// package's existence is asserted separately: a rename must not turn this
	// guard into a vacuous pass.
	if _, err := os.Stat(filepath.Join(moduleRoot(t), "noteapplint")); err != nil {
		t.Fatalf("noteapplint/ is missing; update this guard if it moved: %v", err)
	}
	for dir, imports := range pkgImports(t) {
		if !under(dir, "noteapplint") {
			continue
		}
		for _, imp := range sorted(imports) {
			if imp != modulePath+"/constants" {
				t.Errorf("%s imports %s\n"+
					"\tnoteapplint/ sits below application_context/ and server/mcpserver, which\n"+
					"\tboth call it. It may import only constants/ from this module.", dir, imp)
			}
		}
	}
}

// TestSchemaConcreteIsALeaf pins schemaconcrete/ as a leaf package with zero
// intra-module imports. application_context/, groupio/, and server/http_utils/
// all depend on it.
func TestSchemaConcreteIsALeaf(t *testing.T) {
	if _, err := os.Stat(filepath.Join(moduleRoot(t), "schemaconcrete")); err != nil {
		t.Fatalf("schemaconcrete/ is missing; update this guard if it moved: %v", err)
	}
	for dir, imports := range pkgImports(t) {
		if !under(dir, "schemaconcrete") {
			continue
		}
		for _, imp := range sorted(imports) {
			t.Errorf("%s imports %s\n"+
				"\tschemaconcrete/ is a leaf package shared across application_context/, groupio/,\n"+
				"\tand server/http_utils/. It may not import any other package in this module.", dir, imp)
		}
	}
}
