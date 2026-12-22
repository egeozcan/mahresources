package shortcodes

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"mahresources/models"
	"mahresources/models/types"
	"mahresources/mrql"
)

func tableOf(result *QueryResult, attrs string) string {
	exec := func(context.Context, string, QueryOptions) (*QueryResult, error) { return result, nil }
	return Process(context.Background(), `[mrql query="type = note" format="table" `+attrs+`]`, MetaShortcodeContext{}, nil, exec)
}

// cellsOf returns the text between the cell tags of each body row.
func cellsOf(t *testing.T, table string) [][]string {
	t.Helper()
	_, body, ok := strings.Cut(table, "<tbody")
	require.True(t, ok, table)
	var rows [][]string
	for _, row := range strings.Split(body, "<tr ")[1:] {
		var cells []string
		for _, cell := range strings.FieldsFunc(strings.ReplaceAll(strings.ReplaceAll(row, "</td>", "\x00"), "</th>", "\x00"), func(r rune) bool { return r == 0 }) {
			for _, open := range []string{"<td", "<th"} {
				if at := strings.Index(cell, open); at >= 0 {
					cells = append(cells, cell[at+strings.Index(cell[at:], ">")+1:])
				}
			}
		}
		rows = append(rows, cells)
	}
	return rows
}

func headersOf(table string) []string {
	var out []string
	for _, part := range strings.Split(table, `<th scope="col"`)[1:] {
		part = part[strings.Index(part, ">")+1:]
		out = append(out, part[:strings.Index(part, "<")])
	}
	return out
}

const tableSchema = `{"type":"object","properties":{
	"status":{"title":"State","oneOf":[{"const":"open","title":"Open <now>"},{"const":2,"title":"Two"}]},
	"labels":{"type":"array","items":{"oneOf":[{"const":"a","title":"Alpha"}]}},
	"done":{"type":"boolean"},"address":{"type":"object","properties":{"city":{"title":"City"}}}}}`

func TestTableColumns(t *testing.T) {
	start := time.Date(2026, 8, 22, 9, 30, 0, 0, time.UTC)
	owner := &models.Group{ID: 9, Name: "Acme & Co"}
	result := &QueryResult{EntityType: "note", Mode: "flat", Items: []QueryResultItem{
		{EntityType: "note", EntityID: 1, CategoryID: 3, MetaSchema: tableSchema, Meta: []byte(`{"status":"open","labels":["a","b"],"done":true,"n":1234567,"address":{"city":"Riga"}}`),
			Entity: &models.Note{ID: 1, Name: "Plan", Description: "first", StartDate: &start, Owner: owner, NoteType: &models.NoteType{Name: "Task"}}},
		{EntityType: "note", EntityID: 2, CategoryID: 3, MetaSchema: tableSchema, Meta: []byte(`{"status":2,"done":false}`),
			Entity: &models.Note{ID: 2, Name: "<b>"}},
	}}
	out := tableOf(result, `columns="name, startDate, meta.status, owner, noteType, type, meta.labels, meta.done, meta.n, meta.address.city, id, description"`)
	assert.Equal(t, []string{"Name", "Start date", "State", "Owner", "Note type", "Type", "Labels", "Done", "N", "City", "ID", "Description"}, headersOf(out))
	assert.Equal(t, [][]string{
		{`<a href="/note?id=1" class="text-amber-700 hover:text-amber-900 underline">Plan</a>`, `<time datetime="2026-08-22T09:30:00Z">2026-08-22</time>`, "Open &lt;now&gt;", "Acme &amp; Co", "Task", "note", "Alpha, b", "Yes", "1234567", "Riga", "1", "first"},
		{`<a href="/note?id=2" class="text-amber-700 hover:text-amber-900 underline">&lt;b&gt;</a>`, "", "Two", "", "", "note", "", "No", "", "", "2", ""},
	}, cellsOf(t, out))

	labeled := tableOf(result, `columns="name, startDate, meta.status" labels="Title, , Condition"`)
	assert.Equal(t, []string{"Title", "Start date", "Condition"}, headersOf(labeled))
}

func TestTableMarkupIsAccessible(t *testing.T) {
	result := noteResult(1)
	aggregated := &QueryResult{EntityType: "note", Mode: "aggregated", Columns: []string{"owner", "count"}, Rows: []map[string]any{{"owner": "a", "count": 1}}}
	for name, out := range map[string]string{
		"default":    tableOf(result, ""),
		"columns":    tableOf(result, `columns="type, name"`),
		"aggregated": tableOf(aggregated, ""),
	} {
		assert.Contains(t, out, `role="group" aria-label="Results" tabindex="0"><table`, name)
		assert.Contains(t, out, "focus-visible:outline", name)
		assert.NotContains(t, out, "<th class", name)
		assert.Contains(t, out, `<th scope="col"`, name)
		if name != "aggregated" {
			assert.Contains(t, out, `<th scope="row" class="px-3 py-2 text-left font-normal"><a href="/note?id=1"`, name)
		}
	}
	assert.Equal(t, []string{"Name", "Type", "Description"}, headersOf(tableOf(result, "")))
}

