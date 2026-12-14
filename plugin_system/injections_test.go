package plugin_system

import (
	"bytes"
	"context"
	"log"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	lua "github.com/yuin/gopher-lua"
)

func TestRenderSlot_SinglePlugin(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "banner", `
plugin = { name = "banner", version = "1.0", description = "banner plugin" }

function render_banner(ctx)
    return "<div>Hello " .. ctx.path .. "</div>"
end

function init()
    mah.inject("resource_detail_before", render_banner)
end
`)

	pm, err := NewPluginManager(dir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	defer pm.Close()

	if err := pm.EnablePlugin("banner"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	result := pm.RenderSlot(context.Background(), "resource_detail_before", map[string]any{
		"path": "/resource",
	}, nil)

	expected := "<div>Hello /resource</div>"
	if result != expected {
		t.Errorf("expected %q, got %q", expected, result)
	}
}

func TestRenderSlot_MultiplePlugins(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "alpha", `
plugin = { name = "alpha", version = "1.0", description = "first plugin" }

function render(ctx)
    return "<header>Alpha</header>"
end

function init()
    mah.inject("page_top", render)
end
`)
	writePlugin(t, dir, "bravo", `
plugin = { name = "bravo", version = "1.0", description = "second plugin" }

function render(ctx)
    return "<header>Bravo</header>"
end

function init()
    mah.inject("page_top", render)
end
`)

	pm, err := NewPluginManager(dir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	defer pm.Close()

	if err := pm.EnablePlugin("alpha"); err != nil {
		t.Fatalf("EnablePlugin(alpha): %v", err)
	}
	if err := pm.EnablePlugin("bravo"); err != nil {
		t.Fatalf("EnablePlugin(bravo): %v", err)
	}

	result := pm.RenderSlot(context.Background(), "page_top", map[string]any{}, nil)

	if result != "<header>Alpha</header><header>Bravo</header>" {
		t.Errorf("expected concatenated output in alphabetical order, got %q", result)
	}
}

func TestRenderSlot_ErrorSkipped(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "alpha_bad", `
plugin = { name = "alpha_bad", version = "1.0", description = "broken plugin" }

function render(ctx)
    error("something went wrong")
end

function init()
    mah.inject("sidebar_top", render)
end
`)
	writePlugin(t, dir, "bravo_good", `
plugin = { name = "bravo_good", version = "1.0", description = "working plugin" }

function render(ctx)
    return "<aside>OK</aside>"
end

function init()
    mah.inject("sidebar_top", render)
end
`)

	pm, err := NewPluginManager(dir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	defer pm.Close()

	if err := pm.EnablePlugin("alpha_bad"); err != nil {
		t.Fatalf("EnablePlugin(alpha_bad): %v", err)
	}
	if err := pm.EnablePlugin("bravo_good"); err != nil {
		t.Fatalf("EnablePlugin(bravo_good): %v", err)
	}

	result := pm.RenderSlot(context.Background(), "sidebar_top", map[string]any{}, nil)

	if result != "<aside>OK</aside>" {
		t.Errorf("expected only second plugin output, got %q", result)
	}
}

func TestRenderSlot_EmptySlot(t *testing.T) {
	dir := t.TempDir()
	pm, err := NewPluginManager(dir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	defer pm.Close()

	result := pm.RenderSlot(context.Background(), "page_bottom", map[string]any{}, nil)

	if result != "" {
		t.Errorf("expected empty string for empty slot, got %q", result)
	}
}

func TestRenderSlot_WithEntityContext(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "entity_display", `
plugin = { name = "entity_display", version = "1.0", description = "entity context test" }

function render(ctx)
    return "<span>" .. ctx.entity.name .. "</span>"
end

function init()
    mah.inject("resource_detail_sidebar", render)
end
`)

	pm, err := NewPluginManager(dir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	defer pm.Close()

	if err := pm.EnablePlugin("entity_display"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	result := pm.RenderSlot(context.Background(), "resource_detail_sidebar", map[string]any{
		"entity": map[string]any{
			"name": "My Resource",
		},
	}, nil)

	if !strings.Contains(result, "My Resource") {
		t.Errorf("expected output to contain 'My Resource', got %q", result)
	}

	expected := "<span>My Resource</span>"
	if result != expected {
		t.Errorf("expected %q, got %q", expected, result)
	}
}

// maxWaitPlugins writes two plugins injecting into page_bottom: "alpha", whose
// injection is registered with alphaOpts as mah.inject's third argument (empty
// for none), and "bravo", with no options. Alphabetical order puts alpha first,
// so a render that stops at alpha never reaches bravo, and one that skips alpha
// still does.
func maxWaitPlugins(t *testing.T, alphaOpts string) (*PluginManager, *lua.LState) {
	t.Helper()
	dir := t.TempDir()
	args := `"page_bottom", function(ctx) return "<b>alpha</b>" end`
	if alphaOpts != "" {
		args += ", " + alphaOpts
	}
	writePlugin(t, dir, "alpha", `
plugin = { name = "alpha", version = "1.0", description = "optional card" }
function init()
    mah.inject(`+args+`)
end
`)
	writePlugin(t, dir, "bravo", `
plugin = { name = "bravo", version = "1.0", description = "always renders" }
function init()
    mah.inject("page_bottom", function(ctx) return "<b>bravo</b>" end)
end
`)
	pm, err := NewPluginManager(dir)
	if err != nil {
		t.Fatalf("NewPluginManager: %v", err)
	}
	t.Cleanup(pm.Close)
	for _, name := range []string{"alpha", "bravo"} {
		if err := pm.EnablePlugin(name); err != nil {
			t.Fatalf("EnablePlugin(%s): %v", name, err)
		}
	}
	return pm, stateForPlugin(t, pm, "alpha")
}

// holdVMLock takes L's VM lock on the test's behalf, standing in for a job
// chunk or a hook that holds the plugin's VM, and returns the release. The
// release is idempotent and also registered as cleanup, so a failing test
// cannot leave pm.Close waiting on a lock nobody gives back.
func holdVMLock(t *testing.T, pm *PluginManager, L *lua.LState) func() {
	t.Helper()
	mu := pm.LockVM(L)
	if mu == nil {
		t.Fatal("could not take the VM lock")
	}
	var once sync.Once
	release := func() { once.Do(mu.Unlock) }
	t.Cleanup(release)
	return release
}

// An injection that asked for max_wait gives up on a busy VM after about that
// long and is left out of the render, while another plugin's injection in the
// same slot renders as usual.
func TestRenderSlot_MaxWaitSkipsABusyPlugin(t *testing.T) {
	pm, L := maxWaitPlugins(t, `{ max_wait = 0.05 }`)
	holdVMLock(t, pm, L)

	start := time.Now()
	out := pm.RenderSlot(context.Background(), "page_bottom", map[string]any{}, nil)
	elapsed := time.Since(start)

	if out != "<b>bravo</b>" {
		t.Fatalf("got %q, want only bravo's injection: alpha's VM is busy and alpha asked not to be waited for", out)
	}
	if elapsed < 40*time.Millisecond {
		t.Fatalf("returned after %s; alpha's injection should have been waited for up to its max_wait first", elapsed)
	}
	// Generous: the point is that it did not wait for the holder, which never
	// releases while RenderSlot runs.
	if elapsed > time.Second {
		t.Fatalf("returned after %s, far past alpha's 50ms max_wait", elapsed)
	}
}

// A busy plugin's skip is logged, but not on every render: a plugin that is
// busy for a minute would otherwise write a line per slot per page.
func TestRenderSlot_MaxWaitSkipIsLoggedOncePerPlugin(t *testing.T) {
	pm, L := maxWaitPlugins(t, `{ max_wait = 0.01 }`)
	holdVMLock(t, pm, L)

	var buf bytes.Buffer
	log.SetOutput(&buf)
	defer log.SetOutput(os.Stderr)
	for i := 0; i < 3; i++ {
		pm.RenderSlot(context.Background(), "page_bottom", map[string]any{}, nil)
	}
	log.SetOutput(os.Stderr)

	if got := strings.Count(buf.String(), "skipped"); got != 1 {
		t.Fatalf("logged %d skip lines for three skipped renders, want 1:\n%s", got, buf.String())
	}
	if !strings.Contains(buf.String(), `"alpha"`) || !strings.Contains(buf.String(), "busy") {
		t.Fatalf("skip line should name the plugin and say it was busy:\n%s", buf.String())
	}
}

// Without max_wait nothing changes: the render waits for the VM however long
// that takes, and then renders the injection.
func TestRenderSlot_WithoutMaxWaitStillWaitsForTheVM(t *testing.T) {
	pm, L := maxWaitPlugins(t, "")
	release := holdVMLock(t, pm, L)
	go func() {
		time.Sleep(200 * time.Millisecond)
		release()
	}()

	start := time.Now()
	out := pm.RenderSlot(context.Background(), "page_bottom", map[string]any{}, nil)
	elapsed := time.Since(start)

	if out != "<b>alpha</b><b>bravo</b>" {
		t.Fatalf("got %q, want both injections once the VM was free", out)
	}
	if elapsed < 150*time.Millisecond {
		t.Fatalf("returned after %s, before the holder released the VM at 200ms", elapsed)
	}
}

// A request abandoned while a max_wait injection waits stops the render, as it
// does without the option: the slot's remaining injections are not run for a
// page nobody will see. Bravo is free, so only a stop leaves it out.
func TestRenderSlot_MaxWaitCancelledRequestStillStops(t *testing.T) {
	pm, L := maxWaitPlugins(t, `{ max_wait = 3 }`)
	holdVMLock(t, pm, L)

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()

	start := time.Now()
	out := pm.RenderSlot(ctx, "page_bottom", map[string]any{}, nil)
	elapsed := time.Since(start)

	if out != "" {
		t.Fatalf("got %q, want nothing rendered for an abandoned request", out)
	}
	if elapsed > time.Second {
		t.Fatalf("waited %s after the request was cancelled at 50ms", elapsed)
	}
}

// A nil request context is accepted by RenderSlot, and a max_wait injection
// must not dereference it when its wait runs out.
func TestRenderSlot_MaxWaitWithNilRequestContext(t *testing.T) {
	pm, L := maxWaitPlugins(t, `{ max_wait = 0.01 }`)
	holdVMLock(t, pm, L)

	//lint:ignore SA1012 RenderSlot documents nil as "no request", and this test covers it
	out := pm.RenderSlot(nil, "page_bottom", map[string]any{}, nil)
	if out != "<b>bravo</b>" {
		t.Fatalf("got %q, want only bravo's injection", out)
	}
}

// A max_wait outside (0, 5], of the wrong type, an options argument that is not
// a table, or a misspelled key fails the load and names the field: an
// injection that silently waits without bound is what the option is there to
// prevent.
func TestInject_InvalidMaxWaitFailsTheLoad(t *testing.T) {
	cases := map[string]string{
		"zero":           `{ max_wait = 0 }`,
		"negative":       `{ max_wait = -1 }`,
		"over five":      `{ max_wait = 5.5 }`,
		"string":         `{ max_wait = "1" }`,
		"nan":            `{ max_wait = 0/0 }`,
		"sub-nanosecond": `{ max_wait = 1e-10 }`,
		"not a table":    `"fast"`,
		"unknown key":    `{ maxwait = 1 }`,
	}
	for name, opts := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			writePlugin(t, dir, "bad", `
plugin = { name = "bad", version = "1.0", description = "bad options" }
function init()
    mah.inject("page_bottom", function(ctx) return "" end, `+opts+`)
end
`)
			pm, err := NewPluginManager(dir)
			if err != nil {
				t.Fatalf("NewPluginManager: %v", err)
			}
			defer pm.Close()
			err = pm.EnablePlugin("bad")
			if err == nil {
				t.Fatalf("mah.inject accepted options %s", opts)
			}
			if !strings.Contains(err.Error(), "max_wait") {
				t.Fatalf("load error %q does not name max_wait", err)
			}
		})
	}
}

// The bounds are inclusive at five and the options table may be empty.
func TestInject_ValidOptionsLoad(t *testing.T) {
	for _, opts := range []string{`{ max_wait = 5 }`, `{ max_wait = 0.001 }`, `{}`, `nil`} {
		pm, _ := maxWaitPlugins(t, opts)
		if out := pm.RenderSlot(context.Background(), "page_bottom", map[string]any{}, nil); out != "<b>alpha</b><b>bravo</b>" {
			t.Fatalf("options %s: got %q, want both injections from a free VM", opts, out)
		}
	}
}
