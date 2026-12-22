package application_context

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/spf13/afero"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"mahresources/auth"
	"mahresources/constants"
	"mahresources/models"
	"mahresources/models/types"
	"mahresources/mrql"
)

func newMRQLCompletionSQLiteContext(t *testing.T) *MahresourcesContext {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=private", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(
		&models.Category{}, &models.TemplateRevision{}, &models.ResourceCategory{}, &models.NoteType{}, &models.Tag{},
		&models.Series{}, &models.Group{}, &models.Resource{}, &models.Note{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := models.EnsureResourceListIndexes(db); err != nil {
		t.Fatalf("resource list indexes: %v", err)
	}
	if err := models.EnsureSiblingNavIndexes(db); err != nil {
		t.Fatalf("sibling navigation indexes: %v", err)
	}
	ctx := NewMahresourcesContext(afero.NewMemMapFs(), db, sqlx.NewDb(sqlDB, "sqlite3"), &MahresourcesConfig{DbType: constants.DbTypeSqlite})
	cleanupMahresourcesTestContext(t, ctx)
	return ctx
}

type mrqlCompletionWorld struct {
	t       *testing.T
	ctx     *MahresourcesContext
	outside *models.Group // holds everything a confined caller must not see
	root    *models.Group
	child   *models.Group
	album   *models.ResourceCategory
}

func (w *mrqlCompletionWorld) create(v any) {
	w.t.Helper()
	if err := w.ctx.db.Create(v).Error; err != nil {
		w.t.Fatalf("create %T: %v", v, err)
	}
}

func (w *mrqlCompletionWorld) resource(name string, owner *uint, contentType, meta string) {
	w.create(&models.Resource{Name: name, OwnerId: owner, ResourceCategoryId: w.album.ID, ContentType: contentType, Meta: types.JSON(meta)})
}

func newMRQLCompletionWorld(t *testing.T, ctx *MahresourcesContext) *mrqlCompletionWorld {
	w := &mrqlCompletionWorld{t: t, ctx: ctx}
	for _, name := range []string{"Vacation", "valuation", "carnival", `Van "Life"`, "va*", "Übung", "100%", "1000"} {
		w.create(&models.Tag{Name: name})
	}
	w.album = &models.ResourceCategory{Name: "Photo Album", MetaSchema: `{"type":"object","properties":{
		"status":{"enum":["open","in progress",3,-1,null]},
		"done":{"type":"boolean"},
		"size":{"oneOf":[{"const":"s","title":"Small"},{"const":"l","title":"Large"}]},
		"address":{"$ref":"#/$defs/address"},
		"due-date":{"type":"string"}},
		"$defs":{"address":{"type":"object","properties":{"city":{"enum":["Berlin"]}}}}}`}
	w.create(w.album)
	w.create(&models.Category{Name: "Person"})
	w.create(&models.NoteType{Name: "Meeting"})

	w.outside = &models.Group{Name: "Acme Holding", Meta: types.JSON(`{"secretGroupKey":"x"}`)}
	w.create(w.outside)
	w.root = &models.Group{Name: "Acme Root", OwnerId: &w.outside.ID, Meta: types.JSON(`{"region":"north"}`)}
	w.create(w.root)
	w.child = &models.Group{Name: "acme child", OwnerId: &w.root.ID, Meta: types.JSON(`{"region":"south"}`)}
	w.create(w.child)

	w.resource("inside", &w.child.ID, "image/png", `{"color":"red","flag":true,"address":{"zip":"10115"},"bad key":"x","nested":{},"n":4}`)
	w.resource("inside2", &w.root.ID, "image/jpeg", `{"color":"red"}`)
	w.resource("inside3", &w.root.ID, "image/png", `{"color":"rose"}`)
	w.resource("outside", &w.outside.ID, "video/secret", `{"color":"ruby","secretKey":"hidden"}`)
	w.resource("ownerless", nil, "audio/secret", `{"secretKey2":"hidden2"}`)
	return w
}

// at completes at the "|" in query and returns "value (label)" for each
// suggestion.
func (w *mrqlCompletionWorld) at(ctx *MahresourcesContext, query string) []string {
	cut := strings.Index(query, "|")
	var out []string
	for _, s := range ctx.CompleteMRQL(query[:cut]+query[cut+1:], cut) {
		text := s.Value
		if s.Label != "" {
			text += " (" + s.Label + ")"
		}
		out = append(out, text)
	}
	return out
}

// real is at without the static list, which carries no range.
func (w *mrqlCompletionWorld) real(ctx *MahresourcesContext, query string) []string {
	cut := strings.Index(query, "|")
	if got := ctx.CompleteMRQL(query[:cut]+query[cut+1:], cut); len(got) > 0 && got[0].From == nil {
		return nil
	}
	return w.at(ctx, query)
}

func (w *mrqlCompletionWorld) expect(ctx *MahresourcesContext, query string, want ...string) {
	w.t.Helper()
	if got := w.real(ctx, query); !slices.Equal(got, want) {
		w.t.Errorf("%s\n got %q\nwant %q", query, got, want)
	}
}

func TestMRQLCompletionValues(t *testing.T) {
	runMRQLCompletionValues(t, newMRQLCompletionSQLiteContext(t))
}

func runMRQLCompletionValues(t *testing.T, ctx *MahresourcesContext) {
	w := newMRQLCompletionWorld(t, ctx)
	w.expect(ctx, `tags = "va|"`, `"va*"`, `"Vacation"`, `"valuation"`, `"Van \"Life\""`)
	w.expect(ctx, `tags = "van \"l|`, `"Van \"Life\""`)
	w.expect(ctx, `tags ~ "va|`, `"Vacation"`, `"valuation"`, `"Van \"Life\""`)
	// Names that only contain the text follow those that start with it.
	w.expect(ctx, `tags NOT IN ("x", "VAL|`, `"valuation"`, `"carnival"`)
	// % is a character of the name, not a wildcard.
	w.expect(ctx, `tags = "100%|"`, `"100%"`)
	w.expect(ctx, `tags = "nothing like it|"`)
	if got := ctx.CompleteMRQL(`name = "Ü" AND tags = "Üb"`, 24); len(got) != 1 || got[0].Value != `"Übung"` {
		t.Errorf("after and with a letter outside ASCII: %+v", got)
	}

	w.expect(ctx, `type = resource AND category = "ph|"`, `"Photo Album"`)
	w.expect(ctx, `type = group AND category = "|"`, `"Person"`)
	w.expect(ctx, `type = resource AND owner.category = "per|"`, `"Person"`)
	w.expect(ctx, `type = note AND noteType = "meet|"`, `"Meeting"`)

	all := []string{`"acme child" (in Acme Root)`, `"Acme Holding"`, `"Acme Root" (in Acme Holding)`}
	for _, query := range []string{
		`type = resource AND owner = "acme|"`, `type = resource AND owner.name = "acme|"`,
		`type = resource AND groups IN ("acme|`, `type = resource SCOPE "ACME|`, `type = resource AND scope = "acme|"`,
	} {
		w.expect(ctx, query, all...)
	}

	w.expect(ctx, `type = resource AND contentType = "|"`, `"audio/secret"`, `"image/jpeg"`, `"image/png"`, `"video/secret"`)
	w.expect(ctx, `type = resource AND contentType = "png|"`, `"image/png"`)

	w.expect(ctx, `type = resource AND meta.|`,
		"meta.address.city (from the schema)", "meta.done (from the schema)", "meta.size (from the schema)", "meta.status (from the schema)",
		"meta.color (from recent items)", "meta.address.zip (from recent items)", "meta.flag (from recent items)", "meta.n (from recent items)",
		"meta.secretKey (from recent items)", "meta.secretKey2 (from recent items)")
	w.expect(ctx, `type = resource ORDER BY meta.addr|`, "meta.address.city (from the schema)", "meta.address.zip (from recent items)")
	w.expect(ctx, `type = resource AND owner.meta.reg|`, "owner.meta.region (from recent items)")
	w.expect(ctx, `type = resource AND meta.status = |`, `"open" (from the schema)`, `"in progress" (from the schema)`, `3 (from the schema)`)
	w.expect(ctx, `type = resource AND meta.size = |`, `"s" (Small)`, `"l" (Large)`)
	w.expect(ctx, `type = resource AND meta.done = "t|"`, `true (from the schema)`)
	w.expect(ctx, `type = resource AND meta.color = "r|"`, `"red" (from recent items)`, `"rose" (from recent items)`, `"ruby" (from recent items)`)
	w.expect(ctx, `type = resource AND meta.flag = |`, `false (from recent items)`, `true (from recent items)`)
	w.expect(ctx, `meta.col|`, "meta.color (from recent items)")

	// Without a real name the static list stays.
	if got := w.at(ctx, `type = resource AND owner = |`); len(got) == 0 {
		t.Error("nothing offered after owner =")
	}
	if got := w.at(ctx, `type = resource AND meta.none = |`); len(got) == 0 || got[0] != `"value" (enter a value)` {
		t.Errorf("fallback = %q", got)
	}
}

func TestMRQLCompletionFilterRanges(t *testing.T) {
	ctx := newMRQLCompletionSQLiteContext(t)
	newMRQLCompletionWorld(t, ctx)
	query := `name = "Ü" AND tags = "vac"`
	got := ctx.CompleteMRQLFilter(mrql.EntityResource, query, len([]rune(query))-1)
	if len(got) != 1 || got[0].Value != `"Vacation"` || got[0].From == nil {
		t.Fatalf("got %+v", got)
	}
	runes := []rune(query)
	if replaced := string(runes[*got[0].From:*got[0].To]); replaced != `"vac"` {
		t.Errorf("range covers %q", replaced)
	}
}

func scopedMRQLContext(ctx *MahresourcesContext, scope *uint) *MahresourcesContext {
	return ctx.WithMRQLPrincipal(context.Background(), &auth.Principal{UserID: 7, Role: models.RoleGuest, ScopeGroupID: scope})
}

// The handle /v1/mrql/complete runs on has no scope filter, so what a confined
// caller is offered is only as good as the SQL here, and the cache must keep
// the scopes apart.
func TestMRQLCompletionStaysInScope(t *testing.T) {
	runMRQLCompletionStaysInScope(t, newMRQLCompletionSQLiteContext(t))
}

func runMRQLCompletionStaysInScope(t *testing.T, ctx *MahresourcesContext) {
	w := newMRQLCompletionWorld(t, ctx)
	confined := scopedMRQLContext(ctx, &w.root.ID)
	child := scopedMRQLContext(ctx, &w.child.ID)
	denied := scopedMRQLContext(ctx, nil)
	zero := scopedMRQLContext(ctx, uptr(0))

	unconfined := func() {
		// Reads everything, hidden rows included, into the cache.
		for query, hidden := range map[string]string{
			`type = resource AND contentType = "|"`:    `"video/secret"`,
			`type = resource AND meta.secretKey = "|"`: `"hidden" (from recent items)`,
			`type = resource AND meta.sec|`:            `meta.secretKey (from recent items)`,
			`type = group AND meta.sec|`:               `meta.secretGroupKey (from recent items)`,
		} {
			if got := w.real(ctx, query); !slices.Contains(got, hidden) {
				t.Errorf("unconfined %s: got %q, want %q in it", query, got, hidden)
			}
		}
	}
	check := func() {
		t.Helper()
		// The root's own parent is not named.
		w.expect(confined, `type = resource AND owner = "acme|"`, `"acme child" (in Acme Root)`, `"Acme Root"`)
		w.expect(confined, `type = resource SCOPE "acme h|`)
		w.expect(confined, `type = resource AND contentType = "|"`, `"image/png"`, `"image/jpeg"`)
		w.expect(confined, `type = resource AND contentType = "secret|"`)
		w.expect(confined, `type = resource AND meta.color = "|"`, `"red" (from recent items)`, `"rose" (from recent items)`)
		w.expect(confined, `type = resource AND meta.sec|`)
		w.expect(confined, `type = resource AND meta.secretKey = "|"`)
		w.expect(confined, `type = group AND meta.|`, `meta.region (from recent items)`)
		w.expect(confined, `type = group AND meta.region = "|"`, `"north" (from recent items)`, `"south" (from recent items)`)
		w.expect(confined, `meta.secretG|`)

		w.expect(child, `type = resource AND owner = "acme|"`, `"acme child"`)
		w.expect(child, `type = resource AND contentType = "|"`, `"image/png"`)
		w.expect(child, `type = resource AND meta.color = "|"`, `"red" (from recent items)`)
		w.expect(child, `type = group AND meta.region = "|"`, `"south" (from recent items)`)

		for name, none := range map[string]*MahresourcesContext{"no scope group": denied, "scope group 0": zero} {
			for _, query := range []string{
				`type = resource AND owner = "|"`, `type = resource AND owner.name = "ac|"`, `type = resource SCOPE "|`,
				`type = resource AND contentType = "|"`, `type = resource AND meta.color = "|"`, `type = group AND meta.|`, `meta.reg|`,
			} {
				if got := w.real(none, query); len(got) != 0 {
					t.Errorf("%s, %s: offered %q", name, query, got)
				}
			}
			// Global names stay.
			w.expect(none, `tags = "vac|"`, `"Vacation"`)
			w.expect(none, `type = resource AND category = "ph|"`, `"Photo Album"`)
			w.expect(none, `type = resource AND meta.st|`, `meta.status (from the schema)`)
		}
	}
	check()
	unconfined()
	check()
	unconfined()
	if n := ctx.mrqlCompletions.entries.Len(); n == 0 {
		t.Error("nothing was cached, so the second pass proved nothing")
	}
}

func TestMRQLCompletionCache(t *testing.T) {
	ctx := newMRQLCompletionSQLiteContext(t)
	w := newMRQLCompletionWorld(t, ctx)
	now := time.Now()
	ctx.mrqlCompletions.now = func() time.Time { return now }

	const query = `type = resource AND contentType = "font|"`
	w.expect(ctx, query)
	w.resource("new", nil, "font/ttf", `{}`)
	w.expect(ctx, query)
	now = now.Add(mrqlCompletionCacheTTL)
	w.expect(ctx, query, `"font/ttf"`)

	for i := range uint(3 * mrqlCompletionCacheMax) {
		w.at(scopedMRQLContext(ctx, uptr(i+1)), `type = resource AND meta.|`)
	}
	if n := ctx.mrqlCompletions.entries.Len(); n > mrqlCompletionCacheMax {
		t.Errorf("cache holds %d entries, cap is %d", n, mrqlCompletionCacheMax)
	}
}

func TestMRQLMetaKeysAreBounded(t *testing.T) {
	keys := newMRQLMetaKeys()
	for i := range 2 * mrqlSampleMaxKeys {
		for j := range 2 * mrqlSampleValuesPerKey {
			keys.addMeta(map[string]any{fmt.Sprintf("k%d", i): fmt.Sprintf("v%d", j)}, "", 1)
		}
	}
	keys.addMeta(map[string]any{"k0": strings.Repeat("x", mrqlSampleValueRunes+1)}, "", 1)
	out := keys.byCount()
	total := 0
	for _, k := range out {
		total += len(k.values)
		if len(k.values) > mrqlSampleValuesPerKey {
			t.Errorf("%s holds %d values", k.path, len(k.values))
		}
	}
	if len(out) != mrqlSampleMaxKeys || total != mrqlSampleMaxValues {
		t.Errorf("%d keys, %d values", len(out), total)
	}
}

// A read that hangs must not hold the editor: the static list comes back
// within the bound.
func TestMRQLCompletionGivesUpInTime(t *testing.T) {
	ctx := newMRQLCompletionSQLiteContext(t)
	newMRQLCompletionWorld(t, ctx)
	bounded := false
	if err := ctx.db.Callback().Row().Before("gorm:row").Register("test:hang", func(db *gorm.DB) {
		_, bounded = db.Statement.Context.Deadline()
		select {
		case <-db.Statement.Context.Done():
		case <-time.After(10 * time.Second):
		}
	}); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	query := `tags = `
	got := ctx.CompleteMRQL(query, len(query))
	if took := time.Since(start); took > 2*time.Second || !bounded {
		t.Errorf("took %v, deadline set: %v", took, bounded)
	}
	if len(got) != 1 || got[0].Value != `"value"` {
		t.Errorf("fallback = %+v", got)
	}
	if ctx.mrqlCompletions.entries.Len() != 0 {
		t.Error("a failed read was cached")
	}
}

// Every statement has to reach its rows through an index. The only scans left
// are of index entries alone (a tag name containing the text, the taxonomy
// names) and the newest rows by primary key under a LIMIT.
func TestMRQLCompletionQueryPlansSQLite(t *testing.T) {
	ctx := newMRQLCompletionSQLiteContext(t)
	db := ctx.db
	all := &mrqlCompleter{db: db}
	confined := &mrqlCompleter{db: db, root: 5}

	explain := func(sql string, args []any) string {
		return sqliteQueryPlan(t, db, db.Dialector.Explain(sql, args...))
	}
	query := func(sql string, args []any) string { return explain(sql, args) }
	tests := []struct {
		name string
		plan string
		want []string
	}{
		{"tag prefix", query(all.tagPrefixQuery("va", 20)), []string{"SEARCH tags USING INDEX idx_tags_lower_name"}},
		{"any tag", query(all.tagPrefixQuery("", 20)), []string{"SCAN tags USING INDEX idx_tags_lower_name"}},
		{"tag contains", query(all.tagContainsQuery("vac", 20)), []string{"SCAN tags USING COVERING INDEX unique_tag_name"}},
		{"groups", query(all.groupQuery("ac", 20)), []string{"SEARCH g USING INDEX idx_groups_lower_name"}},
		{"any group", query(all.groupQuery("", 20)), []string{"SCAN g USING INDEX idx_groups_lower_name"}},
		{"confined groups", query(confined.groupQuery("ac", 20)), []string{"SEARCH g USING INTEGER PRIMARY KEY"}},
		{"content types", explain(mrqlContentTypeQuery, []any{50}), []string{
			"SEARCH resources USING COVERING INDEX idx_resources_content_type", "SEARCH r USING COVERING INDEX idx_resources_content_type"}},
		{"resource categories", explain(mrqlTaxonomyQuery(mrql.EntityResource), []any{50}), []string{"USING COVERING INDEX unique_resource_category_name"}},
		{"categories", explain(mrqlTaxonomyQuery(mrql.EntityGroup), []any{50}), []string{"USING COVERING INDEX unique_category_name"}},
		{"note types", explain(mrqlTaxonomyQuery(mrql.EntityNote), []any{50}), []string{"USING COVERING INDEX idx_note_types_name"}},
	}
	for _, entity := range []mrql.EntityType{mrql.EntityResource, mrql.EntityNote, mrql.EntityGroup} {
		// "SCAN r" without a sort is the primary key read backwards.
		tests = append(tests, struct {
			name string
			plan string
			want []string
		}{"sample " + entity.String(), query(all.sampleQuery(entity)), []string{"SCAN r"}})
		want := []string{"SEARCH r USING INTEGER PRIMARY KEY"}
		if entity != mrql.EntityGroup {
			want = append(want, "SEARCH x USING COVERING INDEX idx_"+mrqlEntityTables[entity]+"_owner_id")
		}
		tests = append(tests, struct {
			name string
			plan string
			want []string
		}{"confined sample " + entity.String(), query(confined.sampleQuery(entity)), want})
	}
	for _, tt := range tests {
		for _, want := range tt.want {
			if !strings.Contains(tt.plan, want) {
				t.Errorf("%s: no %q in\n%s", tt.name, want, tt.plan)
			}
		}
		if strings.Contains(tt.plan, "TEMP B-TREE") && tt.name != "confined groups" {
			t.Errorf("%s sorts:\n%s", tt.name, tt.plan)
		}
		if tt.name == "sample resource" {
			continue
		}
		for _, line := range strings.Split(tt.plan, "\n") {
			for _, table := range []string{"resources", "notes", "groups", "tags", "g", "p", "x"} {
				if strings.TrimSpace(line) == "SCAN "+table {
					t.Errorf("%s scans %s:\n%s", tt.name, table, tt.plan)
				}
			}
		}
	}
}

func TestMRQLCompletionMergesNamesAndStaticSuggestions(t *testing.T) {
	ctx := newMRQLCompletionSQLiteContext(t)
	w := newMRQLCompletionWorld(t, ctx)
	w.resource("dated", nil, "text/plain", `{"due":"Tuesday"}`)

	groups := []string{`"acme child" (in Acme Root)`, `"Acme Holding"`, `"Acme Root" (in Acme Holding)`}
	w.expect(ctx, `scope |`, append([]string{"=", "!=", "IN", "NOT IN"}, groups...)...)
	w.expect(ctx, `type = resource AND scope |`)
	w.expect(ctx, `type = resource AND scope = |`, groups...)
	w.expect(ctx, `type = resource AND meta.due = T|`, `"Tuesday" (from recent items)`, "TODAY() (the whole of today)", "TOMORROW() (the whole of tomorrow)",
		"THIS_WEEK() (Monday to Sunday of this week)", "THIS_MONTH() (this calendar month)", "THIS_YEAR() (this calendar year)")
	if got := w.at(ctx, `type = resource AND meta.flag = true|`); len(got) != 0 {
		t.Errorf("a finished word is offered again: %q", got)
	}

	filter := func(query string) []string {
		var out []string
		for _, s := range ctx.CompleteMRQLFilter(mrql.EntityResource, query, len(query)) {
			out = append(out, s.Value)
		}
		return out
	}
	for query, want := range map[string][]string{
		`scope `:             {"=", "!=", "IN", "NOT IN"},
		`scope = "acme ch`:   {`"acme child"`},
		`tags = "x" scope `:  nil, // a filter has no SCOPE clause
		`tags = "vacation"`:  {"AND", "OR"},
		`tags = "vacation" `: {"AND", "OR"},
		`groups.cat`:         {"groups.category"},
	} {
		if got := filter(query); !slices.Equal(got, want) {
			t.Errorf("filter %s: got %q, want %q", query, got, want)
		}
	}
}
