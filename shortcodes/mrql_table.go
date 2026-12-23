package shortcodes

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"reflect"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"mahresources/mrql"
)

// The tables of [mrql format="table"]: the default Name, Type, Description one,
// the ones columns= describes, and the rows of an aggregated query.

const (
	noResultsHTML = `<p class="text-sm text-stone-500 font-mono py-2 text-center">No results.</p>`
	tableTh       = "px-3 py-2 text-left text-xs font-semibold text-stone-600 uppercase border-b border-stone-200"
	// The scroll box is named and in the tab order, so a wide table can be
	// scrolled from the keyboard. It is a group and not a region, because a page
	// can hold many tables and each region would be another landmark.
	tableOpen  = `<div class="relative overflow-x-auto rounded-md ` + similarFocus + `" role="group" aria-label="Results" tabindex="0"><table class="min-w-full text-sm %sborder border-stone-200 rounded-md"><thead class="bg-stone-100"><tr>`
	tableClose = `</tbody></table></div>`
)

// tableColumns is the columns= and labels= of one [mrql].
type tableColumns struct {
	spec   string
	labels []string
}

// parseTableColumns reads columns= and labels=. columns is nil when neither is
// written; problem is a mistake that needs no query to see. itemTemplate is the
// block's body without its [header], [footer] and [else].
func parseTableColumns(attrs map[string]string, itemTemplate string) (columns *tableColumns, attr, problem string) {
	spec, hasColumns := attrs["columns"]
	labels, hasLabels := attrs["labels"]
	switch {
	case !hasColumns && !hasLabels:
		return nil, "", ""
	case !hasColumns:
		return nil, "labels", "labels= names the columns of columns=, which is missing"
	case attrs["value"] != "":
		return nil, "columns", "columns= shows a table and value= a single value: use one of them"
	case attrs["format"] != "table":
		return nil, "columns", `columns= needs format="table"`
	case strings.TrimSpace(itemTemplate) != "":
		return nil, "columns", "columns= shows a table, so the block cannot have a template for each row; [header], [footer] and [else] are fine"
	}
	names, err := mrql.SplitColumns(spec)
	if err != nil {
		return nil, "columns", err.Error()
	}
	columns = &tableColumns{spec: spec}
	if hasLabels {
		columns.labels = strings.Split(labels, ",")
		if len(columns.labels) > len(names) {
			return nil, "labels", fmt.Sprintf("labels= has %s for %s", plural(int64(len(columns.labels)), "label"), plural(int64(len(names)), "column"))
		}
	}
	return columns, "", ""
}

// label is the header of column i: its label, or fallback when it has none.
func (c *tableColumns) label(i int, fallback string) string {
	if i < len(c.labels) {
		if label := strings.TrimSpace(c.labels[i]); label != "" {
			return label
		}
	}
	return fallback
}

// lintTableColumns reports what the renderer would, and for an inline query
// whether its results have the columns.
func lintTableColumns(w *schemaWork, tk token, itemTemplate string, add func(start, end int, severity, msg string)) {
	report := func(attr, problem string) {
		start, end := attrOffsetW(w, tk, attr)
		add(start, end, SeverityError, "[mrql] "+problem)
	}
	columns, attr, problem := parseTableColumns(tk.attrs, itemTemplate)
	if problem != "" {
		report(attr, problem)
		return
	}
	if columns == nil || tk.attrs["query"] == "" || !w.charge(1+len(tk.attrs["query"])/8) {
		return
	}
	query, err := mrql.Parse(tk.attrs["query"])
	if err != nil {
		return // reported with the query
	}
	if err := mrql.CheckColumns(columns.spec, query); err != nil {
		report("columns", err.Error())
	}
}

// problem is what is wrong with the columns for this result, "" when nothing is.
func (c *tableColumns) problem(result *QueryResult) string {
	var err error
	if result.Mode == "aggregated" {
		if available := aggregatedKeys(result); len(available) > 0 {
			_, err = mrql.SelectColumns(c.spec, available)
		}
	} else {
		_, err = mrql.ParseColumns(c.spec, resultTypes(result)...)
	}
	if err != nil {
		return err.Error()
	}
	return ""
}

// aggregatedKeys are the output columns of an aggregated result, none when an
// empty result does not name them.
func aggregatedKeys(result *QueryResult) []string {
	if len(result.Columns) == 0 && len(result.Rows) > 0 {
		return sortedKeys(result.Rows[0])
	}
	return result.Columns
}