func TestTableOfMixedTypes(t *testing.T) {
	width := uint(640)
	result := &QueryResult{Mode: "flat", Items: []QueryResultItem{
		{EntityType: "resource", EntityID: 1, CategoryID: 3, MetaSchema: tableSchema, Meta: []byte(`{"status":"open"}`),
			Entity: &models.Resource{ID: 1, Name: "scan", FileSize: 1572864, Width: width, ResourceCategory: &models.ResourceCategory{Name: "Photo"}}},
		{EntityType: "group", EntityID: 2, CategoryID: 3, Entity: &models.Group{ID: 2, Name: "g", Category: &models.Category{Name: "Client"}, Owner: &models.Group{Name: "top"},
			URL: (*types.URL)(&url.URL{Scheme: "https", Host: "example.com"})}},
	}}
	out := tableOf(result, `columns="fileSize, width, category, parent, owner, url, startDate, meta.status"`)
	assert.Equal(t, [][]string{
		{"1.5 MB", "640", "Photo", "", "", "", "", "Open &lt;now&gt;"},
		{"", "", "Client", "top", "", "https://example.com", "", ""},
	}, cellsOf(t, out))
	assert.Equal(t, "Status", headersOf(out)[7], "the rows have different categories")
}

// Every value and record column finds its struct field on the real models, so a
// field added to MRQL shows its value here or fails this test.
func TestEveryColumnReadsItsField(t *testing.T) {
	now := time.Now()
	id, text := uint(7), "text"
	group := &models.Group{Name: "top"}
	entities := map[mrql.EntityType]any{
		mrql.EntityResource: &models.Resource{ID: 7, Name: text, Description: text, CreatedAt: now, UpdatedAt: now, GUID: &text, Owner: group,
			ResourceCategory: &models.ResourceCategory{Name: text}, ContentType: text, FileSize: 7, Width: 7, Height: 7, OriginalName: text, OriginalLocation: text, Hash: text},
		mrql.EntityNote:  &models.Note{ID: 7, Name: text, Description: text, CreatedAt: now, UpdatedAt: now, GUID: &text, Owner: group, NoteType: &models.NoteType{Name: text}, StartDate: &now, EndDate: &now},
		mrql.EntityGroup: &models.Group{ID: 7, Name: text, Description: text, CreatedAt: now, UpdatedAt: now, GUID: &text, Owner: group, Category: &models.Category{Name: text}, URL: (*types.URL)(&url.URL{Path: "/x"})},
	}
	read := func(_ context.Context, relation string, rows []RelationRow) (map[RelationKey]any, error) {
		return map[RelationKey]any{rows[0].RelationKey: &RelatedList{Names: []string{relation}, Total: 1}}, nil
	}
	for entityType, entity := range entities {
		names := mrql.ColumnNames(entityType)
		assert.Greater(t, len(names), 10)
		for _, name := range names {
			result := &QueryResult{EntityType: entityType.String(), Mode: "flat", Items: []QueryResultItem{{EntityType: entityType.String(), EntityID: id, Entity: entity}}}
			AttachRelations(result, read)
			rows := cellsOf(t, tableOf(result, `columns="`+name+`"`))
			assert.NotEmpty(t, rows[0][0], "%s of a %s", name, entityType)
		}
	}
}

func TestTableRelationColumns(t *testing.T) {
	var asked []string
	read := func(_ context.Context, relation string, rows []RelationRow) (map[RelationKey]any, error) {
		asked = append(asked, fmt.Sprintf("%s:%d", relation, len(rows)))
		if relation == "groups.count" {
			return nil, errors.New("disk <gone>")
		}
		return map[RelationKey]any{{"note", 1}: &RelatedList{Names: []string{"a", "<b>", "c", "d", "e"}, Total: 1008}}, nil
	}
	result := noteResult(1, 2)
	AttachRelations(result, read)
	out := tableOf(result, `columns="tags, tags.count, groups.count, name"`)
	rows := cellsOf(t, out)
	assert.Equal(t, []string{"a, &lt;b&gt;, c, d, e +1003 more", "1008"}, rows[0][:2])
	assert.Equal(t, []string{"", "0"}, rows[1][:2])
	for _, row := range rows {
		assert.Contains(t, row[2], `mrql-error`)
		assert.Contains(t, row[2], `could not load groups.count: disk &lt;gone&gt;`)
	}
	assert.Equal(t, []string{"tags:2", "tags.count:2", "groups.count:2"}, asked, "one read per column for all rows")
}

