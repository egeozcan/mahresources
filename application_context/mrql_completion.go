package application_context

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"mahresources/constants"
	"mahresources/mrql"
)

const (
	// mrqlCompletionTimeout bounds all database work of one completion request.
	// Past it the caller gets the static suggestions.
	mrqlCompletionTimeout = 150 * time.Millisecond
	// mrqlCompletionStatementTimeout is what PostgreSQL is told. It is shorter
	// so that the server ends a slow statement itself: a client-side cancel
	// closes the connection.
	mrqlCompletionStatementTimeout = 120 * time.Millisecond

	mrqlCompletionMax = 20
	// mrqlContainsMinPrefix is the shortest text looked for inside tag names.
	// PostgreSQL's trigram index cannot serve a shorter one.
	mrqlContainsMinPrefix = 3
	mrqlTaxonomyMax       = 1000
	mrqlContentTypeMax    = 200

	// The Meta sample: the newest rows, and for a confined caller the newest of
	// each visible group.
	mrqlSampleRows         = 2000
	mrqlSampleRowsPerGroup = 200
	mrqlSampleRowBytes     = 16 << 10
	mrqlSampleBytes        = 4 << 20
	mrqlSampleMaxKeys      = 300
	mrqlSampleMaxValues    = 2000
	mrqlSampleValuesPerKey = 100
	mrqlSampleValueRunes   = 80
	mrqlMetaMaxDepth       = 4

	mrqlSchemaMax      = 500
	mrqlSchemaMaxBytes = 256 << 10
)

const (
	mrqlFromSchema = "from the schema"
	mrqlFromSample = "from recent items"
)

// mrqlTaxonomyTables are global: every role may read them.
var mrqlTaxonomyTables = map[mrql.EntityType]string{
	mrql.EntityResource: "resource_categories",
	mrql.EntityNote:     "note_types",
	mrql.EntityGroup:    "categories",
}

var mrqlEntityTables = map[mrql.EntityType]string{
	mrql.EntityResource: "resources",
	mrql.EntityNote:     "notes",
	mrql.EntityGroup:    "groups",
}

// completeMRQL completes query at cursor, with real names where they fit and
// the static suggestions where there are none.
// filter is set for a list filter, which has no clauses.
func (ctx *MahresourcesContext) completeMRQL(query string, cursor int, filter bool) []mrql.Suggestion {
	c := mrql.CompleteAt(query, cursor)
	w := c.Wanted
	if w == nil {
		return c.Suggestions
	}
	if filter && w.ScopeClause {
		return nil
	}
	real := ctx.mrqlValueSuggestions(*w)
	if len(real) == 0 {
		return c.Suggestions
	}
	var also []mrql.Suggestion
	for _, s := range c.Suggestions {
		if w.Also != "" && s.Type == w.Also {
			also = append(also, w.Suggest(s.Value, s.Type, s.Label))
		}
	}
	real = real[:min(len(real), mrqlCompletionMax-len(also))]
	if w.Also == "operator" {
		return append(also, real...)
	}
	real = append(real, also...)
	if w.Written != "" && len(real) == 1 && real[0].Value == w.Written {
		return nil // nothing left to complete
	}
	return real
}

// mrqlCompleter reads the names for one completion request. Its statements are
// raw SQL, which no scope callback sees, on a handle that may carry no scope
// filter at all (WithMRQLPrincipal), so every read of groups, resources or
// notes confines itself to root here.
type mrqlCompleter struct {
	db       *gorm.DB
	postgres bool
	cache    *mrqlCompletionCache
	// root is the scope root of a confined caller, 0 for one who sees all.
	root uint
	// deny marks a caller who may see no group, resource or note.
	deny bool
}