func resultTypes(result *QueryResult) []mrql.EntityType {
	return mrql.ColumnTypes(mrql.ValidEntityTypes[result.EntityType])
}

// renderResultTable renders a result with the columns written on the shortcode,
// which have passed problem.
func renderResultTable(reqCtx context.Context, result *QueryResult, columns *tableColumns, parent MetaShortcodeContext) string {
	m := meterFrom(reqCtx)
	if result.Mode == "aggregated" {
		keys, _ := mrql.SplitColumns(columns.spec)
		headers := make([]string, len(keys))
		for i, key := range keys {
			headers[i] = columns.label(i, key)
		}
		return renderAggregatedColumns(m, keys, headers, result.Rows)
	}

	parsed, _ := mrql.ParseColumns(columns.spec, resultTypes(result)...)
	t := &entityTable{reqCtx: reqCtx, m: m, parent: parent, columns: parsed, slices: map[[2]string]*metaSlice{}}
	rows := result.Items
	for _, group := range result.Groups {
		rows = append(rows[:len(rows):len(rows)], group.Items...)
	}
	for i, column := range parsed {
		t.headers = append(t.headers, columns.label(i, t.header(column, rows)))
	}
	if result.Mode == "bucketed" {
		return renderBuckets(m, result.Groups, t.render)
	}
	return t.render(result.Items)
}

// entityTable renders rows of entities, one cell per column.
type entityTable struct {
	reqCtx  context.Context
	m       *renderMeter
	parent  MetaShortcodeContext
	columns []mrql.Column
	headers []string
	// slices holds the schema of a Meta path by schema and path.
	slices map[[2]string]*metaSlice
}

func (t *entityTable) render(items []QueryResultItem) string {
	if len(items) == 0 {
		return noResultsHTML
	}
	var b strings.Builder
	c := charged{m: t.m}
	writeTableHead(&b, "", t.headers)
	for _, item := range items {
		if !t.m.tick() {
			return ""
		}
		ctx := t.rowContext(item)
		b.WriteString(`<tr class="hover:bg-stone-50">`)
		for _, column := range t.columns {
			if !t.m.tick() {
				return ""
			}
			t.writeCell(&b, column, item, ctx)
			if !c.flush(&b) {
				return ""
			}
		}
		b.WriteString(`</tr>`)
	}
	b.WriteString(tableClose)
	if !c.flush(&b) {
		return ""
	}
	return b.String()
}

func writeTableHead(b *strings.Builder, class string, headers []string) {
	fmt.Fprintf(b, tableOpen, class)
	for _, header := range headers {
		b.WriteString(`<th scope="col" class="` + tableTh + `">` + html.EscapeString(header) + `</th>`)
	}
	b.WriteString(`</tr></thead><tbody class="divide-y divide-stone-100">`)
}

// writeNameCell writes the cell that names its row: a row header holding the
// link to the entity.
func writeNameCell(b *strings.Builder, item QueryResultItem) {
	fmt.Fprintf(b,
		`<th scope="row" class="px-3 py-2 text-left font-normal"><a href="/%s?id=%d" class="text-amber-700 hover:text-amber-900 underline">%s</a></th>`,
		html.EscapeString(item.EntityType), item.EntityID, html.EscapeString(extractEntityName(item)))
}

// rowContext is the context the row's own template would render in.
func (t *entityTable) rowContext(item QueryResultItem) MetaShortcodeContext {
	ctx := contextFromItem(item, t.parent)
	ctx.decodedMeta = &decodedMetaCache{}
	ctx.meter = t.m
	ctx.scalarObserver = scalarFormatObserverFrom(t.reqCtx)
	ctx.credentialsVisible = credentialFieldsVisibleFrom(t.reqCtx)
	return ctx
}

func (t *entityTable) writeCell(b *strings.Builder, column mrql.Column, item QueryResultItem, ctx MetaShortcodeContext) {
	if column.Name == "name" {
		writeNameCell(b, item)
		return
	}
	class := "px-3 py-2 text-stone-800"
	if column.Name == "description" {
		class = "px-3 py-2 text-stone-500 truncate max-w-xs"
	}
	b.WriteString(`<td class="` + class + `">` + t.cell(column, item, ctx) + `</td>`)
}

