package noteapplint

import (
	"strings"
	"testing"
	"time"
)

func rules(fs []Finding) []string {
	var out []string
	for _, f := range fs {
		out = append(out, f.Rule)
	}
	return out
}

func has(fs []Finding, rule string) bool {
	for _, f := range fs {
		if f.Rule == rule {
			return true
		}
	}
	return false
}

const goodForm = `<h1>RSVP</h1>
<form id="f">
  <label for="n">Name</label>
  <input id="n" name="name" autocomplete="name">
  <button type="submit">Send</button>
  <p role="status" id="s"></p>
</form>
<script>
document.getElementById('f').addEventListener('submit', async (e) => {
  e.preventDefault();
  await mah.create('rsvps', {name: 'x'});
});
</script>`

func TestLint_CleanAppHasNoFindings(t *testing.T) {
	r := Lint(goodForm, Options{GrantNames: []string{"rsvps"}, HasWriteGrant: true})
	if len(r.Errors) != 0 || len(r.Warnings) != 0 {
		t.Fatalf("errors %v warnings %v", r.Errors, r.Warnings)
	}
}

func TestLint_Errors(t *testing.T) {
	cases := []struct{ name, html, rule string }{
		{"html tag", `<html><p>x</p></html>`, "fragment-structure"},
		{"head tag", `<head></head><p>x</p>`, "fragment-structure"},
		{"body tag", `<body><p>x</p></body>`, "fragment-structure"},
		{"doctype", `<!doctype html><p>x</p>`, "fragment-structure"},
		{"main", `<main><p>x</p></main>`, "no-main"},
		{"unlabelled input", `<input name="a">`, "control-label"},
		{"unlabelled select", `<select><option>a</option></select>`, "control-label"},
		{"unlabelled textarea", `<textarea></textarea>`, "control-label"},
		{"img without alt", `<img src="data:,x">`, "img-alt"},
		{"empty button", `<button></button>`, "button-name"},
		{"icon-only button", `<button><svg></svg></button>`, "button-name"},
		{"label for missing id", `<label for="zz">A</label><input id="a">`, "control-label"},
		{"syntax", "<script>function (</script>", "script-syntax"},
		{"live region", `<form><label>A <input></label></form><script>mah.create('a',{})</script>`, "live-region"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := Lint(c.html, Options{})
			if !has(r.Errors, c.rule) {
				t.Fatalf("want error %s, got errors %v warnings %v", c.rule, rules(r.Errors), rules(r.Warnings))
			}
		})
	}
}

func TestLint_NoFalseErrors(t *testing.T) {
	cases := map[string]string{
		"hidden input":     `<input type="hidden" name="a">`,
		"submit input":     `<input type="submit" value="Go">`,
		"wrapping label":   `<label>Name <input name="a"></label>`,
		"label for":        `<input id="a"><label for="a">A</label>`,
		"aria-label":       `<input aria-label="A">`,
		"aria-labelledby":  `<span id="l">A</span><input aria-labelledby="l">`,
		"decorative img":   `<img src="data:," alt="">`,
		"button text":      `<button>Go</button>`,
		"button aria":      `<button aria-label="Go"><svg></svg></button>`,
		"button img alt":   `<button><img src="data:," alt="Go"></button>`,
		"form with status": `<form><label>A <input></label></form><div aria-live="polite"></div><script>mah.create('a',{})</script>`,
		"json script":      `<script type="application/json">{"a": </script>`,
		"importmap":        `<script type="importmap">not js at all (</script>`,
		"read only form":   `<form><label>A <input></label></form><script>mah.list('a')</script>`,
	}
	for name, h := range cases {
		t.Run(name, func(t *testing.T) {
			if r := Lint(h, Options{}); len(r.Errors) != 0 {
				t.Fatalf("unexpected errors %v", r.Errors)
			}
		})
	}
}

func TestLint_TemplateControlsAreWarnings(t *testing.T) {
	r := Lint(`<template><input name="a"><img src="x"><button></button></template>`, Options{})
	if len(r.Errors) != 0 {
		t.Fatalf("errors %v", r.Errors)
	}
	for _, rule := range []string{"control-label", "img-alt", "button-name"} {
		if !has(r.Warnings, rule) {
			t.Errorf("missing warning %s in %v", rule, rules(r.Warnings))
		}
	}
}