func (ctx *MahresourcesContext) mrqlValueSuggestions(w mrql.ValueWanted) []mrql.Suggestion {
	if strings.ContainsRune(w.Prefix, 0) { // PostgreSQL text cannot hold it
		return nil
	}
	reqCtx, cancel := context.WithTimeout(ctx.db.Statement.Context, mrqlCompletionTimeout)
	defer cancel()
	root, _, deny := ctx.principalForcedScope()
	c := &mrqlCompleter{
		db:       ctx.db.Session(&gorm.Session{Context: reqCtx, Logger: logger.Discard}),
		postgres: ctx.Config.DbType == constants.DbTypePosgres,
		cache:    ctx.mrqlCompletions,
		root:     root,
		deny:     deny,
	}

	var out []mrql.Suggestion
	var err error
	switch w.Source {
	case mrql.ValueTags:
		out, err = c.tags(w)
	case mrql.ValueTaxonomy:
		out, err = c.taxonomy(w)
	case mrql.ValueGroups:
		out, err = c.groups(w)
	case mrql.ValueContentTypes:
		out, err = c.contentTypes(w)
	case mrql.ValueMetaKeys, mrql.ValueMetaValues:
		out, err = c.meta(w)
	}
	// Completion fails to the static list. What was read before a deadline is
	// still good.
	if err != nil && reqCtx.Err() == nil && pgSQLState(err) != sqlStateQueryCanceled {
		log.Printf("[mrql] value completion failed: %v", err)
	}
	return out
}

// read runs fn's statements. On PostgreSQL they run with sequential scans
// priced out: on a table that is large but has not been analysed, or where a
// LIMIT makes a scan look cheap, the planner would otherwise read the table
// from the front.
func (c *mrqlCompleter) read(fn func(db *gorm.DB) error) error {
	if !c.postgres {
		return fn(c.db)
	}
	return c.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT set_config('enable_seqscan', 'off', true), set_config('statement_timeout', ?, true)",
			strconv.FormatInt(mrqlCompletionStatementTimeout.Milliseconds(), 10)).Error; err != nil {
			return err
		}
		return fn(tx)
	})
}

// likeLiteral escapes s for a LIKE pattern with ESCAPE '\'.
var likeLiteral = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// prefixCondition is a predicate for names that start with prefix in any case,
// or "1 = 1". Both forms can use an index: SQLite a range on LOWER(name),
// PostgreSQL the trigram index. A range is wrong on PostgreSQL, where a
// language collation does not keep names with one prefix together.
func (c *mrqlCompleter) prefixCondition(column, prefix string) (string, []any) {
	switch {
	case prefix == "":
		return "1 = 1", nil
	case c.postgres:
		return column + ` ILIKE ? ESCAPE '\'`, []any{likeLiteral.Replace(prefix) + "%"}
	}
	return "LOWER(" + column + ") >= LOWER(?) AND LOWER(" + column + ") < LOWER(?)",
		[]any{prefix, prefix + string(utf8.MaxRune)}
}

// tagPrefixQuery and the other *Query methods build the SQL apart from running
// it, so that tests can explain it.
func (c *mrqlCompleter) tagPrefixQuery(prefix string, limit int) (string, []any) {
	cond, args := c.prefixCondition("name", prefix)
	return "SELECT name FROM tags WHERE " + cond + " ORDER BY LOWER(name), id LIMIT ?", append(args, limit)
}

// tagContainsQuery finds text anywhere in a tag name. SQLite has no index for
// that, so it reads the names from the unique index and not the table.
func (c *mrqlCompleter) tagContainsQuery(text string, limit int) (string, []any) {
	like := "LIKE"
	if c.postgres {
		like = "ILIKE"
	}
	return "SELECT name FROM tags WHERE name " + like + ` ? ESCAPE '\' ORDER BY name LIMIT ?`,
		[]any{"%" + likeLiteral.Replace(text) + "%", limit}
}

