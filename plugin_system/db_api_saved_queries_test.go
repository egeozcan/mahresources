package plugin_system

import (
	"fmt"
	"testing"
)

// savedQueryWriter keeps saved queries in memory so the Lua surface can be
// exercised end to end without the application layer.
type savedQueryWriter struct {
	mockWriterQuerier
	rows   map[uint]map[string]any
	nextID uint
}

func (w *savedQueryWriter) CreateSavedMRQLQuery(opts map[string]any) (map[string]any, error) {
	if opts["name"] == "" || opts["name"] == nil {
		return nil, fmt.Errorf("saved MRQL query name must be non-empty")
	}
	if w.rows == nil {
		w.rows = map[uint]map[string]any{}
	}
	w.nextID++
	row := map[string]any{
		"id": float64(w.nextID), "name": opts["name"], "query": opts["query"],
		"description": opts["description"], "created_at": "t", "updated_at": "t",
	}
	if row["description"] == nil {
		row["description"] = ""
	}
	w.rows[w.nextID] = row
	return row, nil
}

func (w *savedQueryWriter) UpdateSavedMRQLQuery(id uint, opts map[string]any) (map[string]any, error) {
	row, ok := w.rows[id]
	if !ok {
		return nil, fmt.Errorf("record not found")
	}
	for k, v := range opts {
		row[k] = v
	}
	return row, nil
}

func (w *savedQueryWriter) DeleteSavedMRQLQuery(id uint) error {
	if _, ok := w.rows[id]; !ok {
		return fmt.Errorf("record not found")
	}
	delete(w.rows, id)
	return nil
}

func (f *failingQuerier) GetSavedMRQLQueryData(uint) (map[string]any, error) { return nil, errBoom }
func (f *failingQuerier) ListSavedMRQLQueries(map[string]any) ([]map[string]any, error) {
	return nil, errBoom
}
func (f *failingQuerier) GetRelationTypeData(uint) (map[string]any, error) { return nil, errBoom }
func (f *failingQuerier) ListRelationTypes(map[string]any) ([]map[string]any, error) {
	return nil, errBoom
}

func (f *failingQuerier) ListGroupRelations(map[string]any) ([]map[string]any, error) {
	return nil, errBoom
}

func (w *savedQueryWriter) GetSavedMRQLQueryData(id uint) (map[string]any, error) {
	return w.rows[id], nil
}

func TestDbApi_SavedMRQLQueryRoundTrip(t *testing.T) {
	got := renderWithQuerier(t, &savedQueryWriter{}, `
        local q, err = mah.db.create_saved_mrql_query({ name = "Chores", query = "type = note", description = "d" })
        if err then return "create err:" .. err end
        local fetched = mah.db.get_saved_mrql_query(q.id)
        if fetched.name ~= "Chores" or fetched.query ~= "type = note" then return "get mismatch" end
        local u, uerr = mah.db.update_saved_mrql_query(q.id, { description = "changed" })
        if uerr then return "update err:" .. uerr end
        if u.description ~= "changed" or u.name ~= "Chores" then return "update mismatch" end
        local ok, derr = mah.db.delete_saved_mrql_query(q.id)
        if derr then return "delete err:" .. derr end
        if mah.db.get_saved_mrql_query(q.id) ~= nil then return "still there" end
        return "ok:" .. tostring(ok)
`)
	if got != "ok:true" {
		t.Errorf("got %q", got)
	}
}

func TestDbApi_SavedMRQLQueryWriteErrorsSurfaceAsValueAndError(t *testing.T) {
	got := renderWithQuerier(t, &savedQueryWriter{}, `
        local q, err = mah.db.create_saved_mrql_query({ query = "type = note" })
        if q ~= nil then return "unexpected value" end
        local u, uerr = mah.db.update_saved_mrql_query(99, { name = "x" })
        if u ~= nil then return "unexpected update" end
        local d, derr = mah.db.delete_saved_mrql_query(99)
        if d ~= nil then return "unexpected delete" end
        return err .. "|" .. uerr .. "|" .. derr
`)
	want := "saved MRQL query name must be non-empty|record not found|record not found"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestDbApi_RelationTypeReaders(t *testing.T) {
	got := renderWithQuerier(t, &mockQuerier{}, `
        local rt = mah.db.get_relation_type(1)
        local none = mah.db.get_relation_type(2)
        local all = mah.db.list_relation_types({})
        return rt.name .. "|" .. tostring(rt.from_category_id) .. "|" .. tostring(none) .. "|" .. #all
`)
	if got != "parent-of|2|nil|1" {
		t.Errorf("got %q", got)
	}
}

func TestDbApi_SavedMRQLAndRelationTypeReadsReportFailure(t *testing.T) {
	for _, call := range []string{
		"mah.db.get_saved_mrql_query(1)", "mah.db.list_saved_mrql_queries({})",
		"mah.db.get_relation_type(1)", "mah.db.list_relation_types({})",
		"mah.db.list_group_relations({})",
	} {
		got := renderWithQuerier(t, &failingQuerier{}, `
        local v, err = `+call+`
        if v ~= nil then return "unexpected value" end
        return "err:" .. tostring(err)
`)
		if got != "err:database is down" {
			t.Errorf("%s: got %q", call, got)
		}
	}
}

// Capability split: db:read installs the readers and no writer; db:write
// implies db:read (see manifest.go), so it installs both.
func TestDbApi_SavedMRQLAndRelationTypeFollowTheCapabilitySplit(t *testing.T) {
	readers := []string{
		"mah.db.list_saved_mrql_queries", "mah.db.get_saved_mrql_query",
		"mah.db.list_relation_types", "mah.db.get_relation_type",
		"mah.db.list_group_relations",
	}
	writers := []string{
		"mah.db.create_saved_mrql_query", "mah.db.update_saved_mrql_query", "mah.db.delete_saved_mrql_query",
	}
	for _, tc := range []struct {
		cap       string
		hasRead   bool
		hasWriter bool
	}{{"db:read", true, false}, {"db:write", true, true}} {
		name := "cap-" + tc.cap[3:]
		pm := mustEnable(t, t.TempDir(), name, fmt.Sprintf(`
plugin = { name = %q, version = "1.0", api_version = 1, capabilities = { %q } }
function init() end
`, name, tc.cap))
		for _, path := range readers {
			if got := mahHas(t, pm, name, path); got != tc.hasRead {
				t.Errorf("%s with %s: installed=%v, want %v", path, tc.cap, got, tc.hasRead)
			}
		}
		for _, path := range writers {
			if got := mahHas(t, pm, name, path); got != tc.hasWriter {
				t.Errorf("%s with %s: installed=%v, want %v", path, tc.cap, got, tc.hasWriter)
			}
		}
	}
}