func TestTableColumnsOfGroupedQueries(t *testing.T) {
	aggregated := &QueryResult{EntityType: "resource", Mode: "aggregated", Columns: []string{"contentType", "count", "sum_fileSize"},
		Rows: []map[string]any{{"contentType": "a/b", "count": int64(2), "sum_fileSize": int64(9)}}}
	out := tableOf(aggregated, `columns="sum_fileSize, contentType" labels="Bytes"`)
	assert.Equal(t, []string{"Bytes", "contentType"}, headersOf(out))
	assert.Equal(t, [][]string{{"9", "a/b"}}, cellsOf(t, out))
	assert.Contains(t, tableOf(aggregated, `columns="name"`), "this query returns contentType, count, sum_fileSize")

	bucketed := &QueryResult{EntityType: "note", Mode: "bucketed", Groups: []QueryResultGroup{
		{Key: map[string]any{"owner": "x"}, Items: noteResult(1).Items}, {Key: map[string]any{"owner": "y"}, Items: noteResult(2, 3).Items},
	}}
	out = tableOf(bucketed, `columns="id, type"`)
	assert.Equal(t, 2, strings.Count(out, "<table"))
	assert.Equal(t, []string{"ID", "Type", "ID", "Type"}, headersOf(out))
	assert.Contains(t, out, "2 items")
}

func TestTableColumnMistakes(t *testing.T) {
	cases := map[string]struct{ template, problem string }{
		"unknown":         {`[mrql query="type = note" format="table" columns="name, startdate"]`, `&#34;startdate&#34; is not a column; did you mean &#34;startDate&#34;?`},
		"other type":      {`[mrql query="type = note" format="table" columns="fileSize"]`, `&#34;fileSize&#34; is not a column`},
		"many labels":     {`[mrql query="type = note" format="table" columns="name" labels="a,b"]`, "labels= has 2 labels for 1 columns"},
		"labels alone":    {`[mrql query="type = note" format="table" labels="a"]`, "labels= names the columns of columns=, which is missing"},
		"other format":    {`[mrql query="type = note" format="list" columns="name"]`, `columns= needs format=&#34;table&#34;`},
		"no format":       {`[mrql query="type = note" columns="name"]`, `columns= needs format=&#34;table&#34;`},
		"row template":    {`[mrql query="type = note" format="table" columns="name"]<i>x</i>[else]none[/mrql]`, "cannot have a template for each row"},
		"value":           {`[mrql query="type = note" format="table" columns="name" value="count"]`, "columns= shows a table and value= a single value"},
		"too many":        {`[mrql query="type = note" format="table" columns="` + strings.Repeat("id,", 12) + `id"]`, "at most 12 columns, not 13"},
		"empty":           {`[mrql query="type = note" format="table" columns=""]`, "empty column name"},
		"on empty result": {`[mrql query="type = note" format="table" columns="nope"][else]none[/mrql]`, `&#34;nope&#34; is not a column`},
	}
	for name, c := range cases {
		result := noteResult(1)
		if name == "on empty result" {
			result = noteResult()
		}
		exec := func(context.Context, string, QueryOptions) (*QueryResult, error) { return result, nil }
		out := Process(context.Background(), c.template, MetaShortcodeContext{}, nil, exec)
		assert.Contains(t, out, "shortcode-error", name)
		assert.Contains(t, out, c.problem, name)
		assert.NotContains(t, out, "<table", name)

		var messages []string
		for _, issue := range Lint(c.template, LintOptions{Known: KnownFromBuiltins()}) {
			if issue.Severity == SeverityError {
				messages = append(messages, strings.ReplaceAll(issue.Message, `"`, "&#34;"))
			}
		}
		require.NotEmpty(t, messages, name)
		assert.Contains(t, messages[0], c.problem, name)
	}
}

func TestTableColumnsLintAccepts(t *testing.T) {
	for _, template := range []string{
		`[mrql query='type = note' format="table" columns="name, meta.status, tags.count" labels="A,,B"]`,
		`[mrql query='type = resource GROUP BY contentType COUNT()' format="table" columns="count"]`,
		`[mrql query='name ~ "x"' format="table" columns="fileSize, startDate"]`,
		`[mrql saved="report" format="table" columns="anything"]`,
		"[mrql query='type = note' format=\"table\" columns=\"name\"]\n[header]<b>x</b>[/header]\n[else]none[/mrql]",
	} {
		assert.Empty(t, Lint(template, LintOptions{Known: KnownFromBuiltins()}), template)
	}
}

func TestTableColumnsKeepTheSlots(t *testing.T) {
	run := func(result *QueryResult) string {
		return Process(context.Background(), `[mrql query="type = note" format="table" columns="name"][header]<h4>{count}</h4>[/header][else]none[/mrql]`, MetaShortcodeContext{}, nil,
			func(context.Context, string, QueryOptions) (*QueryResult, error) { return result, nil })
	}
	assert.Contains(t, run(noteResult(1, 2)), "<h4>2</h4>")
	assert.Contains(t, run(noteResult(1, 2)), "<table")
	assert.Contains(t, run(noteResult()), "none")
	assert.Contains(t, tableOf(noteResult(), `columns="name"`), "No results.")
}

func TestColumnWords(t *testing.T) {
	for name, want := range map[string]string{
		"startDate": "Start date", "tags.count": "Tags count", "guid": "GUID", "due_date": "Due date", "address.zip-code": "Address zip code", "ISBN": "ISBN", "état": "État", "_": "_",
	} {
		assert.Equal(t, want, columnWords(name))
	}
}
