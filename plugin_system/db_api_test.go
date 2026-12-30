package plugin_system

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type mockQuerier struct{}

func (m *mockQuerier) GetNoteData(id uint) (map[string]any, error) {
	if id == 1 {
		return map[string]any{"id": float64(1), "name": "Test Note", "description": "A note"}, nil
	}
	return nil, fmt.Errorf("not found")
}

func (m *mockQuerier) GetSeriesData(id uint) (map[string]any, error) {
	if id == 1 {
		return map[string]any{"id": float64(1), "name": "Test Series", "slug": "test-series", "meta": "{}"}, nil
	}
	return nil, fmt.Errorf("not found")
}

func (m *mockQuerier) GetResourceData(id uint) (map[string]any, error) {
	if id == 1 {
		return map[string]any{"id": float64(1), "name": "test.jpg", "content_type": "image/jpeg"}, nil
	}
	return nil, fmt.Errorf("not found")
}

func (m *mockQuerier) GetGroupData(id uint) (map[string]any, error) {
	if id == 1 {
		return map[string]any{"id": float64(1), "name": "Test Group"}, nil
	}
	return nil, fmt.Errorf("not found")
}

func (m *mockQuerier) GetTagData(id uint) (map[string]any, error) {
	if id == 1 {
		return map[string]any{"id": float64(1), "name": "test-tag"}, nil
	}
	return nil, fmt.Errorf("not found")
}

func (m *mockQuerier) GetCategoryData(id uint) (map[string]any, error) {
	if id == 1 {
		return map[string]any{"id": float64(1), "name": "Test Category"}, nil
	}
	return nil, fmt.Errorf("not found")
}

func (m *mockQuerier) GetNoteTypeData(id uint) (map[string]any, error) {
	if id == 1 {
		return map[string]any{"id": float64(1), "name": "Meeting"}, nil
	}
	return nil, nil
}

func (m *mockQuerier) GetResourceCategoryData(id uint) (map[string]any, error) {
	if id == 1 {
		return map[string]any{"id": float64(1), "name": "Photos"}, nil
	}
	return nil, nil
}

func (m *mockQuerier) ListTags(filter map[string]any) ([]map[string]any, error) {
	all := []map[string]any{
		{"id": float64(1), "name": "tag-a"},
		{"id": float64(2), "name": "tag-b"},
	}
	name, _ := filter["name"].(string)
	if name == "" {
		return all, nil
	}
	var matched []map[string]any
	for _, t := range all {
		if t["name"] == name {
			matched = append(matched, t)
		}
	}
	return matched, nil
}

func (m *mockQuerier) ListCategories(filter map[string]any) ([]map[string]any, error) {
	return []map[string]any{{"id": float64(1), "name": "Cat A"}}, nil
}

func (m *mockQuerier) ListNoteTypes(filter map[string]any) ([]map[string]any, error) {
	return []map[string]any{{"id": float64(1), "name": "Meeting"}}, nil
}

func (m *mockQuerier) ListResourceCategories(filter map[string]any) ([]map[string]any, error) {
	return []map[string]any{{"id": float64(1), "name": "Photos"}}, nil
}

func (m *mockQuerier) GetRelationTypeData(id uint) (map[string]any, error) {
	if id == 1 {
		return map[string]any{"id": float64(1), "name": "parent-of", "from_category_id": float64(2)}, nil
	}
	return nil, nil
}

func (m *mockQuerier) ListRelationTypes(filter map[string]any) ([]map[string]any, error) {
	return []map[string]any{{"id": float64(1), "name": "parent-of"}}, nil
}

func (m *mockQuerier) ListGroupRelations(filter map[string]any) ([]map[string]any, error) {
	return []map[string]any{{"id": float64(1), "name": "mother", "from_group_id": float64(1), "to_group_id": float64(2), "relation_type_id": float64(1)}}, nil
}

func (m *mockQuerier) GetSavedMRQLQueryData(id uint) (map[string]any, error) {
	if id == 1 {
		return map[string]any{"id": float64(1), "name": "All notes", "query": "type = note"}, nil
	}
	return nil, nil
}