func (c *mrqlCompleter) tags(w mrql.ValueWanted) ([]mrql.Suggestion, error) {
	out := newMRQLSuggester(w)
	err := c.read(func(db *gorm.DB) error {
		sql, args := c.tagPrefixQuery(w.Prefix, out.fetchLimit())
		var names []string
		if err := db.Raw(sql, args...).Scan(&names).Error; err != nil {
			return err
		}
		for _, name := range names {
			out.name(name, "")
		}
		if out.full() || utf8.RuneCountInString(w.Prefix) < mrqlContainsMinPrefix {
			return nil
		}
		sql, args = c.tagContainsQuery(w.Prefix, out.fetchLimit())
		names = nil
		if err := db.Raw(sql, args...).Scan(&names).Error; err != nil {
			return err
		}
		for _, name := range names {
			out.name(name, "")
		}
		return nil
	})
	return out.list, err
}

func (c *mrqlCompleter) taxonomy(w mrql.ValueWanted) ([]mrql.Suggestion, error) {
	var names []string
	err := c.read(func(db *gorm.DB) error {
		return db.Raw(mrqlTaxonomyQuery(w.Entity), mrqlTaxonomyMax).Scan(&names).Error
	})
	out := newMRQLSuggester(w)
	for _, name := range prefixFirst(names, w.Prefix, itself) {
		out.name(name, "")
	}
	return out.list, err
}

func mrqlTaxonomyQuery(entity mrql.EntityType) string {
	return "SELECT name FROM " + mrqlTaxonomyTables[entity] + " ORDER BY name LIMIT ?"
}

type mrqlGroupName struct {
	Name   string
	Parent *string
}

// groupQuery reads group names and their visible parents. A confined caller's
// groups are reached from the scope root down, by primary key, and the root's
// own parent, which lies outside, reads as none.
func (c *mrqlCompleter) groupQuery(prefix string, limit int) (string, []any) {
	cond, args := c.prefixCondition("g.name", prefix)
	const tail = " ORDER BY LOWER(g.name), g.id LIMIT ?"
	if c.root == 0 {
		return "SELECT g.name, p.name AS parent FROM groups g LEFT JOIN groups p ON p.id = g.owner_id WHERE " + cond + tail,
			append(args, limit)
	}
	return mrql.SubtreeCTEDefinition + ` SELECT g.name, p.name AS parent
			FROM scope_tree st CROSS JOIN groups g LEFT JOIN groups p ON p.id = g.owner_id AND g.id <> ?
			WHERE g.id = st.id AND ` + cond + tail,
		append(append([]any{c.root, c.root}, args...), limit)
}

func (c *mrqlCompleter) groups(w mrql.ValueWanted) ([]mrql.Suggestion, error) {
	if c.deny {
		return nil, nil
	}
	out := newMRQLSuggester(w)
	sql, args := c.groupQuery(w.Prefix, out.fetchLimit())
	var rows []mrqlGroupName
	err := c.read(func(db *gorm.DB) error { return db.Raw(sql, args...).Scan(&rows).Error })
	for _, row := range rows {
		label := ""
		if row.Parent != nil {
			label = "in " + *row.Parent
		}
		out.name(row.Name, label)
	}
	return out.list, err
}

// mrqlContentTypeQuery is a skip scan: each step seeks the smallest value
// above the last one, so its cost is the number of types and not of resources.
const mrqlContentTypeQuery = `WITH RECURSIVE types(v) AS (
	SELECT MIN(content_type) FROM resources WHERE content_type > ''
	UNION ALL
	SELECT (SELECT MIN(r.content_type) FROM resources r WHERE r.content_type > types.v) FROM types WHERE types.v IS NOT NULL
) SELECT v FROM types WHERE v IS NOT NULL LIMIT ?`

