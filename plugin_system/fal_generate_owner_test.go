package plugin_system

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

// falGeneratePage loads the bundled fal-ai plugin with stubbed host modules and
// returns a function that submits its Generate page as a caller with the given
// principal table (Lua source). The stub runs mah.start_job's closure inline,
// answers fal.ai with a finished image, and records the options handed to
// mah.db.create_resource_from_url and whether fal.ai was called at all.
func falGeneratePage(t *testing.T) (func(principal string) (opts *lua.LTable, falCalled bool), *lua.LState) {
	t.Helper()
	L := lua.NewState()
	t.Cleanup(L.Close)
	if err := L.DoString(`
		pages = {}
		fal_called = false
		create_opts = nil
		defer_jobs = false
		queued = nil
		job_failure = nil
		visible_group = nil
		local noop = function() end
		mah = setmetatable({
			page = function(name, fn) pages[name] = fn end,
			get_setting = function() return "test-key" end,
			start_job = function(label, fn)
				if defer_jobs then queued = fn return "jid" end
				fn("jid") return "jid"
			end,
			job_fail = function(jid, msg) job_failure = msg end,
			db = {
				-- Under the live binding a group outside the actor's current
				-- scope reads as absent.
				get_group = function(id)
					if visible_group == id then return { id = id } end
					return nil
				end,
				create_resource_from_url = function(url, opts)
					create_opts = opts
					return { id = 7 }
				end,
			},
			http = {
				post_sync = function(url, body)
					fal_called = true
					submitted_url = url
					submitted_body = body
					return { status_code = 200, body = '{"status_url":"https://queue.fal.run/s","response_url":"https://queue.fal.run/r"}' }
				end,
				get_sync = function(url)
					if url == "https://queue.fal.run/s" then
						return { status_code = 200, body = '{"status":"COMPLETED"}' }
					end
					return { status_code = 200, body = '{"images":[{"url":"https://fal.media/out.jpg"}]}' }
				end,
			},
		}, { __index = function() return noop end })
	`); err != nil {
		t.Fatal(err)
	}
	pm := &PluginManager{}
	mah := L.GetGlobal("mah").(*lua.LTable)
	pm.registerJsonModule(L, mah)
	pm.registerUtilModule(L, mah)
	if err := L.DoFile(filepath.Join("..", "plugins", "fal-ai", "plugin.lua")); err != nil {
		t.Fatal(err)
	}
	if err := L.DoString("init()"); err != nil {
		t.Fatal(err)
	}
	return func(principal string) (*lua.LTable, bool) {
		if err := L.DoString(`fal_called = false; create_opts = nil; job_failure = nil
			page_html = pages["generate"]({ method = "POST", params = { prompt = "a cat" }, principal = ` + principal + ` })`); err != nil {
			t.Fatal(err)
		}
		opts, _ := L.GetGlobal("create_opts").(*lua.LTable)
		return opts, lua.LVAsBool(L.GetGlobal("fal_called"))
	}, L
}

// A group-limited caller's mah.db refuses a resource with no owner, so the
// Generate page must place the result in that caller's scope group, or every
// generation is billed and then fails to save (#137).
func TestFalGeneratePlacesAScopedCallersResultInItsScopeGroup(t *testing.T) {
	submit, L := falGeneratePage(t)
	if err := L.DoString("visible_group = 42"); err != nil {
		t.Fatal(err)
	}

	opts, called := submit(`{ userId = 3, role = "user", isAdmin = false, scopeGroupId = 42 }`)
	if !called || opts == nil {
		t.Fatalf("generation did not reach the save step (fal called %v)", called)
	}
	if got := opts.RawGetString("owner_id"); got != lua.LNumber(42) {
		t.Fatalf("scoped caller's result owner_id = %v, want 42", got)
	}

	// An unscoped caller keeps the old behaviour: no owner is forced.
	opts, called = submit(`{ userId = 1, role = "admin", isAdmin = true }`)
	if !called || opts == nil {
		t.Fatalf("admin generation did not reach the save step (fal called %v)", called)
	}
	if got := opts.RawGetString("owner_id"); got != lua.LNil {
		t.Fatalf("unscoped caller's result owner_id = %v, want none", got)
	}
}