func (m *mockQuerier) ListSavedMRQLQueries(filter map[string]any) ([]map[string]any, error) {
	return []map[string]any{{"id": float64(1), "name": "All notes"}}, nil
}

func (m *mockQuerier) QueryNotes(filter map[string]any) ([]map[string]any, error) {
	return []map[string]any{
		{"id": float64(1), "name": "Note 1"},
		{"id": float64(2), "name": "Note 2"},
	}, nil
}

func (m *mockQuerier) QueryResources(filter map[string]any) ([]map[string]any, error) {
	return []map[string]any{
		{"id": float64(1), "name": "file.jpg"},
	}, nil
}

func (m *mockQuerier) QueryGroups(filter map[string]any) ([]map[string]any, error) {
	return []map[string]any{
		{"id": float64(1), "name": "Group A"},
	}, nil
}

func (m *mockQuerier) CountNotes(filter map[string]any) (int64, error)     { return 0, nil }
func (m *mockQuerier) CountResources(filter map[string]any) (int64, error) { return 0, nil }
func (m *mockQuerier) CountGroups(filter map[string]any) (int64, error)    { return 0, nil }

func (m *mockQuerier) OpenResourceFile(id uint) (io.ReadCloser, int64, error) {
	return nil, 0, fmt.Errorf("not found")
}

func (m *mockQuerier) GetResourceFileData(id uint) (string, string, error) {
	if id == 1 {
		return base64.StdEncoding.EncodeToString([]byte("fake-image-data")), "image/jpeg", nil
	}
	return "", "", fmt.Errorf("not found")
}

func (m *mockQuerier) CreateResourceFromURL(_ context.Context, url string, options map[string]any) (map[string]any, error) {
	name := "downloaded.jpg"
	if n, ok := options["name"].(string); ok {
		name = n
	}
	return map[string]any{
		"id":           float64(42),
		"name":         name,
		"content_type": "image/jpeg",
	}, nil
}

func (m *mockQuerier) AddResourceVersionFromURL(_ context.Context, resourceID uint, url string, comment string) (map[string]any, error) {
	if resourceID == 0 {
		return nil, fmt.Errorf("resource not found")
	}
	return map[string]any{
		"id":             float64(99),
		"resource_id":    float64(resourceID),
		"version_number": float64(2),
		"content_type":   "image/jpeg",
		"file_size":      float64(12345),
		"hash":           "abc123",
	}, nil
}

func (m *mockQuerier) CreateResourceFromData(base64Data string, options map[string]any) (map[string]any, error) {
	if base64Data == "" {
		return nil, fmt.Errorf("empty data")
	}
	if _, err := base64.StdEncoding.DecodeString(base64Data); err != nil {
		return nil, fmt.Errorf("invalid base64 data: %w", err)
	}
	name := "uploaded.bin"
	if n, ok := options["name"].(string); ok {
		name = n
	}
	return map[string]any{
		"id":           float64(43),
		"name":         name,
		"content_type": "application/octet-stream",
	}, nil
}

func TestDbApi_GetNote(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "db-test", `
plugin = { name = "db-test", version = "1.0", description = "db api test" }
function init()
    mah.inject("page_bottom", function(ctx)
        local note = mah.db.get_note(1)
        if note then
            return note.name
        end
        return "not found"
    end)
end
`)
	mgr, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	mgr.SetEntityQuerier(&mockQuerier{})

	if err := mgr.EnablePlugin("db-test"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	html := mgr.RenderSlot(context.Background(), "page_bottom", map[string]any{}, nil)
	if html != "Test Note" {
		t.Errorf("expected 'Test Note', got %q", html)
	}
}

func TestDbApi_GetNoteNotFound(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "db-test", `
plugin = { name = "db-test", version = "1.0", description = "db api test" }
function init()
    mah.inject("page_bottom", function(ctx)
        local note = mah.db.get_note(999)
        if note then
            return "found"
        end
        return "nil"
    end)
end
`)
	mgr, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	mgr.SetEntityQuerier(&mockQuerier{})

	if err := mgr.EnablePlugin("db-test"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	html := mgr.RenderSlot(context.Background(), "page_bottom", map[string]any{}, nil)
	if html != "nil" {
		t.Errorf("expected 'nil', got %q", html)
	}
}