// contentTypes offers the types in use. The skip scan cannot tell who may see
// a type, so a confined caller gets the types in their sample.
func (c *mrqlCompleter) contentTypes(w mrql.ValueWanted) ([]mrql.Suggestion, error) {
	if c.deny {
		return nil, nil
	}
	var types []string
	var err error
	if c.root == 0 {
		types, err = cachedCompletion(c.cache, mrqlCompletionKey{kind: mrqlCompletionContentTypes}, func() (types []string, err error) {
			err = c.read(func(db *gorm.DB) error {
				return db.Raw(mrqlContentTypeQuery, mrqlContentTypeMax).Scan(&types).Error
			})
			return types, err
		})
	} else {
		var sample *mrqlSample
		if sample, err = c.sample(mrql.EntityResource); err == nil {
			types = sample.contentTypes
		}
	}
	out := newMRQLSuggester(w)
	for _, t := range prefixFirst(types, w.Prefix, itself) {
		out.name(t, "")
	}
	return out.list, err
}

// meta offers keys, or the values of one key: first those the schemas of the
// entity's categories declare, then those found in a sample of rows.
func (c *mrqlCompleter) meta(w mrql.ValueWanted) ([]mrql.Suggestion, error) {
	entities := []mrql.EntityType{w.Entity}
	if w.Entity == mrql.EntityUnspecified {
		entities = []mrql.EntityType{mrql.EntityResource, mrql.EntityNote, mrql.EntityGroup}
	}
	var declared, found []mrqlMetaKey
	var firstErr error
	for _, entity := range entities {
		keys, err := c.schemaKeys(entity)
		if err != nil && firstErr == nil {
			firstErr = err
		}
		declared = append(declared, keys...)
	}
	if !c.deny {
		for _, entity := range entities {
			sample, err := c.sample(entity)
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			found = append(found, sample.keys...)
		}
	}

	out := newMRQLSuggester(w)
	for _, source := range []struct {
		keys  []mrqlMetaKey
		label string
	}{{declared, mrqlFromSchema}, {found, mrqlFromSample}} {
		if w.Source == mrql.ValueMetaKeys {
			for _, k := range prefixFirst(source.keys, w.Prefix, func(k mrqlMetaKey) string { return k.path }) {
				out.add(w.Chain+k.path, "field", source.label)
			}
			continue
		}
		var values []mrqlMetaValue
		for _, k := range source.keys {
			if k.path == w.MetaKey {
				values = append(values, k.values...)
			}
		}
		for _, v := range prefixFirst(values, w.Prefix, func(v mrqlMetaValue) string { return v.text }) {
			label := v.label
			if label == "" {
				label = source.label
			}
			if v.quoted {
				out.name(v.text, label)
			} else if !w.Pattern {
				out.add(v.text, "value", label)
			}
		}
	}
	return out.list, firstErr
}

// mrqlMetaKey is a path under meta with the values known for it.
type mrqlMetaKey struct {
	path   string
	values []mrqlMetaValue
}

// mrqlMetaValue is a scalar Meta value. Booleans and numbers are written bare.
type mrqlMetaValue struct {
	text   string
	quoted bool
	label  string
}

var mrqlMetaBooleans = []mrqlMetaValue{{text: "true"}, {text: "false"}}

// schemaKeys lists what the MetaSchemas of an entity's categories declare.
// Schemas are part of the taxonomy, which every role may read.
func (c *mrqlCompleter) schemaKeys(entity mrql.EntityType) ([]mrqlMetaKey, error) {
	key := mrqlCompletionKey{kind: mrqlCompletionSchema, entity: entity}
	return cachedCompletion(c.cache, key, func() ([]mrqlMetaKey, error) {
		var schemas []string
		err := c.read(func(db *gorm.DB) error {
			return db.Raw("SELECT meta_schema FROM "+mrqlTaxonomyTables[entity]+
				" WHERE meta_schema <> '' AND LENGTH(meta_schema) <= ? ORDER BY id LIMIT ?", mrqlSchemaMaxBytes, mrqlSchemaMax).
				Scan(&schemas).Error
		})
		if err != nil {
			return nil, err
		}
		keys := newMRQLMetaKeys()
		for _, schema := range schemas {
			if err := c.db.Statement.Context.Err(); err != nil {
				return nil, err
			}
			var root map[string]any
			if json.Unmarshal([]byte(schema), &root) == nil {
				keys.addSchema(root, expandSchemaNode(root, root), "", 1)
			}
		}
		return keys.inOrder(), nil
	})
}