// The scope group is read when the page is submitted, but the job may run much
// later. If the caller was moved out of that group while the job was queued the
// live mah.db binding no longer reaches it, and the job must fail before it
// pays fal.ai rather than after.
func TestFalGenerateChecksPlacementInsideTheJobBeforeThePaidCall(t *testing.T) {
	submit, L := falGeneratePage(t)
	run := func(src string) {
		t.Helper()
		if err := L.DoString(src); err != nil {
			t.Fatal(err)
		}
	}

	// Queue the job as a caller scoped to group 42, then move the caller to a
	// disjoint group before the queued callback runs.
	run("defer_jobs = true; visible_group = 42")
	submit(`{ userId = 3, role = "user", isAdmin = false, scopeGroupId = 42 }`)
	run("assert(queued, 'job was not queued'); visible_group = 99; fal_called = false; create_opts = nil")
	run(`queued("jid")`)
	if lua.LVAsBool(L.GetGlobal("fal_called")) {
		t.Fatal("fal.ai was called although the queued job can no longer place its result")
	}
	if L.GetGlobal("create_opts") != lua.LNil {
		t.Fatal("a resource was created from an invalid placement")
	}
	if L.GetGlobal("job_failure") == lua.LNil {
		t.Fatal("the job did not fail on an invalid placement")
	}

	// Still in scope when it runs: the paid call and the save go ahead.
	run("defer_jobs = true; job_failure = nil; visible_group = 42")
	submit(`{ userId = 3, role = "user", isAdmin = false, scopeGroupId = 42 }`)
	run("fal_called = false; create_opts = nil; queued('jid')")
	if !lua.LVAsBool(L.GetGlobal("fal_called")) || L.GetGlobal("create_opts") == lua.LNil {
		t.Fatal("a job with a valid placement did not reach fal.ai and the save")
	}
}