func TestDbApi_GetResource(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "db-test", `
plugin = { name = "db-test", version = "1.0", description = "db api test" }
function init()
    mah.inject("page_bottom", function(ctx)
        local r = mah.db.get_resource(1)
        if r then
            return r.name .. "|" .. r.content_type
        end
        return "not found"
    end)
end
`)
	mgr, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	mgr.SetEntityQuerier(&mockQuerier{})

	if err := mgr.EnablePlugin("db-test"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	html := mgr.RenderSlot(context.Background(), "page_bottom", map[string]any{}, nil)
	if html != "test.jpg|image/jpeg" {
		t.Errorf("expected 'test.jpg|image/jpeg', got %q", html)
	}
}

func TestDbApi_GetGroup(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "db-test", `
plugin = { name = "db-test", version = "1.0", description = "db api test" }
function init()
    mah.inject("page_bottom", function(ctx)
        local g = mah.db.get_group(1)
        if g then
            return g.name
        end
        return "not found"
    end)
end
`)
	mgr, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	mgr.SetEntityQuerier(&mockQuerier{})

	if err := mgr.EnablePlugin("db-test"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	html := mgr.RenderSlot(context.Background(), "page_bottom", map[string]any{}, nil)
	if html != "Test Group" {
		t.Errorf("expected 'Test Group', got %q", html)
	}
}

func TestDbApi_GetTag(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "db-test", `
plugin = { name = "db-test", version = "1.0", description = "db api test" }
function init()
    mah.inject("page_bottom", function(ctx)
        local tag = mah.db.get_tag(1)
        if tag then
            return tag.name
        end
        return "not found"
    end)
end
`)
	mgr, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	mgr.SetEntityQuerier(&mockQuerier{})

	if err := mgr.EnablePlugin("db-test"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	html := mgr.RenderSlot(context.Background(), "page_bottom", map[string]any{}, nil)
	if html != "test-tag" {
		t.Errorf("expected 'test-tag', got %q", html)
	}
}

func TestDbApi_GetCategory(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "db-test", `
plugin = { name = "db-test", version = "1.0", description = "db api test" }
function init()
    mah.inject("page_bottom", function(ctx)
        local cat = mah.db.get_category(1)
        if cat then
            return cat.name
        end
        return "not found"
    end)
end
`)
	mgr, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	mgr.SetEntityQuerier(&mockQuerier{})

	if err := mgr.EnablePlugin("db-test"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	html := mgr.RenderSlot(context.Background(), "page_bottom", map[string]any{}, nil)
	if html != "Test Category" {
		t.Errorf("expected 'Test Category', got %q", html)
	}
}

func TestDbApi_QueryNotes(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "db-test", `
plugin = { name = "db-test", version = "1.0", description = "db api test" }
function init()
    mah.inject("page_bottom", function(ctx)
        local notes = mah.db.query_notes({limit = 10})
        if notes then
            return tostring(#notes)
        end
        return "0"
    end)
end
`)
	mgr, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	mgr.SetEntityQuerier(&mockQuerier{})

	if err := mgr.EnablePlugin("db-test"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	html := mgr.RenderSlot(context.Background(), "page_bottom", map[string]any{}, nil)
	if html != "2" {
		t.Errorf("expected '2', got %q", html)
	}
}

func TestDbApi_QueryResources(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "db-test", `
plugin = { name = "db-test", version = "1.0", description = "db api test" }
function init()
    mah.inject("page_bottom", function(ctx)
        local resources = mah.db.query_resources({limit = 5})
        if resources then
            return resources[1].name
        end
        return "none"
    end)
end
`)
	mgr, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	mgr.SetEntityQuerier(&mockQuerier{})

	if err := mgr.EnablePlugin("db-test"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	html := mgr.RenderSlot(context.Background(), "page_bottom", map[string]any{}, nil)
	if html != "file.jpg" {
		t.Errorf("expected 'file.jpg', got %q", html)
	}
}