func TestLint_Warnings(t *testing.T) {
	cases := []struct{ name, html, rule string }{
		{"unknown grant", `<script>mah.list('nope')</script>`, "unknown-grant"},
		{"external src", `<img src="https://x.test/a.png" alt="">`, "external-url"},
		{"external href", `<link href="//cdn.test/a.css">`, "external-url"},
		{"inline handler", `<button onclick="go()">Go</button>`, "inline-handler"},
		{"localStorage", `<script>localStorage.setItem('a','b')</script>`, "storage"},
		{"sessionStorage", `<script>sessionStorage.a</script>`, "storage"},
		{"target blank", `<a href="#x" target="_blank">x</a>`, "target-blank"},
		{"window.open", `<script>window.open('x')</script>`, "popup"},
		{"alert", `<script>alert('x')</script>`, "modal"},
		{"confirm", `<script>if (confirm('x')) {}</script>`, "modal"},
		{"innerHTML", `<script>el.innerHTML = x</script>`, "inner-html"},
		{"insertAdjacentHTML", `<script>el.insertAdjacentHTML('beforeend', x)</script>`, "inner-html"},
		{"heading skip", `<h1>a</h1><h3>b</h3>`, "heading-skip"},
		{"anchor no href", `<a>x</a>`, "anchor-href"},
		{"anchor no text", `<a href="#a"></a>`, "anchor-name"},
		{"tabindex", `<div tabindex="3"></div>`, "tabindex-positive"},
		{"duplicate id", `<p id="a"></p><p id="a"></p>`, "duplicate-id"},
		{"aria ref", `<p aria-describedby="missing"></p>`, "aria-ref"},
		{"table no th", `<table><tr><td>a</td></tr></table>`, "table-header"},
		{"contrast", `<p style="color:#777; background:#888">x</p>`, "contrast"},
		{"quiet", `<script>mah.create('a', {}, {quiet: true})</script>`, "quiet-no-live-region"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := Lint(c.html, Options{GrantNames: []string{"a"}})
			if !has(r.Warnings, c.rule) {
				t.Fatalf("want warning %s, got warnings %v errors %v", c.rule, rules(r.Warnings), rules(r.Errors))
			}
		})
	}
	// alert as a method or part of a word is not a modal call.
	if r := Lint(`<script>obj.alert(1); myalert(2)</script>`, Options{}); has(r.Warnings, "modal") {
		t.Errorf("modal false positive: %v", r.Warnings)
	}
	// Good contrast and unknown grants skipped when GrantNames is nil.
	if r := Lint(`<p style="color:#000;background:#fff">x</p><script>mah.list('whatever')</script>`, Options{}); len(r.Warnings) != 0 {
		t.Errorf("warnings %v", r.Warnings)
	}
	if r := Lint(`<p>x</p>`, Options{HasWriteGrant: true}); !has(r.Warnings, "no-live-region") {
		t.Errorf("want no-live-region, got %v", r.Warnings)
	}
}

func TestLint_LinesPointAtTheTag(t *testing.T) {
	r := Lint("<p>a</p>\n<p>b</p>\n<input name=\"x\">\n", Options{})
	if len(r.Errors) != 1 || r.Errors[0].Line != 3 {
		t.Fatalf("%+v", r.Errors)
	}
}

func TestSyntax_FunctionParenNamesTheLine(t *testing.T) {
	r := Lint("<p>a</p>\n<script>\nlet a = 1;\nfunction (\n</script>", Options{})
	if len(r.Errors) == 0 {
		t.Fatal("no error")
	}
	f := r.Errors[0]
	if f.Rule != "script-syntax" || f.Line != 4 {
		t.Fatalf("%+v", f)
	}
	if !strings.Contains(f.String(), "line 4") {
		t.Errorf("String() = %q", f.String())
	}
}

func TestSyntax_ClassicVersusModule(t *testing.T) {
	cases := []struct {
		name, script, typ string
		wantErr           bool
	}{
		{"classic ok", `const a = 1; function f() { return a }`, "", false},
		{"classic top-level await", `await fetch('x')`, "", true},
		{"classic import", `import x from 'y'`, "", true},
		{"classic export", `export const a = 1`, "", true},
		{"classic async fn await", `async function f() { await 1 }`, "", false},
		{"text/javascript", `await 1`, "text/javascript", true},
		{"module top-level await", `await 1`, "module", false},
		{"module import", `import x from './y.js'`, "module", false},
		{"module export", `export const a = 1`, "module", false},
		{"module syntax error", `let = = 1`, "module", true},
		{"json block", `{"a": 1,}`, "application/json", false},
		{"importmap", `{"imports": {}`, "importmap", false},
		{"template", `<div>{{ x }</div>`, "text/template", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			attr := ""
			if c.typ != "" {
				attr = ` type="` + c.typ + `"`
			}
			r := Lint("<script"+attr+">"+c.script+"</script>", Options{})
			if got := has(r.Errors, "script-syntax"); got != c.wantErr {
				t.Fatalf("error=%v want %v: %v", got, c.wantErr, r.Errors)
			}
		})
	}
}

func TestSyntax_HugeScriptParsesQuickly(t *testing.T) {
	var b strings.Builder
	b.WriteString("<script>\n")
	for i := 0; b.Len() < 512<<10; i++ {
		b.WriteString("function f")
		b.WriteString(strings.Repeat("a", i%7))
		b.WriteString("() { return [1,2,3].map((x) => x * 2); }\n")
	}
	b.WriteString("</script>")
	// A linear parse takes about 100ms here; a super-linear one takes seconds
	// on 512 KiB. The bound leaves room for a loaded CI runner (235ms seen
	// with other packages testing beside it) and still catches the blowup.
	start := time.Now()
	r := Lint(b.String(), Options{})
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("lint took %v", d)
	}
	if r.HasErrors() {
		t.Errorf("errors: %v", r.Errors[:1])
	}
}

func TestLint_ErrorCountCappedPerScript(t *testing.T) {
	r := Lint("<script>"+strings.Repeat("let = ;\n", 50)+"</script>", Options{})
	if n := len(r.Errors); n == 0 || n > MaxScriptErrors {
		t.Fatalf("%d errors", n)
	}
}
