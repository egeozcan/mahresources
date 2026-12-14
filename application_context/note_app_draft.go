package application_context

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// The sample-data dispatcher: where the owner's draft preview of unpublished
// code goes (docs/plans/2026-12-14-note-apps.md, "Draft code never touches real
// data"). It reads the app's own grant rows to know the shapes, and nothing
// else: no list, query, create, update or delete reads or writes an entry or
// any entity. list and query return synthetic rows built from the grant's
// schema, writes are validated with the real field rules and echoed, never
// stored. Unapproved code can render, validate and exercise every flow and
// still cannot see or change a real value.
//
// Draft calls work against pending grants too, because a first draft always has
// pending grants, and info lists every grant of the block.

const noteAppSampleRows = 3

func (ctx *MahresourcesContext) noteAppDraftCall(in NoteAppCallInput) (NoteAppCallResult, *NoteAppError) {
	if !ctx.NoteVisible(in.NoteID) {
		return NoteAppCallResult{}, errAppDeadToken("note is outside the caller's scope")
	}
	snap, e := ctx.noteAppSnapshot(ctx.unscopedDB(), in.NoteID, in.BlockID, true)
	if e != nil {
		return NoteAppCallResult{}, e
	}
	return draftDispatch(snap, in, time.Now())
}

func draftDispatch(snap *appSnapshot, in NoteAppCallInput, now time.Time) (NoteAppCallResult, *NoteAppError) {
	switch in.Op {
	case "info":
		if _, e := decodeAppArgs(in.Args, nil); e != nil {
			return NoteAppCallResult{}, e
		}
		grants := []any{}
		for i := range snap.Grants {
			grants = append(grants, appInfoGrant(&snap.Grants[i], true))
		}
		return NoteAppCallResult{Body: map[string]any{"title": snap.Title, "grants": grants, "visitorKnown": true}}, nil
	case "list", "create", "update", "delete", "query":
	default:
		return NoteAppCallResult{}, errAppInvalid(map[string]string{"op": "Unknown operation."})
	}

	g := snap.findGrant(in.Grant)
	if g == nil {
		return NoteAppCallResult{}, errAppGrantRefused("no such grant")
	}
	wantKind := AppKindCollection
	if in.Op == "query" {
		wantKind = AppKindQuery
	}
	if g.Grant.Kind != wantKind {
		return NoteAppCallResult{}, errAppPermRefused("grant is not a " + wantKind + " grant")
	}

	switch in.Op {
	case "list":
		c := g.Grant.Collection
		if !c.Permits(AppPermList) {
			return NoteAppCallResult{}, errAppPermRefused("list not granted")
		}
		args, e := decodeAppArgs(in.Args, []string{"page", "where"})
		if e != nil {
			return NoteAppCallResult{}, e
		}
		if _, fe := appPageArg(args, noteAppMaxListPage); fe != nil {
			return NoteAppCallResult{}, errAppInvalid(fe)
		}
		if _, fe := appWhereArg(c, args["where"]); fe != nil {
			return NoteAppCallResult{}, errAppInvalid(fe)
		}
		entries := make([]any, 0, noteAppSampleRows)
		for i := 1; i <= noteAppSampleRows; i++ {
			entries = append(entries, map[string]any{
				"id": fmt.Sprintf("sample-%d", i), "created": now.AddDate(0, 0, -i).UTC().Format(time.RFC3339),
				"mine": true, "fields": sampleCollectionFields(c, i),
			})
		}
		return NoteAppCallResult{Body: map[string]any{"entries": entries, "hasMore": false}}, nil

	case "create", "update":
		c := g.Grant.Collection
		perm := AppPermCreate
		allowed := []string{"fields"}
		if in.Op == "update" {
			perm, allowed = AppPermUpdate, []string{"id", "fields"}
		}
		if !c.Permits(perm) {
			return NoteAppCallResult{}, errAppPermRefused(perm + " not granted")
		}
		args, e := decodeAppArgs(in.Args, allowed)
		if e != nil {
			return NoteAppCallResult{}, e
		}
		id := "sample-new"
		if in.Op == "update" {
			if err := json.Unmarshal(args["id"], &id); err != nil || id == "" {
				return NoteAppCallResult{}, errAppInvalid(map[string]string{"id": "Required."})
			}
		}
		raw, ok := args["fields"]
		if !ok {
			return NoteAppCallResult{}, errAppInvalid(map[string]string{"fields": "Required."})
		}
		values, fe := decodeAppFieldValues(c, raw, in.Op == "create")
		if fe != nil {
			return NoteAppCallResult{}, errAppInvalid(fe)
		}
		fields := sampleCollectionFields(c, 1)
		for k, v := range values {
			if f := c.Field(k); f != nil && !f.Private {
				fields[k] = v
			}
		}
		return NoteAppCallResult{Body: map[string]any{"entry": map[string]any{
			"id": id, "created": now.UTC().Format(time.RFC3339), "mine": true, "fields": fields,
		}}}, nil

	case "delete":
		c := g.Grant.Collection
		if !c.Permits(AppPermDelete) {
			return NoteAppCallResult{}, errAppPermRefused("delete not granted")
		}
		args, e := decodeAppArgs(in.Args, []string{"id"})
		if e != nil {
			return NoteAppCallResult{}, e
		}
		var id string
		if json.Unmarshal(args["id"], &id) != nil || id == "" {
			return NoteAppCallResult{}, errAppInvalid(map[string]string{"id": "Required."})
		}
		return NoteAppCallResult{Body: map[string]any{}}, nil

	case "query":
		q := g.Grant.Query
		args, e := decodeAppArgs(in.Args, []string{"params", "page"})
		if e != nil {
			return NoteAppCallResult{}, e
		}
		if _, fe := appPageArg(args, AppMaxQueryPages); fe != nil {
			return NoteAppCallResult{}, errAppInvalid(fe)
		}
		if _, fe := decodeAppQueryParams(q, args["params"]); fe != nil {
			return NoteAppCallResult{}, errAppInvalid(fe)
		}
		n := noteAppSampleRows
		if q.Limit < n {
			n = q.Limit
		}
		rows := make([]any, 0, n)
		for i := 1; i <= n; i++ {
			row := map[string]any{}
			for _, f := range q.Fields {
				row[f] = sampleQueryValue(f, i, now)
			}
			rows = append(rows, row)
		}
		body := map[string]any{"rows": rows, "hasMore": false}
		if q.Total {
			body["total"] = len(rows)
		}
		return NoteAppCallResult{Body: body}, nil
	}
	return NoteAppCallResult{}, errAppInvalid(map[string]string{"op": "Unknown operation."})
}