func TestDbApi_QueryGroups(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "db-test", `
plugin = { name = "db-test", version = "1.0", description = "db api test" }
function init()
    mah.inject("page_bottom", function(ctx)
        local groups = mah.db.query_groups()
        if groups then
            return groups[1].name
        end
        return "none"
    end)
end
`)
	mgr, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	mgr.SetEntityQuerier(&mockQuerier{})

	if err := mgr.EnablePlugin("db-test"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	html := mgr.RenderSlot(context.Background(), "page_bottom", map[string]any{}, nil)
	if html != "Group A" {
		t.Errorf("expected 'Group A', got %q", html)
	}
}

func TestDbApi_NoProvider(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "db-test", `
plugin = { name = "db-test", version = "1.0", description = "db api test" }
function init()
    mah.inject("page_bottom", function(ctx)
        local note = mah.db.get_note(1)
        if note then
            return "found"
        end
        return "nil"
    end)
end
`)
	mgr, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	// Don't set entity querier — should return nil gracefully

	if err := mgr.EnablePlugin("db-test"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	html := mgr.RenderSlot(context.Background(), "page_bottom", map[string]any{}, nil)
	if html != "nil" {
		t.Errorf("expected 'nil' when no provider set, got %q", html)
	}
}

func TestDbApi_NoProviderQueryNotes(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "db-test", `
plugin = { name = "db-test", version = "1.0", description = "db api test" }
function init()
    mah.inject("page_bottom", function(ctx)
        local notes = mah.db.query_notes()
        if notes then
            return "found"
        end
        return "nil"
    end)
end
`)
	mgr, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()

	if err := mgr.EnablePlugin("db-test"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	html := mgr.RenderSlot(context.Background(), "page_bottom", map[string]any{}, nil)
	if html != "nil" {
		t.Errorf("expected 'nil' when no provider set, got %q", html)
	}
}

func TestDbApi_GetResourceData(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "db-test", `
plugin = { name = "db-test", version = "1.0", description = "db api test" }
function init()
    mah.inject("page_bottom", function(ctx)
        local data, mime = mah.db.get_resource_data(1)
        if data then
            return mime .. "|" .. tostring(#data > 0)
        end
        return "nil"
    end)
end
`)
	mgr, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	mgr.SetEntityQuerier(&mockQuerier{})

	if err := mgr.EnablePlugin("db-test"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	html := mgr.RenderSlot(context.Background(), "page_bottom", map[string]any{}, nil)
	if html != "image/jpeg|true" {
		t.Errorf("expected 'image/jpeg|true', got %q", html)
	}
}

func TestDbApi_GetResourceDataNotFound(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "db-test", `
plugin = { name = "db-test", version = "1.0", description = "db api test" }
function init()
    mah.inject("page_bottom", function(ctx)
        local data = mah.db.get_resource_data(999)
        if data then
            return "found"
        end
        return "nil"
    end)
end
`)
	mgr, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	mgr.SetEntityQuerier(&mockQuerier{})

	if err := mgr.EnablePlugin("db-test"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	html := mgr.RenderSlot(context.Background(), "page_bottom", map[string]any{}, nil)
	if html != "nil" {
		t.Errorf("expected 'nil', got %q", html)
	}
}

func TestDbApi_GetResourceDataNoProvider(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "db-test", `
plugin = { name = "db-test", version = "1.0", description = "db api test" }
function init()
    mah.inject("page_bottom", function(ctx)
        local data = mah.db.get_resource_data(1)
        if data then
            return "found"
        end
        return "nil"
    end)
end
`)
	mgr, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()

	if err := mgr.EnablePlugin("db-test"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	html := mgr.RenderSlot(context.Background(), "page_bottom", map[string]any{}, nil)
	if html != "nil" {
		t.Errorf("expected 'nil' when no provider set, got %q", html)
	}
}