func TestFalGenerateNewModelsMapLiveSchemasAndRememberSelection(t *testing.T) {
	_, L := falGeneratePage(t)

	for _, tc := range []struct {
		name, params, endpoint string
		want                   map[string]any
		absent                 []string
	}{
		{
			name:     "nano banana 3 transparent forces png and 8K",
			params:   `{prompt="a logo", model="nanobanana3", resolution="8K", aspect_ratio="16:9", background="transparent", output_format="jpeg", thinking_level="high", enable_web_search="true", enable_image_search="true"}`,
			endpoint: "https://queue.fal.run/google/nano-banana-3",
			want:     map[string]any{"resolution": "8K", "aspect_ratio": "16:9", "background": "transparent", "output_format": "png", "thinking_level": "high", "enable_web_search": true, "enable_image_search": true},
		},
		{
			name:     "flux 3.1 shifts safety tolerance and lowercases resolution",
			params:   `{prompt="a cat", model="flux31", resolution="4K", aspect_ratio="3:2", safety_tolerance="6", output_format="webp", enable_prompt_expansion="false"}`,
			endpoint: "https://queue.fal.run/blackforestlabs/flux-3.1/text-to-image",
			want:     map[string]any{"resolution": "4k", "aspect_ratio": "3:2", "safety_tolerance": float64(4), "output_format": "jpeg", "enable_prompt_expansion": false},
			absent:   []string{"seed", "image_size"},
		},
		{
			name:     "gpt image 2.6 sunburst sends reasoning effort and safety checker",
			params:   `{prompt="a poster", model="gptimage26_sunburst", aspect_ratio="16:9", quality="max", reasoning_effort="medium", background="opaque", output_format="webp", output_compression="85", enable_safety_checker="true"}`,
			endpoint: "https://queue.fal.run/openai/gpt-image-2.6/sunburst/text-to-image",
			want:     map[string]any{"image_size": "landscape_16_9", "quality": "max", "reasoning_effort": "medium", "background": "opaque", "output_format": "webp", "output_compression": float64(85), "enable_safety_checker": true},
		},
		{
			name:     "seedream 5.5 transparent forces png",
			params:   `{prompt="a sticker", model="seedream55", aspect_ratio="1:1", background="transparent", output_format="jpeg", enable_safety_checker="true"}`,
			endpoint: "https://queue.fal.run/bytedance/seedream/v5.5/text-to-image",
			want:     map[string]any{"image_size": "square_hd", "background": "transparent", "output_format": "png", "watermark": false, "enable_safety_checker": true},
		},
		{
			name:     "ideogram 4.6 maps quality and omits unsupported format",
			params:   `{prompt="a sign", model="ideogram_v46", aspect_ratio="4:3", quality="very_low", background="transparent", enable_prompt_expansion="true", seed="123"}`,
			endpoint: "https://queue.fal.run/ideogram/v4.6",
			want:     map[string]any{"image_size": "landscape_4_3", "quality": "very_low", "background": "transparent", "enable_prompt_expansion": true, "seed": float64(123)},
			absent:   []string{"output_format", "resolution"},
		},
		{
			name:     "mai 2.7 uses native 3:2 preset and 2K resolution",
			params:   `{prompt="a landscape", model="mai27", aspect_ratio="3:2", resolution="4K", background="transparent", output_format="jpeg"}`,
			endpoint: "https://queue.fal.run/microsoft/mai-image-2.7/text-to-image",
			want:     map[string]any{"image_size": "landscape_3_2", "resolution": "2K", "background": "transparent", "output_format": "png"},
		},
		{
			name:     "fibo 2.0 passes style preset and deterministic seed",
			params:   `{prompt="street photo", model="fibo2", aspect_ratio="3:2", resolution="2K", fibo2_style="Kodak Film"}`,
			endpoint: "https://queue.fal.run/bria/fibo-2/generate",
			want:     map[string]any{"aspect_ratio": "3:2", "resolution": "2K", "style": "Kodak Film", "seed": float64(5555)},
			absent:   []string{"output_format"},
		},
		{
			name:     "kling v4 snaps 1K up to 2K",
			params:   `{prompt="a mountain", model="kling4", aspect_ratio="16:9", resolution="1K"}`,
			endpoint: "https://queue.fal.run/kling/v4/text-to-image",
			want:     map[string]any{"aspect_ratio": "16:9", "resolution": "2K", "result_type": "single", "num_images": float64(1)},
			absent:   []string{"output_format"},
		},
		{
			name:     "recraft v4.1 flash v2 parses hex palette",
			params:   `{prompt="icon", model="recraft_v41_flash", aspect_ratio="1:1", recraft_colors="#2f80ed", recraft_background_color="#ffffff"}`,
			endpoint: "https://queue.fal.run/recraft/v4.1/flash/v2/text-to-image",
			want:     map[string]any{"image_size": "square_hd", "enable_safety_checker": true},
			absent:   []string{"style_id", "output_format"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := L.DoString(`submitted_url = nil; submitted_body = nil; job_failure = nil
				page_html = pages["generate"]({ method = "POST", params = ` + tc.params + `, principal = { userId = 1, role = "admin", isAdmin = true } })`); err != nil {
				t.Fatal(err)
			}
			if L.GetGlobal("job_failure") != lua.LNil {
				t.Fatalf("unexpected job failure: %s", L.GetGlobal("job_failure").String())
			}
			gotURL := L.GetGlobal("submitted_url").String()
			if gotURL != tc.endpoint {
				t.Fatalf("endpoint = %q, want %q", gotURL, tc.endpoint)
			}
			var payload map[string]any
			if err := json.Unmarshal([]byte(L.GetGlobal("submitted_body").String()), &payload); err != nil {
				t.Fatal(err)
			}
			for k, wantVal := range tc.want {
				if payload[k] != wantVal {
					t.Errorf("payload[%q] = %#v, want %#v (full: %v)", k, payload[k], wantVal, payload)
				}
			}
			for _, k := range tc.absent {
				if _, ok := payload[k]; ok {
					t.Errorf("payload unexpectedly contained %q: %v", k, payload)
				}
			}
			// Generate Another should preserve the selected model.
			html := L.GetGlobal("page_html").String()
			if !strings.Contains(html, `selected>`) {
				t.Errorf("Generate Another form did not keep the submitted model selected")
			}
		})
	}
}