// cell is the HTML of one cell, empty when the row has no value or its type no
// such field.
func (t *entityTable) cell(column mrql.Column, item QueryResultItem, ctx MetaShortcodeContext) string {
	field, exists := column.FieldOn(mrql.ValidEntityTypes[item.EntityType])
	switch column.Kind {
	case mrql.ColumnType:
		return html.EscapeString(item.EntityType)
	case mrql.ColumnMeta:
		return html.EscapeString(t.metaText(ctx, column.Field))
	}
	if !exists {
		return ""
	}
	switch column.Kind {
	case mrql.ColumnRecord:
		// owner_id is Owner, resource_category_id ResourceCategory. A group's
		// parent is its owner.
		record := strings.TrimSuffix(field.Column, "_id")
		if record == "owner" || record == "parent" {
			name, ok, err := ctx.property("Owner.Name")
			if err != nil {
				return relationErrorHTML(err)
			}
			if !ok {
				return ""
			}
			return html.EscapeString(formatFieldValue(name))
		}
		if value := columnValue(item.Entity, record); value.IsValid() {
			return html.EscapeString(readStringField(value.Interface(), "Name"))
		}
		return ""
	case mrql.ColumnList, mrql.ColumnCount:
		return t.relationText(column, ctx)
	}

	value := columnValue(item.Entity, field.Column)
	if !value.IsValid() {
		return ""
	}
	if column.Kind == mrql.ColumnDate {
		when, ok := reflect.Indirect(value).Interface().(time.Time)
		if !ok || when.IsZero() {
			return ""
		}
		text := ctx.observed(when.Format("2006-01-02"))
		return `<time datetime="` + ctx.observed(when.Format(time.RFC3339)) + `">` + text + `</time>`
	}
	spec := formatSpec{}
	if field.Column == "file_size" {
		spec.Format = "filesize"
	}
	text := formatPropertyValue(value, spec)
	if value.CanInt() || value.CanUint() {
		ctx.observed(text)
	}
	return html.EscapeString(text)
}

// observed reports text made from a number, a boolean or a time (see
// WithScalarFormatObserver) and returns it.
func (ctx MetaShortcodeContext) observed(text string) string {
	if ctx.scalarObserver != nil && text != "" {
		ctx.scalarObserver(text)
	}
	return text
}

// columnValue is the struct field of entity that a database column fills, by
// GORM's naming: resource_category_id is ResourceCategoryId. The zero Value when
// there is none or its pointer is nil.
func columnValue(entity any, column string) reflect.Value {
	v := reflect.Indirect(reflect.ValueOf(entity))
	if v.Kind() != reflect.Struct {
		return reflect.Value{}
	}
	name := strings.ReplaceAll(column, "_", "")
	field := v.FieldByNameFunc(func(n string) bool { return strings.EqualFold(n, name) })
	if !field.IsValid() || !field.CanInterface() || field.Kind() == reflect.Ptr && field.IsNil() {
		return reflect.Value{}
	}
	return field
}

func (t *entityTable) relationText(column mrql.Column, ctx MetaShortcodeContext) string {
	if ctx.Relations == nil {
		return unavailableComment(ErrQueryUnavailable)
	}
	value, err := ctx.Relations.value(ctx.requestContext(), RelationKey{ctx.EntityType, ctx.EntityID}, column.Name)
	if err != nil {
		return relationErrorHTML(fmt.Errorf("could not load %s: %w", column.Name, err))
	}
	list, _ := value.(*RelatedList)
	if list == nil {
		list = &RelatedList{}
	}
	if column.Kind == mrql.ColumnCount {
		return ctx.observed(strconv.FormatInt(list.Total, 10))
	}
	text := html.EscapeString(strings.Join(list.Names, ", "))
	if more := list.Total - int64(len(list.Names)); more > 0 {
		text += " " + ctx.observed("+"+strconv.FormatInt(more, 10)+" more")
	}
	return text
}

// metaSlice is what a table needs of the schema of one Meta path.
type metaSlice struct {
	title  string
	titles []enumTitle // of the value, or of a list's entries
}

type enumTitle struct {
	value any
	title string
}