// urlFetchBinder installs the invocation-carrying seam that every wired-up
// context provides (application_context/context.go sets a PrincipalBinder next
// to the querier).
//
// The two *_from_url writers refuse without one, and that is deliberate rather
// than incidental: the plugin's network policy travels on the invocation, so a
// manager with no binder has no way to hand the policy to the host-side
// downloader, and the fetch would go out unpoliced.
type urlFetchBinder struct{ q EntityQuerier }

func (b urlFetchBinder) BindInvocation(*Invocation) (EntityQuerier, EntityWriter) {
	return b.q, nil
}

func TestDbApi_CreateResourceFromURL(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "db-test", `
plugin = { name = "db-test", version = "1.0", description = "db api test" }
function init()
    mah.inject("page_bottom", function(ctx)
        local res, err = mah.db.create_resource_from_url("https://example.com/image.jpg", {name = "my-image.jpg"})
        if res then
            return tostring(res.id) .. "|" .. res.name
        end
        return "error:" .. (err or "unknown")
    end)
end
`)
	mgr, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	q := &mockQuerier{}
	mgr.SetEntityQuerier(q)
	mgr.SetPrincipalBinder(urlFetchBinder{q: q})

	if err := mgr.EnablePlugin("db-test"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	html := mgr.RenderSlot(context.Background(), "page_bottom", map[string]any{}, nil)
	if html != "42|my-image.jpg" {
		t.Errorf("expected '42|my-image.jpg', got %q", html)
	}
}

func TestDbApi_CreateResourceFromData(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "db-test", `
plugin = { name = "db-test", version = "1.0", description = "db api test" }
function init()
    mah.inject("page_bottom", function(ctx)
        local res, err = mah.db.create_resource_from_data("aGVsbG8=", {name = "test-upload.bin"})
        if res then
            return tostring(res.id) .. "|" .. res.name
        end
        return "error:" .. (err or "unknown")
    end)
end
`)
	mgr, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	mgr.SetEntityQuerier(&mockQuerier{})

	if err := mgr.EnablePlugin("db-test"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	html := mgr.RenderSlot(context.Background(), "page_bottom", map[string]any{}, nil)
	if html != "43|test-upload.bin" {
		t.Errorf("expected '43|test-upload.bin', got %q", html)
	}
}

func TestDbApi_CreateResourceFromURLNoProvider(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "db-test", `
plugin = { name = "db-test", version = "1.0", description = "db api test" }
function init()
    mah.inject("page_bottom", function(ctx)
        local res, err = mah.db.create_resource_from_url("https://example.com/img.jpg")
        if res then
            return "ok"
        end
        return "error:" .. (err or "unknown")
    end)
end
`)
	mgr, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()

	if err := mgr.EnablePlugin("db-test"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	html := mgr.RenderSlot(context.Background(), "page_bottom", map[string]any{}, nil)
	if html != "error:database not available" {
		t.Errorf("expected 'error:database not available', got %q", html)
	}
}

func TestDbApi_CreateResourceFromDataInvalidBase64(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "db-test", `
plugin = { name = "db-test", version = "1.0", description = "db api test" }
function init()
    mah.inject("page_bottom", function(ctx)
        local res, err = mah.db.create_resource_from_data("!!!not-base64!!!", {name = "bad.bin"})
        if res then
            return "ok"
        end
        if err and err:find("base64") then
            return "base64_error"
        end
        return "error:" .. (err or "unknown")
    end)
end
`)
	mgr, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	mgr.SetEntityQuerier(&mockQuerier{})

	if err := mgr.EnablePlugin("db-test"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	html := mgr.RenderSlot(context.Background(), "page_bottom", map[string]any{}, nil)
	if html != "base64_error" {
		t.Errorf("expected 'base64_error', got %q", html)
	}
}

