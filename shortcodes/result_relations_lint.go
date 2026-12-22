package shortcodes

import "strings"

// unloadedLists are the lists of related entities no query result loads, with
// what lists them instead.
var unloadedLists = map[string]string{
	"Groups":           `[relations kind="groups"]`,
	"Notes":            `[relations kind="notes"]`,
	"Resources":        `[relations kind="resources"]`,
	"RelatedGroups":    `[relations kind="groups"]`,
	"RelatedNotes":     `[relations kind="notes"]`,
	"RelatedResources": `[relations kind="resources"]`,
	"Relationships":    `[relations]`,
	"BackRelations":    `[relations direction="in"]`,
}

// lintRelationPath flags a path of attr that starts with a list the rows of a
// query, or the entity of [using], are never loaded with.
func lintRelationPath(w *schemaWork, tk token, attr string, rows [][2]int, add func(start, end int, severity, msg string)) {
	first, _, _ := strings.Cut(tk.attrs[attr], ".")
	instead, listed := unloadedLists[first]
	if !listed || !insideSpans(tk.start, rows) {
		return
	}
	start, end := attrOffsetW(w, tk, attr)
	add(start, end, SeverityWarning, "["+tk.name+"] "+first+" is not loaded inside [mrql] or [using], because the list can be long: use "+instead)
}