// mrqlSample is what a sample of rows holds, most frequent first.
type mrqlSample struct {
	contentTypes []string // resources only
	keys         []mrqlMetaKey
}

// sampleQuery reads content_type (empty except for resources) and meta of the
// newest rows. For a confined caller it goes from group to group, which costs
// an index seek each, and stops at the row limit.
func (c *mrqlCompleter) sampleQuery(entity mrql.EntityType) (string, []any) {
	table := mrqlEntityTables[entity]
	columns := func(alias string) string {
		contentType := "''"
		if entity == mrql.EntityResource {
			contentType = "COALESCE(" + alias + ".content_type, '')"
		}
		size, text := "LENGTH(%[1]s.meta)", "%[1]s.meta"
		if c.postgres {
			size, text = "pg_column_size(%[1]s.meta)", "%[1]s.meta::text"
		}
		return contentType + " AS content_type, " +
			fmt.Sprintf("CASE WHEN "+size+" <= %[2]d THEN "+text+" END AS meta", alias, mrqlSampleRowBytes)
	}
	switch {
	case c.root == 0:
		return "SELECT " + columns("r") + " FROM " + table + " r ORDER BY r.id DESC LIMIT ?", []any{mrqlSampleRows}
	case entity == mrql.EntityGroup:
		return mrql.SubtreeCTEDefinition + " SELECT " + columns("r") +
			" FROM scope_tree st CROSS JOIN groups r WHERE r.id = st.id LIMIT ?", []any{c.root, mrqlSampleRows}
	case c.postgres:
		// No ORDER BY: the owner index does not hold ids in order, and sorting a
		// group with a million rows would not finish in time.
		return mrql.SubtreeCTEDefinition + ` SELECT s.content_type, s.meta FROM scope_tree st CROSS JOIN LATERAL (
				SELECT ` + columns("r") + " FROM " + table + ` r WHERE r.owner_id = st.id LIMIT ?
			) s LIMIT ?`, []any{c.root, mrqlSampleRowsPerGroup, mrqlSampleRows}
	}
	return mrql.SubtreeCTEDefinition + " SELECT " + columns("r") + " FROM scope_tree st CROSS JOIN " + table + ` r WHERE r.id IN (
			SELECT x.id FROM ` + table + ` x WHERE x.owner_id = st.id ORDER BY x.id DESC LIMIT ?
		) LIMIT ?`, []any{c.root, mrqlSampleRowsPerGroup, mrqlSampleRows}
}

// sample reads a bounded number of visible rows instead of the distinct keys
// of a table, which would take a full scan. Rare keys can be missing.
func (c *mrqlCompleter) sample(entity mrql.EntityType) (*mrqlSample, error) {
	key := mrqlCompletionKey{kind: mrqlCompletionSample, root: c.root, entity: entity}
	return cachedCompletion(c.cache, key, func() (*mrqlSample, error) {
		types := map[string]int{}
		keys := newMRQLMetaKeys()
		err := c.read(func(db *gorm.DB) error {
			sql, args := c.sampleQuery(entity)
			rows, err := db.Raw(sql, args...).Rows()
			if err != nil {
				return err
			}
			defer rows.Close()
			size := 0
			for rows.Next() && size < mrqlSampleBytes {
				var contentType string
				var meta []byte
				if err := rows.Scan(&contentType, &meta); err != nil {
					return err
				}
				if contentType != "" {
					types[contentType]++
				}
				size += len(meta)
				var values map[string]any
				if json.Unmarshal(meta, &values) == nil {
					keys.addMeta(values, "", 1)
				}
			}
			return rows.Err()
		})
		if err != nil {
			return nil, err
		}
		return &mrqlSample{contentTypes: byCount(types), keys: keys.byCount()}, nil
	})
}