func TestDbApi_AddResourceVersionFromURL(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "db-test", `
plugin = { name = "db-test", version = "1.0", description = "db api test" }
function init()
    mah.inject("page_bottom", function(ctx)
        local ver, err = mah.db.add_resource_version_from_url(1, "https://example.com/result.jpg", "AI edit")
        if ver then
            return tostring(ver.id) .. "|" .. tostring(ver.resource_id) .. "|v" .. tostring(ver.version_number)
        end
        return "error:" .. (err or "unknown")
    end)
end
`)
	mgr, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	q := &mockQuerier{}
	mgr.SetEntityQuerier(q)
	mgr.SetPrincipalBinder(urlFetchBinder{q: q})

	if err := mgr.EnablePlugin("db-test"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	html := mgr.RenderSlot(context.Background(), "page_bottom", map[string]any{}, nil)
	if html != "99|1|v2" {
		t.Errorf("expected '99|1|v2', got %q", html)
	}
}

func TestDbApi_AddResourceVersionFromURLNoProvider(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "db-test", `
plugin = { name = "db-test", version = "1.0", description = "db api test" }
function init()
    mah.inject("page_bottom", function(ctx)
        local ver, err = mah.db.add_resource_version_from_url(1, "https://example.com/result.jpg")
        if ver then
            return "ok"
        end
        return "error:" .. (err or "unknown")
    end)
end
`)
	mgr, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()

	if err := mgr.EnablePlugin("db-test"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	html := mgr.RenderSlot(context.Background(), "page_bottom", map[string]any{}, nil)
	if html != "error:database not available" {
		t.Errorf("expected 'error:database not available', got %q", html)
	}
}

func TestMRQLQueryLuaFunction(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "mrql-test", `
		plugin = { name = "mrql-test", version = "1.0" }
		function init()
			mah.shortcode({
				name = "mrqltest",
				label = "MRQL Test",
				render = function(ctx)
					local result, err = mah.db.mrql_query("type=resource", {
						scope_entity_id = 0,
						scope = "global",
						limit = 5,
					})
					if err then return "error:" .. err end
					if result == nil then return "nil" end
					return result.mode .. ":" .. result.entity_type
				end
			})
		end
	`)

	pm, err := NewPluginManager(dir)
	require.NoError(t, err)
	defer pm.Close()

	pm.SetMRQLExecutor(&mockMRQLExecutor{})
	require.NoError(t, pm.EnablePlugin("mrql-test"))

	html, err := pm.RenderShortcode(
		context.Background(),
		"mrql-test",
		"plugin:mrql-test:mrqltest",
		"group", 1,
		json.RawMessage(`{}`),
		map[string]string{},
		nil,
		"", false,
	)
	require.NoError(t, err)
	assert.Equal(t, "flat:resource", html)
}

type mockMRQLExecutor struct{}

func (m *mockMRQLExecutor) ExecuteMRQL(ctx context.Context, query string, opts MRQLExecOptions) (*MRQLResult, error) {
	return &MRQLResult{
		EntityType: "resource",
		Mode:       "flat",
		Items:      []map[string]any{{"id": float64(1), "name": "test"}},
	}, nil
}

func TestResolveRootScopeOwnerlessNonGroup(t *testing.T) {
	sentinel := ^uint(0) >> 1
	mq := &mockQuerier{}

	// Resource ID 1 exists in mockQuerier but has no owner_id field.
	// Root scope should return sentinel, not the raw resource ID.
	result := resolveRootScope(mq, 1, "resource")
	assert.Equal(t, sentinel, result, "ownerless resource root scope should be sentinel")

	// Note ID 1 — same behavior
	result = resolveRootScope(mq, 1, "note")
	assert.Equal(t, sentinel, result, "ownerless note root scope should be sentinel")

	// Group ID 1 — groups are valid owner_id targets, so ownerless group
	// should return the group ID itself
	result = resolveRootScope(mq, 1, "group")
	assert.Equal(t, uint(1), result, "ownerless group root scope should be the group ID")
}

func TestResolveParentScopeOwnerlessNonGroup(t *testing.T) {
	sentinel := ^uint(0) >> 1
	mq := &mockQuerier{}

	// Resource with no owner_id — sentinel
	result := resolveParentScope(mq, 1, "resource")
	assert.Equal(t, sentinel, result, "ownerless resource parent scope should be sentinel")

	// Note with no owner_id — sentinel
	result = resolveParentScope(mq, 1, "note")
	assert.Equal(t, sentinel, result, "ownerless note parent scope should be sentinel")
}
