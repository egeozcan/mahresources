package plugin_system

import (
	"path/filepath"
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
				post_sync = function(url)
					fal_called = true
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
