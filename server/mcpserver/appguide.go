package mcpserver

import (
	"embed"
	"fmt"
	"strings"

	"mahresources/application_context"
)

// The guide an agent reads before it builds a note app (app_guide). The prose is
// appguide.md, the two example apps are files in appexamples/ (the tests save
// them through the real routes, so they cannot rot), and the grant schema
// section is generated from application_context.AppGrantKeyTable, the table the
// validator reads its allow-lists from. grantKeyDocs must describe exactly the
// keys in that table; TestGrantKeyDocsCoverTheKeyTable fails otherwise.

//go:embed appguide.md
var appGuideSource string

//go:embed appexamples/*
var appExamples embed.FS

// grantKeyDocs describes each key of each object a grant accepts.
var grantKeyDocs = map[string]map[string]string{
	"grant": {
		"name":   "string, required. `[a-z][a-z0-9_]{0,39}`, unique in the app. Apps refer to the grant by this name.",
		"kind":   "string, required. `collection` or `query`.",
		"label":  "string, required, at most 200 characters. What visitors and the approval dialog call the grant.",
		"config": "object, required. The keys of the kind, below.",
	},
	"collection": {
		"groupId":     "required. The id of the group entries are created in (the account must be able to write to it), or `\"new\"` on `create_app` to create a dedicated group.",
		"noteTypeId":  "integer, optional. A note type to give every entry.",
		"tags":        "array of tag ids, optional. Applied to every entry.",
		"titleField":  "string, required. The declared field that becomes the entry note's name. It must be a required, non-private `string` field.",
		"permissions": "array, required, at least one of `list`, `create`, `update`, `delete`.",
		"listScope":   "string, optional. `own` (default): a visitor lists only their own entries. `all`: every entry's non-private fields, to anyone with the link.",
		"editScope":   "string, optional. For `update` and `delete`: `own` (default) or `all` (anyone with the link can change or delete any entry).",
		"fields":      "array of field objects, required, at most 30. See the field keys.",
		"maxEntries":  "integer, required, 1 to 10000. Live entries; deleting one frees a slot.",
	},
	"field": {
		"name":       "string, required. `[a-zA-Z][a-zA-Z0-9_]{0,39}`, unique in the grant.",
		"type":       "string, required. `string` (one line, at most 500 characters, default 200), `text` (at most 5000, default 2000), `number`, `boolean`, `enum` or `date` (`YYYY-MM-DD`).",
		"required":   "boolean, optional. A create without it is refused.",
		"private":    "boolean, optional. Written by visitors, never returned to them. Not allowed on `titleField`, and not together with `searchable`.",
		"searchable": "boolean, optional. The value goes into the entry note's description, so global search finds it. Not for private fields.",
		"maxLength":  "integer, optional. `string` and `text` only.",
		"min":        "number, optional. `number` only.",
		"max":        "number, optional. `number` only.",
		"integer":    "boolean, optional. `number` only: whole numbers.",
		"format":     "string, optional. `string` only; the only value is `email`.",
		"options":    "array of strings, required for `enum` (1 to 50, each at most 100 characters), not allowed otherwise.",
	},
	"query": {
		"mrql":         "string, required. Parsed and validated at save. One entity (`type = \"note\"`, `\"resource\"` or `\"group\"`), `$name` placeholders for params, no `SCOPE` or `scope` condition, `GROUP BY`, `LIMIT`, `SIMILAR TO`, `ORDER BY RANDOM()`, `ownResources`/`ownNotes`, fields of linked items (`notes.name`, `groups.meta.x`) or `TEXT ~ $param`.",
		"params":       "array of param objects, optional, at most 10. Every `$name` in the query must be declared and every declared param used.",
		"fields":       "array of strings, required, 1 to 30. The only values visitors get: `id`, `name`, `description`, `created`, `updated`, `tags` (names), `meta.<key>`, and for resources `contentType`, `fileSize`, `width`, `height`. A field a `$param` is compared against must be listed.",
		"scopeGroupId": "integer. The query sees only this group's subtree. Required unless `scope` is `everything`.",
		"scope":        "string, optional. `everything` instead of `scopeGroupId`: reads the whole system, and only an unconfined account may save it.",
		"limit":        "integer, required, 1 to 200. Rows per page; visitors may read at most 50 pages.",
		"total":        "boolean, optional. Also return the total number of matching rows.",
	},
	"param": {
		"name":      "string, required. `[A-Za-z][A-Za-z0-9_]{0,39}`, unique.",
		"type":      "string, required. `string`, `number` or `enum`.",
		"maxLength": "integer, optional. `string` only (default 200, at most 500).",
		"min":       "number, optional. `number` only.",
		"max":       "number, optional. `number` only.",
		"options":   "array of strings, required for `enum`, not allowed otherwise.",
		"default":   "optional. The value used when the visitor gives none, typed like the param. Defaults: empty string, the first enum option, the lowest allowed number.",
	},
}

// grantTableOrder is the order the guide lists the tables in.
var grantTableOrder = []struct{ key, title string }{
	{"grant", "A grant"},
	{"collection", "`config` of a collection grant"},
	{"field", "A collection field"},
	{"query", "`config` of a query grant"},
	{"param", "A query param"},
}

// grantSchemaMarkdown is the guide's "Grant schema" section.
func grantSchemaMarkdown() string {
	var b strings.Builder
	b.WriteString("### Grant schema\n\nExact keys only: any other key, or a key in another case, is refused.\n")
	for _, t := range grantTableOrder {
		fmt.Fprintf(&b, "\n**%s**\n\n", t.title)
		for _, k := range application_context.AppGrantKeyTable[t.key] {
			fmt.Fprintf(&b, "- `%s`: %s\n", k, grantKeyDocs[t.key][k])
		}
	}
	return b.String()
}

// compactGrantSchema is the one-paragraph form of the schema that goes in the
// descriptions of the tools that take grants, so an agent that never read the
// guide still knows every key.
func compactGrantSchema() string {
	t := application_context.AppGrantKeyTable
	j := func(k string) string { return strings.Join(t[k], ", ") }
	return "A grant is {" + j("grant") + "}; kind is collection or query. " +
		"Collection config keys: " + j("collection") + "; each field has: " + j("field") + " (types: string, text, number, boolean, enum, date; permissions: list, create, update, delete). " +
		"Query config keys: " + j("query") + "; each param has: " + j("param") + " (types: string, number, enum). " +
		"Keys are exact; read app_guide for what each means and for two complete examples."
}

// AppGuideExample returns one of the guide's example files: "rsvp.html",
// "rsvp.grants.json", "dashboard.html" or "dashboard.grants.json".
func AppGuideExample(name string) string {
	b, err := appExamples.ReadFile("appexamples/" + name)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// AppGuide is the guide's text.
func AppGuide() string {
	return strings.NewReplacer(
		"GRANT_SCHEMA", grantSchemaMarkdown(),
		"EXAMPLE_RSVP_APP", strings.TrimRight(AppGuideExample("rsvp.html"), "\n"),
		"EXAMPLE_RSVP_GRANTS", strings.TrimRight(AppGuideExample("rsvp.grants.json"), "\n"),
		"EXAMPLE_DASHBOARD_APP", strings.TrimRight(AppGuideExample("dashboard.html"), "\n"),
		"EXAMPLE_DASHBOARD_GRANTS", strings.TrimRight(AppGuideExample("dashboard.grants.json"), "\n"),
	).Replace(appGuideSource)
}