// sampleCollectionFields builds placeholder values from a collection's schema
// for exactly its declared, non-private fields: strings such as "Sample name 1",
// numbers in range, the first enum option, alternating booleans, recent dates.
func sampleCollectionFields(c *AppCollectionConfig, n int) map[string]any {
	out := map[string]any{}
	for _, f := range c.Fields {
		if f.Private {
			continue
		}
		switch f.Type {
		case AppFieldString, AppFieldText:
			s := fmt.Sprintf("Sample %s %d", f.Name, n)
			max := AppDefaultStringLen
			if f.Type == AppFieldText {
				max = AppDefaultTextLen
			}
			if f.MaxLength != nil {
				max = *f.MaxLength
			}
			if r := []rune(s); len(r) > max {
				s = string(r[:max])
			}
			if f.Format == "email" {
				s = fmt.Sprintf("sample%d@example.com", n)
			}
			out[f.Name] = s
		case AppFieldNumber:
			v := float64(n)
			if f.Min != nil && v < *f.Min {
				v = *f.Min
			}
			if f.Max != nil && v > *f.Max {
				v = *f.Max
			}
			if f.Integer {
				v = math.Round(v)
			}
			out[f.Name] = v
		case AppFieldBoolean:
			out[f.Name] = n%2 == 1
		case AppFieldEnum:
			if len(f.Options) > 0 {
				out[f.Name] = f.Options[0]
			}
		case AppFieldDate:
			out[f.Name] = time.Now().AddDate(0, 0, -n).Format("2006-01-02")
		}
	}
	return out
}

// sampleQueryValue is a placeholder for one projected query field. Projections
// have no declared type, so the placeholder depends on the field: id a string
// id, name and description numbered samples, dates the current time minus n
// days, tags ["sample-tag"], width and height 640 and 480, contentType
// image/png, and any meta.* path the string "sample".
func sampleQueryValue(field string, n int, now time.Time) any {
	switch {
	case field == "id":
		return "sample-" + strconv.Itoa(n)
	case field == "name":
		return fmt.Sprintf("Sample name %d", n)
	case field == "description":
		return fmt.Sprintf("Sample description %d", n)
	case field == "created" || field == "updated":
		return now.AddDate(0, 0, -n).UTC().Format(time.RFC3339)
	case field == "tags":
		return []string{"sample-tag"}
	case field == "width":
		return 640
	case field == "height":
		return 480
	case field == "contentType":
		return "image/png"
	case field == "fileSize":
		return 1024
	case strings.HasPrefix(field, "meta."):
		return "sample"
	}
	return nil
}