// byCount returns the keys of counts, most frequent first, then by name.
func byCount(counts map[string]int) []string {
	names := make([]string, 0, len(counts))
	for name := range counts {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		if a, b := counts[names[i]], counts[names[j]]; a != b {
			return a > b
		}
		return names[i] < names[j]
	})
	return names
}

// mrqlMetaKeys collects Meta paths and their values within fixed bounds.
type mrqlMetaKeys struct {
	keys   map[string]*mrqlMetaKeyCount // nil for a path MRQL cannot name
	order  []string
	values int
}

type mrqlMetaKeyCount struct {
	seen   int
	values map[mrqlMetaValue]int
	order  []mrqlMetaValue
}

func newMRQLMetaKeys() *mrqlMetaKeys {
	return &mrqlMetaKeys{keys: map[string]*mrqlMetaKeyCount{}}
}

// key returns the count for path, or nil when it is not to be collected.
func (m *mrqlMetaKeys) key(path string) *mrqlMetaKeyCount {
	k, known := m.keys[path]
	if !known {
		if len(m.keys) >= mrqlSampleMaxKeys {
			return nil
		}
		if mrql.IsMetaPath(path) {
			k = &mrqlMetaKeyCount{values: map[mrqlMetaValue]int{}}
			m.order = append(m.order, path)
		}
		m.keys[path] = k
	}
	if k != nil {
		k.seen++
	}
	return k
}

func (m *mrqlMetaKeys) value(k *mrqlMetaKeyCount, v mrqlMetaValue) {
	if _, known := k.values[v]; !known {
		if m.values >= mrqlSampleMaxValues || len(k.values) >= mrqlSampleValuesPerKey {
			return
		}
		m.values++
		k.order = append(k.order, v)
	}
	k.values[v]++
}

// addMeta collects one row's Meta. An object is not a value to compare with,
// so its members are collected in its place.
func (m *mrqlMetaKeys) addMeta(meta map[string]any, prefix string, depth int) {
	for name, value := range meta {
		path := prefix + name
		if members, ok := value.(map[string]any); ok {
			if depth < mrqlMetaMaxDepth {
				m.addMeta(members, path+".", depth+1)
			}
			continue
		}
		k := m.key(path)
		if k == nil {
			continue
		}
		switch v := value.(type) {
		case bool:
			for _, b := range mrqlMetaBooleans {
				m.value(k, b)
			}
		case string:
			if v != "" && utf8.RuneCountInString(v) <= mrqlSampleValueRunes {
				m.value(k, mrqlMetaValue{text: v, quoted: true})
			}
		}
	}
}

// addSchema collects the properties that nodes, one schema with its composed
// branches, declare.
func (m *mrqlMetaKeys) addSchema(root map[string]any, nodes []map[string]any, prefix string, depth int) {
	names := map[string]bool{}
	for _, node := range nodes {
		properties, _ := node["properties"].(map[string]any)
		for name := range properties {
			names[name] = true
		}
	}
	for _, name := range slices.Sorted(maps.Keys(names)) {
		path := prefix + name
		children := schemaChildNodes(root, nodes, name)
		object := false
		for _, child := range children {
			_, has := child["properties"].(map[string]any)
			object = object || has
		}
		if object {
			if depth < mrqlMetaMaxDepth {
				m.addSchema(root, children, path+".", depth+1)
			}
			continue
		}
		if k := m.key(path); k != nil {
			for _, child := range children {
				m.addSchemaValues(k, child)
			}
		}
	}
}

