// Package noteapplint checks the HTML fragment of a note app (an "app" block)
// before it is saved: structure and accessibility rules over an html parse,
// and a JavaScript syntax check of its scripts with esbuild.
//
// It is a leaf package. It imports only the standard library, golang.org/x/net
// and esbuild, never application_context, server or models, so both the
// application layer and the MCP server can call it
// (internal/arch/layering_test.go enforces this).
//
// A finding is an Error only when the static HTML makes the problem certain;
// anything lint cannot decide is a Warning, so an author is never blocked by
// a false positive it cannot fix. Line numbers are best effort for tags (the
// html parser keeps no positions, so a tag's line is found by matching its
// order among tags of the same name) and exact for script syntax errors.
package noteapplint
