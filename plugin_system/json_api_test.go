package plugin_system

import (
	"context"
	"testing"
)

func TestJsonEncode_String(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "json-test", `
plugin = { name = "json-test", version = "1.0", description = "json api test" }
function init()
    mah.inject("page_bottom", function(ctx)
        return mah.json.encode("hello")
    end)
end
`)
	mgr, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()

	if err := mgr.EnablePlugin("json-test"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	html := mgr.RenderSlot(context.Background(), "page_bottom", map[string]any{}, nil)
	if html != `"hello"` {
		t.Errorf("expected '\"hello\"', got %q", html)
	}
}

func TestJsonEncode_Table(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "json-test", `
plugin = { name = "json-test", version = "1.0", description = "json api test" }
function init()
    mah.inject("page_bottom", function(ctx)
        local result = mah.json.encode({name = "test", value = 42})
        -- Parse it back to verify it's valid JSON
        local decoded = mah.json.decode(result)
        return decoded.name .. "|" .. tostring(decoded.value)
    end)
end
`)
	mgr, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()

	if err := mgr.EnablePlugin("json-test"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	html := mgr.RenderSlot(context.Background(), "page_bottom", map[string]any{}, nil)
	if html != "test|42" {
		t.Errorf("expected 'test|42', got %q", html)
	}
}

func TestJsonEncode_Array(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "json-test", `
plugin = { name = "json-test", version = "1.0", description = "json api test" }
function init()
    mah.inject("page_bottom", function(ctx)
        local result = mah.json.encode({"a", "b", "c"})
        return result
    end)
end
`)
	mgr, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()

	if err := mgr.EnablePlugin("json-test"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	html := mgr.RenderSlot(context.Background(), "page_bottom", map[string]any{}, nil)
	if html != `["a","b","c"]` {
		t.Errorf("expected '[\"a\",\"b\",\"c\"]', got %q", html)
	}
}

func TestJsonEncode_ExplicitEmptyArray(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "json-test", `
plugin = { name = "json-test", version = "1.0", description = "json api test" }
function init()
    mah.inject("page_bottom", function(ctx)
        return mah.json.encode({items = mah.json.array({})})
    end)
end
`)
	mgr, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()

	if err := mgr.EnablePlugin("json-test"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	html := mgr.RenderSlot(context.Background(), "page_bottom", map[string]any{}, nil)
	if html != `{"items":[]}` {
		t.Errorf("expected an explicit empty JSON array, got %q", html)
	}
}

func TestJsonEncode_NestedArrayInObject(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "json-test", `
plugin = { name = "json-test", version = "1.0", description = "json api test" }
function init()
    mah.inject("page_bottom", function(ctx)
        local result = mah.json.encode({urls = {"http://a.com", "http://b.com"}})
        local decoded = mah.json.decode(result)
        return tostring(#decoded.urls) .. "|" .. decoded.urls[1]
    end)
end
`)
	mgr, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()

	if err := mgr.EnablePlugin("json-test"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	html := mgr.RenderSlot(context.Background(), "page_bottom", map[string]any{}, nil)
	if html != "2|http://a.com" {
		t.Errorf("expected '2|http://a.com', got %q", html)
	}
}

func TestJsonDecode_Object(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "json-test", `
plugin = { name = "json-test", version = "1.0", description = "json api test" }
function init()
    mah.inject("page_bottom", function(ctx)
        local obj = mah.json.decode('{"image":{"url":"https://example.com/img.png"}}')
        return obj.image.url
    end)
end
`)
	mgr, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()

	if err := mgr.EnablePlugin("json-test"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	html := mgr.RenderSlot(context.Background(), "page_bottom", map[string]any{}, nil)
	if html != "https://example.com/img.png" {
		t.Errorf("expected 'https://example.com/img.png', got %q", html)
	}
}

func TestJsonDecode_Array(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "json-test", `
plugin = { name = "json-test", version = "1.0", description = "json api test" }
function init()
    mah.inject("page_bottom", function(ctx)
        local arr = mah.json.decode('[1, 2, 3]')
        return tostring(#arr) .. "|" .. tostring(arr[2])
    end)
end
`)
	mgr, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()

	if err := mgr.EnablePlugin("json-test"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	html := mgr.RenderSlot(context.Background(), "page_bottom", map[string]any{}, nil)
	if html != "3|2" {
		t.Errorf("expected '3|2', got %q", html)
	}
}

func TestJsonDecode_InvalidJson(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "json-test", `
plugin = { name = "json-test", version = "1.0", description = "json api test" }
function init()
    mah.inject("page_bottom", function(ctx)
        local val, err = mah.json.decode("not json at all")
        if val then
            return "unexpected"
        end
        return "error:" .. tostring(err ~= nil)
    end)
end
`)
	mgr, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()

	if err := mgr.EnablePlugin("json-test"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	html := mgr.RenderSlot(context.Background(), "page_bottom", map[string]any{}, nil)
	if html != "error:true" {
		t.Errorf("expected 'error:true', got %q", html)
	}
}

func TestJsonEncode_Boolean(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "json-test", `
plugin = { name = "json-test", version = "1.0", description = "json api test" }
function init()
    mah.inject("page_bottom", function(ctx)
        local result = mah.json.encode({enabled = true, disabled = false})
        local decoded = mah.json.decode(result)
        return tostring(decoded.enabled) .. "|" .. tostring(decoded.disabled)
    end)
end
`)
	mgr, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()

	if err := mgr.EnablePlugin("json-test"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	html := mgr.RenderSlot(context.Background(), "page_bottom", map[string]any{}, nil)
	if html != "true|false" {
		t.Errorf("expected 'true|false', got %q", html)
	}
}

func TestJsonEncode_Nil(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "json-test", `
plugin = { name = "json-test", version = "1.0", description = "json api test" }
function init()
    mah.inject("page_bottom", function(ctx)
        return mah.json.encode(nil)
    end)
end
`)
	mgr, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()

	if err := mgr.EnablePlugin("json-test"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	html := mgr.RenderSlot(context.Background(), "page_bottom", map[string]any{}, nil)
	if html != "null" {
		t.Errorf("expected 'null', got %q", html)
	}
}

// A table inside itself, one nested without end, and tables that all name each other used to
// end the whole server.
func TestJsonEncode_TableInItself(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "json-test", `
plugin = { name = "json-test", version = "1.0", description = "json api test" }
function init()
    mah.inject("page_bottom", function(ctx)
        local function err(v) local text, e = mah.json.encode(v) return tostring(text) .. ": " .. e end
        local shared = { 1 }
        local itself = {}
        itself.list = { itself }
        local deep = {}
        for _ = 1, 100000 do deep = { deep } end
        local people = {}
        for i = 1, 12 do people[i] = { relatives = {} } end
        for i, one in ipairs(people) do for j, other in ipairs(people) do if j > i then one.relatives[#one.relatives + 1] = other end end end
        for _ = 1, 25 do people = { people, people } end
        return mah.json.encode({ a = shared, b = shared }) .. "; " .. err(itself) .. "; " .. err(deep) .. "; " .. err(people)
    end)
end
`)
	mgr, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	if err := mgr.EnablePlugin("json-test"); err != nil {
		t.Fatal(err)
	}
	if html := mgr.RenderSlot(context.Background(), "page_bottom", map[string]any{}, nil); html != `{"a":[1],"b":[1]}; nil: a table contains itself; nil: tables are nested more than 200 deep; nil: more than 2000000 values, which usually means that a table stands in many places` {
		t.Errorf("got %q", html)
	}
}