func (m *mrqlMetaKeys) addSchemaValues(k *mrqlMetaKeyCount, node map[string]any) {
	add := func(value any, label string) {
		switch v := value.(type) {
		case string:
			m.value(k, mrqlMetaValue{text: v, quoted: true, label: label})
		case bool:
			m.value(k, mrqlMetaValue{text: strconv.FormatBool(v), label: label})
		case float64:
			if v >= 0 { // MRQL has no negative number literal
				m.value(k, mrqlMetaValue{text: strconv.FormatFloat(v, 'f', -1, 64), label: label})
			}
		}
	}
	if value, ok := node["const"]; ok {
		title, _ := node["title"].(string)
		add(value, title)
	}
	enum, _ := node["enum"].([]any)
	for _, value := range enum {
		add(value, "")
	}
	types, _ := node["type"].([]any)
	if single, ok := node["type"].(string); ok {
		types = []any{single}
	}
	for _, t := range types {
		if t == "boolean" {
			for _, b := range mrqlMetaBooleans {
				m.value(k, b)
			}
		}
	}
}

// inOrder returns the keys and values in the order they were declared.
func (m *mrqlMetaKeys) inOrder() []mrqlMetaKey {
	out := make([]mrqlMetaKey, 0, len(m.order))
	for _, path := range m.order {
		out = append(out, mrqlMetaKey{path: path, values: m.keys[path].order})
	}
	return out
}

// byCount returns the keys and values, most frequent first, then by name.
func (m *mrqlMetaKeys) byCount() []mrqlMetaKey {
	out := m.inOrder()
	sort.Slice(out, func(i, j int) bool {
		if a, b := m.keys[out[i].path].seen, m.keys[out[j].path].seen; a != b {
			return a > b
		}
		return out[i].path < out[j].path
	})
	for _, key := range out {
		counts := m.keys[key.path].values
		sort.Slice(key.values, func(i, j int) bool {
			if a, b := counts[key.values[i]], counts[key.values[j]]; a != b {
				return a > b
			}
			return key.values[i].text < key.values[j].text
		})
	}
	return out
}

// prefixFirst returns the items whose text contains typed in any case, those
// that start with it first.
func prefixFirst[T any](items []T, typed string, text func(T) string) []T {
	typed = strings.ToLower(typed)
	var starts, contains []T
	for _, item := range items {
		switch lower := strings.ToLower(text(item)); {
		case strings.HasPrefix(lower, typed):
			starts = append(starts, item)
		case strings.Contains(lower, typed):
			contains = append(contains, item)
		}
	}
	return append(starts, contains...)
}

func itself(s string) string { return s }

// mrqlSuggester builds the list for one position: at most mrqlCompletionMax
// suggestions, none twice, none that would not mean what it says.
type mrqlSuggester struct {
	wanted mrql.ValueWanted
	list   []mrql.Suggestion
	seen   map[string]bool
}

func newMRQLSuggester(w mrql.ValueWanted) *mrqlSuggester {
	return &mrqlSuggester{wanted: w, seen: map[string]bool{}}
}

func (s *mrqlSuggester) full() bool { return len(s.list) >= mrqlCompletionMax }

// fetchLimit is how many rows to read. Some are dropped by literalOK or seen
// twice, so it is more than the list holds.
func (s *mrqlSuggester) fetchLimit() int { return 3 * mrqlCompletionMax }

// literalOK reports whether name can be offered. After ~ the characters * ?
// and \ are not literal, and a control character cannot be typed or shown.
func (s *mrqlSuggester) literalOK(name string) bool {
	return !(s.wanted.Pattern && strings.ContainsAny(name, `*?\`)) && !strings.ContainsFunc(name, unicode.IsControl)
}

func (s *mrqlSuggester) name(name, label string) {
	if name != "" && s.literalOK(name) {
		s.add(mrql.QuoteString(name), "value", label)
	}
}

func (s *mrqlSuggester) add(value, kind, label string) {
	// Two groups may share a name; the label tells them apart. Anything else
	// with the same value is the same suggestion.
	key := value
	if s.wanted.Source == mrql.ValueGroups {
		key += "\x00" + label
	}
	if s.full() || s.seen[key] {
		return
	}
	s.seen[key] = true
	s.list = append(s.list, s.wanted.Suggest(value, kind, label))
}