// slice reads the schema of a Meta path. A schema without conditions gives every
// row the same answer, so it is read once.
func (t *entityTable) slice(ctx MetaShortcodeContext, path string) *metaSlice {
	key := [2]string{ctx.MetaSchema, path}
	if known := t.slices[key]; known != nil {
		return known
	}
	slice := &metaSlice{}
	var node struct {
		Title string `json:"title"`
		enumSchema
		Items enumSchema `json:"items"`
	}
	if json.Unmarshal([]byte(ctx.schemaSlice(path)), &node) == nil {
		slice.title = strings.TrimSpace(node.Title)
		slice.titles = append(node.titles(), node.Items.titles()...)
	}
	if !strings.Contains(ctx.MetaSchema, `"if"`) {
		t.slices[key] = slice
	}
	return slice
}

type enumSchema struct {
	OneOf []map[string]any `json:"oneOf"`
}

// titles are the labels of a labeled enum: a oneOf whose every entry is a const.
func (s enumSchema) titles() []enumTitle {
	var out []enumTitle
	for _, entry := range s.OneOf {
		value, ok := entry["const"]
		if !ok {
			return nil
		}
		for _, key := range LabeledEnumComplexKeys {
			if _, complex := entry[key]; complex {
				return nil
			}
		}
		if title, _ := entry["title"].(string); title != "" {
			out = append(out, enumTitle{value, title})
		}
	}
	return out
}

func (t *entityTable) metaText(ctx MetaShortcodeContext, path string) string {
	value := ctx.rawValueAtPath(path)
	if value == nil {
		return ""
	}
	var titles []enumTitle
	if ctx.MetaSchema != "" {
		titles = t.slice(ctx, path).titles
	}
	entries, isList := value.([]any)
	if !isList {
		return metaCellText(ctx, value, titles)
	}
	parts := make([]string, len(entries))
	for i, entry := range entries {
		if !t.m.tick() {
			return ""
		}
		parts[i] = metaCellText(ctx, entry, titles)
	}
	return strings.Join(parts, ", ")
}

func metaCellText(ctx MetaShortcodeContext, value any, titles []enumTitle) string {
	for _, known := range titles {
		if reflect.DeepEqual(known.value, value) {
			return known.title
		}
	}
	if yes, ok := value.(bool); ok {
		if yes {
			return ctx.observed("Yes")
		}
		return ctx.observed("No")
	}
	return formatJSONScalarObserved(ctx, value, formatSpec{})
}

// header is a column's name for people: the schema title of a Meta value when
// every row has the same category, else the field name in words.
func (t *entityTable) header(column mrql.Column, rows []QueryResultItem) string {
	if column.Kind == mrql.ColumnMeta && len(rows) > 0 && rows[0].CategoryID != 0 {
		same := true
		for _, row := range rows[1:] {
			if row.EntityType != rows[0].EntityType || row.CategoryID != rows[0].CategoryID {
				same = false
				break
			}
		}
		if same {
			if title := t.slice(t.rowContext(rows[0]), column.Field).title; title != "" {
				return title
			}
		}
		return columnWords(column.Field)
	}
	return columnWords(strings.TrimPrefix(column.Name, "meta."))
}

// columnWords writes a field name as words: startDate is "Start date",
// tags.count "Tags count", guid "GUID".
func columnWords(name string) string {
	switch name {
	case "id", "guid", "url":
		return strings.ToUpper(name)
	}
	var b strings.Builder
	last := ' '
	for _, r := range name {
		switch {
		case r == '.' || r == '_' || r == '-' || unicode.IsSpace(r):
			r = ' '
			if last == ' ' {
				continue
			}
		case unicode.IsUpper(r) && unicode.IsLower(last):
			b.WriteByte(' ')
			r = unicode.ToLower(r)
		}
		b.WriteRune(r)
		last = r
	}
	words := strings.TrimSpace(b.String())
	first, size := utf8.DecodeRuneInString(words)
	if size == 0 {
		return name
	}
	return string(unicode.ToUpper(first)) + words[size:]
}

// mrqlItemTemplate is the per-row template of the [mrql] block tk opens, one of
// spans; "" without a block, or without a columns= that conflicts with one.
func mrqlItemTemplate(lm *renderMeter, input string, tk token, spans [][2]int) string {
	if _, ok := tk.attrs["columns"]; !ok {
		return ""
	}
	for _, span := range spans {
		if span[0] == tk.end {
			return parseMRQLSlotsM(lm, input[span[0]:span[1]]).Item
		}
	}
	return ""
}
