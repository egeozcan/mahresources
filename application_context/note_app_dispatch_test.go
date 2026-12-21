package application_context

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode"

	"github.com/jmoiron/sqlx"
	"github.com/spf13/afero"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm/logger"

	"mahresources/constants"
	"mahresources/models"
	"mahresources/models/query_models"
)

// ---- Fixtures ---------------------------------------------------------------

// newNoteAppWALContext is a per-test temp-file SQLite context with every table
// the dispatcher touches. Shared-cache memory databases answer SQLITE_LOCKED
// under parallel writers, which the race tests need.
//
// It opens through the server's driver (openProductionSQLiteFile), so a write
// transaction takes the writer lock at BEGIN. Under go-sqlite3's own deferred
// BEGIN, a transaction that reads before it writes fails with "database is
// locked" (SQLITE_BUSY_SNAPSHOT, which busy_timeout never waits out) whenever
// another connection commits in between: an entry create's note insert did,
// whenever a racing create's reservation committed under it (#251), a failure
// the server cannot have.
func newNoteAppWALContext(t *testing.T) *MahresourcesContext {
	t.Helper()
	db, _ := openProductionSQLiteFile(t)
	// GORM's default logger, as gorm.Open gives: a failed statement is printed,
	// which is what a CI log has to show when one of these tests fails.
	db.Logger = logger.Default
	require.NoError(t, db.AutoMigrate(
		&models.Query{}, &models.Resource{}, &models.Note{}, &models.Tag{}, &models.Group{},
		&models.Category{}, &models.NoteType{}, &models.TemplateRevision{}, &models.Preview{},
		&models.GroupRelation{}, &models.GroupRelationType{}, &models.ImageHash{},
		&models.LogEntry{}, &models.NoteBlock{}, &models.User{}, &models.Session{}, &models.ApiToken{},
		&models.ResourceCategory{},
	))
	migrateNoteAppTables(t, db)
	// The driver enforces foreign keys, and every Resource names a category (1 by
	// default), which a server always has. commitBeforeEveryWriteTo's competing
	// commit writes this row too.
	require.NoError(t, db.Create(&models.ResourceCategory{ID: 1, Name: "Default"}).Error)
	sqlDB, _ := db.DB()
	ctx := NewMahresourcesContext(afero.NewMemMapFs(), db, sqlx.NewDb(sqlDB, "sqlite3"),
		&MahresourcesConfig{DbType: constants.DbTypeSqlite})
	cleanupMahresourcesTestContext(t, ctx)
	return ctx
}

func naIntPtr(n int) *int { return &n }

// naForm is a collection grant exercising every field kind.
func naForm(group uint) AppGrant {
	return AppGrant{Name: "rsvp", Kind: AppKindCollection, Label: "RSVP", Collection: &AppCollectionConfig{
		GroupID: group, TitleField: "name",
		Permissions: []string{AppPermList, AppPermCreate, AppPermUpdate, AppPermDelete},
		ListScope:   AppScopeOwn, EditScope: AppScopeOwn, MaxEntries: 5,
		Fields: []AppField{
			{Name: "name", Type: AppFieldString, Required: true, MaxLength: naIntPtr(100)},
			{Name: "note", Type: AppFieldText, Searchable: true, MaxLength: naIntPtr(500)},
			{Name: "secret", Type: AppFieldString, Private: true, MaxLength: naIntPtr(100)},
			{Name: "going", Type: AppFieldBoolean},
			{Name: "diet", Type: AppFieldEnum, Options: []string{"none", "veg"}},
		},
	}}
}

func naQuery(name, mrql string, scopeGroup uint, fields []string, params ...AppQueryParam) AppGrant {
	return AppGrant{Name: name, Kind: AppKindQuery, Label: name, Query: &AppQueryConfig{
		MRQL: mrql, Params: params, Fields: fields, ScopeGroupID: scopeGroup, Limit: 50, Total: true,
	}}
}

type naFixture struct {
	t     *testing.T
	ctx   *MahresourcesContext
	note  *models.Note
	block models.NoteBlock
	token string
	ip    atomic.Uint64
}

// newNAFixture builds a shared note with one app block, publishes it, stores the
// grants and enables them as approved for the published hash.
func newNAFixture(t *testing.T, ctx *MahresourcesContext, grants ...AppGrant) *naFixture {
	t.Helper()
	note, err := createTestNote(ctx, "app note")
	require.NoError(t, err)
	content := `{"title":"Form","html":"<p>x</p>"}`
	f := &naFixture{t: t, ctx: ctx, note: note}
	f.block = models.NoteBlock{NoteID: note.ID, Type: "app", Position: "n", Content: []byte(content)}
	require.NoError(t, ctx.db.Create(&f.block).Error)
	f.token, err = ctx.ShareNote(note.ID)
	require.NoError(t, err)
	require.NoError(t, UpsertNoteAppPublished(ctx.db, f.block.ID, "h1", json.RawMessage(content), nil))
	f.setGrants(grants...)
	return f
}

func (f *naFixture) setGrants(grants ...AppGrant) {
	f.t.Helper()
	require.NoError(f.t, ReplaceNoteAppGrants(f.ctx.db, f.block.ID, grants))
	require.NoError(f.t, f.ctx.db.Model(&models.NoteAppGrant{}).Where("block_id = ?", f.block.ID).
		Updates(map[string]any{"state": models.NoteAppGrantEnabled, "approved_content_hash": "h1"}).Error)
}

func (f *naFixture) grantRow(name string) models.NoteAppGrant {
	var g models.NoteAppGrant
	require.NoError(f.t, f.ctx.db.Where("block_id = ? AND name = ?", f.block.ID, name).First(&g).Error)
	return g
}

func (f *naFixture) setState(name, state string) {
	f.t.Helper()
	require.NoError(f.t, f.ctx.db.Model(&models.NoteAppGrant{}).Where("block_id = ? AND name = ?", f.block.ID, name).
		Update("state", state).Error)
}

func naVisitor(name string) string { return HashNoteAppVisitorValue("visitor-" + name) }

func (f *naFixture) input(grant, op, visitor string, args any) NoteAppCallInput {
	b := []byte(`{}`)
	switch a := args.(type) {
	case nil:
	case string:
		b = []byte(a)
	default:
		var err error
		b, err = json.Marshal(a)
		require.NoError(f.t, err)
	}
	in := NoteAppCallInput{
		NoteID: f.note.ID, BlockID: f.block.ID, Mode: NoteAppModePublished, ShareToken: f.token,
		Grant: grant, Op: op, Args: b,
		// A distinct address per call keeps the per-address budget out of the way.
		ClientIP: fmt.Sprintf("10.0.%d.%d", f.ip.Add(1)/250, f.ip.Load()%250),
	}
	if visitor != "" {
		in.VisitorHash = naVisitor(visitor)
		in.VisitorKnown = true
	}
	return in
}

func (f *naFixture) call(grant, op, visitor string, args any) (map[string]any, *NoteAppError) {
	f.t.Helper()
	res, e := f.ctx.DispatchNoteAppCall(context.TODO(), f.input(grant, op, visitor, args))
	return res.Body, e
}

func (f *naFixture) mustCall(grant, op, visitor string, args any) map[string]any {
	f.t.Helper()
	body, e := f.call(grant, op, visitor, args)
	require.Nil(f.t, e, "%s %s", grant, op)
	return body
}

func (f *naFixture) create(visitor string, fields map[string]any) (string, *NoteAppError) {
	f.t.Helper()
	body, e := f.call("rsvp", "create", visitor, map[string]any{"fields": fields})
	if e != nil {
		return "", e
	}
	return body["entry"].(map[string]any)["id"].(string), nil
}

func (f *naFixture) entryCount() int64 {
	var n int64
	require.NoError(f.t, f.ctx.db.Model(&models.AppEntry{}).Count(&n).Error)
	return n
}

func (f *naFixture) noteCount() int64 {
	var n int64
	require.NoError(f.t, f.ctx.db.Model(&models.Note{}).Count(&n).Error)
	return n
}

func requireNACode(t *testing.T, e *NoteAppError, code string) {
	t.Helper()
	require.NotNil(t, e, "expected %s", code)
	require.Equal(t, code, e.Code, e.Error())
}

func naEntries(body map[string]any) []map[string]any {
	var out []map[string]any
	for _, e := range body["entries"].([]any) {
		out = append(out, e.(map[string]any))
	}
	return out
}

func naGroup(t *testing.T, ctx *MahresourcesContext, name string, owner *uint) *models.Group {
	t.Helper()
	g := &models.Group{Name: name, OwnerId: owner}
	require.NoError(t, ctx.db.Create(g).Error)
	return g
}

// ---- Shared bodies (SQLite here, Postgres in note_app_dispatch_pg_test.go) ---

type naNewCtx func(t *testing.T) *MahresourcesContext

func runNoteAppEntryLifecycle(t *testing.T, newCtx naNewCtx) {
	ctx := newCtx(t)
	group := naGroup(t, ctx, "rsvps", nil)
	f := newNAFixture(t, ctx, naForm(group.ID))

	id, e := f.create("a", map[string]any{"name": "Ann", "note": "hello", "secret": "s3", "going": true, "diet": "veg"})
	require.Nil(t, e)

	// The entry note lives in the grant's group and has an entry row.
	require.Equal(t, int64(1), f.entryCount())
	var entryNote models.Note
	require.NoError(t, ctx.db.Where("owner_id = ?", group.ID).First(&entryNote).Error)
	require.Equal(t, "Ann", entryNote.Name)

	// Own-scope list: the creator sees it as theirs, never the private field.
	list := naEntries(f.mustCall("rsvp", "list", "a", nil))
	require.Len(t, list, 1)
	require.Equal(t, true, list[0]["mine"])
	fields := list[0]["fields"].(map[string]any)
	require.Equal(t, "Ann", fields["name"])
	require.NotContains(t, fields, "secret")

	// Another visitor lists nothing and cannot touch it.
	require.Empty(t, naEntries(f.mustCall("rsvp", "list", "b", nil)))
	_, e = f.call("rsvp", "update", "b", map[string]any{"id": id, "fields": map[string]any{"name": "Eve"}})
	requireNACode(t, e, NoteAppNotFound)
	_, e = f.call("rsvp", "delete", "b", map[string]any{"id": id})
	requireNACode(t, e, NoteAppNotFound)
	// A visitor with no cookie at all can neither list nor edit.
	_, e = f.call("rsvp", "update", "", map[string]any{"id": id, "fields": map[string]any{"name": "Eve"}})
	requireNACode(t, e, NoteAppNotFound)
	require.Empty(t, naEntries(f.mustCall("rsvp", "list", "", nil)))

	// An id with no app_entries row is the same not_found.
	_, e = f.call("rsvp", "update", "a", map[string]any{"id": "nope", "fields": map[string]any{"name": "x"}})
	requireNACode(t, e, NoteAppNotFound)
	_, e = f.call("rsvp", "delete", "a", map[string]any{"id": fmt.Sprint(entryNote.ID)})
	requireNACode(t, e, NoteAppNotFound)

	// The creator updates one field; the others stay (top-level merge).
	f.mustCall("rsvp", "update", "a", map[string]any{"id": id, "fields": map[string]any{"going": false}})
	list = naEntries(f.mustCall("rsvp", "list", "a", nil))
	require.Equal(t, "Ann", list[0]["fields"].(map[string]any)["name"])
	require.Equal(t, false, list[0]["fields"].(map[string]any)["going"])
	// The private value survived the merge on the stored note.
	var stored models.Note
	require.NoError(t, ctx.db.First(&stored, entryNote.ID).Error)
	require.Contains(t, string(stored.Meta), `"secret"`)

	// Delete removes the note and the row.
	f.mustCall("rsvp", "delete", "a", map[string]any{"id": id})
	require.Equal(t, int64(0), f.entryCount())
	var gone int64
	require.NoError(t, ctx.db.Model(&models.Note{}).Where("id = ?", entryNote.ID).Count(&gone).Error)
	require.Zero(t, gone)
}

func runNoteAppValidationRefusals(t *testing.T, newCtx naNewCtx) {
	ctx := newCtx(t)
	group := naGroup(t, ctx, "rsvps", nil)
	f := newNAFixture(t, ctx, naForm(group.ID))

	bad := map[string]map[string]any{
		"undeclared field":     {"name": "A", "extra": "x"},
		"case-folded key":      {"Name": "A"},
		"unicode-folded key":   {"namе": "A"}, // Cyrillic e
		"missing required":     {"note": "x"},
		"wrong type":           {"name": 5},
		"enum outside options": {"name": "A", "diet": "meat"},
		"control character":    {"name": "A\u0007"},
		"bidi override":        {"name": "A\u202eB"},
		"too long":             {"name": strings.Repeat("x", 101)},
	}
	for name, fields := range bad {
		_, e := f.create("a", fields)
		require.NotNil(t, e, name)
		require.Equal(t, NoteAppInvalid, e.Code, name)
	}
	require.Zero(t, f.entryCount())

	// Unknown top-level argument keys, duplicate keys and non-objects are refused.
	for _, args := range []string{`{"fields":{"name":"A"},"x":1}`, `{"fields":{"name":"A","name":"B"}}`, `[]`, `null`, `{"fields":[]}`} {
		_, e := f.call("rsvp", "create", "a", args)
		require.NotNil(t, e, args)
		require.Equal(t, NoteAppInvalid, e.Code, args)
	}
	require.Zero(t, f.entryCount())
	// A private field can be written but never read back through list.
	id, e := f.create("a", map[string]any{"name": "A", "secret": "s"})
	require.Nil(t, e)
	require.NotEmpty(t, id)
	// Filtering on a private or undeclared field is refused.
	_, e = f.call("rsvp", "list", "a", map[string]any{"where": map[string]any{"secret": "s"}})
	requireNACode(t, e, NoteAppInvalid)
	_, e = f.call("rsvp", "list", "a", map[string]any{"where": map[string]any{"ghost": "s"}})
	requireNACode(t, e, NoteAppInvalid)
	// Filtering on a declared enum and boolean works and narrows the list.
	f.mustCall("rsvp", "update", "a", map[string]any{"id": id, "fields": map[string]any{"diet": "veg", "going": true}})
	_, e = f.create("a", map[string]any{"name": "B", "diet": "none"})
	require.Nil(t, e)
	require.Len(t, naEntries(f.mustCall("rsvp", "list", "a", map[string]any{"where": map[string]any{"diet": "veg"}})), 1)
	require.Len(t, naEntries(f.mustCall("rsvp", "list", "a", map[string]any{"where": map[string]any{"going": true}})), 1)
	require.Len(t, naEntries(f.mustCall("rsvp", "list", "a", nil)), 2)
}

func runNoteAppGates(t *testing.T, newCtx naNewCtx) {
	ctx := newCtx(t)
	group := naGroup(t, ctx, "rsvps", nil)
	f := newNAFixture(t, ctx, naForm(group.ID))
	_, e := f.create("a", map[string]any{"name": "A"})
	require.Nil(t, e)

	// Wrong, empty and rotated tokens are not_found.
	in := f.input("rsvp", "list", "a", nil)
	in.ShareToken = "wrong"
	_, e = ctx.DispatchNoteAppCall(context.TODO(), in)
	requireNACode(t, e, NoteAppNotFound)
	in.ShareToken = ""
	_, e = ctx.DispatchNoteAppCall(context.TODO(), in)
	requireNACode(t, e, NoteAppNotFound)
	// A block id from another note does not resolve.
	in = f.input("rsvp", "list", "a", nil)
	in.BlockID = f.block.ID + 999
	_, e = ctx.DispatchNoteAppCall(context.TODO(), in)
	requireNACode(t, e, NoteAppNotFound)

	// Unknown grant, unknown op, unknown mode.
	_, e = f.call("ghost", "list", "a", nil)
	requireNACode(t, e, NoteAppForbidden)
	_, e = f.call("rsvp", "explode", "a", nil)
	requireNACode(t, e, NoteAppInvalid)
	in = f.input("rsvp", "list", "a", nil)
	in.Mode = "weird"
	_, e = ctx.DispatchNoteAppCall(context.TODO(), in)
	requireNACode(t, e, NoteAppInvalid)
	// A query op against a collection grant is refused.
	_, e = f.call("rsvp", "query", "a", nil)
	requireNACode(t, e, NoteAppForbidden)

	// Pending and disabled grants do not serve, and are absent from info.
	for _, st := range []string{models.NoteAppGrantPending, models.NoteAppGrantDisabled} {
		f.setState("rsvp", st)
		_, e = f.call("rsvp", "list", "a", nil)
		requireNACode(t, e, NoteAppForbidden)
		_, e = f.create("a", map[string]any{"name": "B"})
		requireNACode(t, e, NoteAppForbidden)
		require.Empty(t, f.mustCall("rsvp", "info", "a", nil)["grants"])
	}
	f.setState("rsvp", models.NoteAppGrantEnabled)
	require.Len(t, f.mustCall("rsvp", "info", "a", nil)["grants"], 1)

	// A grant approved for other code does not serve.
	require.NoError(t, ctx.db.Model(&models.NoteAppGrant{}).Where("block_id = ?", f.block.ID).Update("approved_content_hash", "old").Error)
	_, e = f.call("rsvp", "list", "a", nil)
	requireNACode(t, e, NoteAppForbidden)
	require.NoError(t, ctx.db.Model(&models.NoteAppGrant{}).Where("block_id = ?", f.block.ID).Update("approved_content_hash", "h1").Error)

	// Paused.
	require.NoError(t, SetNoteAppPaused(ctx.db, f.block.ID, true, nil))
	_, e = f.call("rsvp", "list", "a", nil)
	requireNACode(t, e, NoteAppForbidden)
	_, e = f.create("a", map[string]any{"name": "B"})
	requireNACode(t, e, NoteAppForbidden)
	require.NoError(t, SetNoteAppPaused(ctx.db, f.block.ID, false, nil))
	f.mustCall("rsvp", "list", "a", nil)

	// Unshared: the old token is dead.
	require.NoError(t, ctx.UnshareNote(f.note.ID))
	_, e = f.call("rsvp", "list", "a", nil)
	requireNACode(t, e, NoteAppNotFound)
	_, e = f.create("a", map[string]any{"name": "B"})
	requireNACode(t, e, NoteAppNotFound)
	old := f.token
	var err error
	f.token, err = ctx.ShareNote(f.note.ID)
	require.NoError(t, err)
	require.NotEqual(t, old, f.token)
	in = f.input("rsvp", "list", "a", nil)
	in.ShareToken = old
	_, e = ctx.DispatchNoteAppCall(context.TODO(), in)
	requireNACode(t, e, NoteAppNotFound)
	// Unsharing reset the approval: sharing again exposes nothing until a person
	// approves again.
	require.Equal(t, models.NoteAppGrantPending, f.grantRow("rsvp").State)
	_, e = f.call("rsvp", "list", "a", nil)
	requireNACode(t, e, NoteAppForbidden)
	f.setState("rsvp", models.NoteAppGrantEnabled)
	f.mustCall("rsvp", "list", "a", nil)

	// The target group is gone: unavailable, and nothing is created.
	require.NoError(t, ctx.db.Delete(&models.Group{}, group.ID).Error)
	_, e = f.create("a", map[string]any{"name": "B"})
	requireNACode(t, e, NoteAppUnavailable)
}

func runNoteAppAuthPrincipal(t *testing.T, newCtx naNewCtx) {
	ctx := newCtx(t)
	ctx.Config.AuthEnabled = true
	group := naGroup(t, ctx, "rsvps", nil)
	f := newNAFixture(t, ctx, naForm(group.ID))
	admin := accountPrincipal(t, ctx, "admin", models.RoleAdmin, nil)
	setSharer := func(id *uint) {
		require.NoError(t, ctx.db.Model(&models.Note{}).Where("id = ?", f.note.ID).Update("share_created_by_user_id", id).Error)
	}
	approve := func(by *uint) {
		require.NoError(t, ctx.db.Model(&models.NoteAppGrant{}).Where("block_id = ?", f.block.ID).Update("approved_by_user_id", by).Error)
	}

	// A legacy share (no recorded sharer) is unavailable with auth on.
	setSharer(nil)
	_, e := f.call("rsvp", "list", "a", nil)
	requireNACode(t, e, NoteAppUnavailable)

	// A sharer whose approval was made by someone else (or by auth off).
	setSharer(&admin.UserID)
	_, e = f.call("rsvp", "list", "a", nil)
	requireNACode(t, e, NoteAppForbidden)
	approve(nil)
	_, e = f.call("rsvp", "list", "a", nil)
	requireNACode(t, e, NoteAppForbidden)
	other := accountPrincipal(t, ctx, "other", models.RoleAdmin, nil)
	approve(&other.UserID)
	_, e = f.call("rsvp", "list", "a", nil)
	requireNACode(t, e, NoteAppForbidden)

	// Approver equals sharer: serves.
	approve(&admin.UserID)
	_, e = f.create("a", map[string]any{"name": "A"})
	require.Nil(t, e)
	f.mustCall("rsvp", "list", "a", nil)

	// A disabled sharer is unavailable; a deleted one too.
	require.NoError(t, ctx.db.Model(&models.User{}).Where("id = ?", admin.UserID).Update("disabled", true).Error)
	_, e = f.call("rsvp", "list", "a", nil)
	requireNACode(t, e, NoteAppUnavailable)
	require.NoError(t, ctx.db.Model(&models.User{}).Where("id = ?", admin.UserID).Update("disabled", false).Error)
	f.mustCall("rsvp", "list", "a", nil)

	// A guest sharer can read but not write.
	guest := accountPrincipal(t, ctx, "guest", models.RoleGuest, &group.ID)
	setSharer(&guest.UserID)
	approve(&guest.UserID)
	f.mustCall("rsvp", "list", "a", nil)
	_, e = f.create("a", map[string]any{"name": "B"})
	requireNACode(t, e, NoteAppUnavailable)

	// A sharer replaced after approval: the old approval no longer serves.
	setSharer(&admin.UserID)
	_, e = f.call("rsvp", "list", "a", nil)
	requireNACode(t, e, NoteAppForbidden)

	// Deleted sharer account.
	require.NoError(t, ctx.db.Delete(&models.User{}, admin.UserID).Error)
	_, e = f.call("rsvp", "list", "a", nil)
	requireNACode(t, e, NoteAppUnavailable)
}

func runNoteAppMaxEntriesRace(t *testing.T, newCtx naNewCtx) {
	ctx := newCtx(t)
	group := naGroup(t, ctx, "rsvps", nil)
	g := naForm(group.ID)
	g.Collection.MaxEntries = 3
	f := newNAFixture(t, ctx, g)
	for i := 0; i < 2; i++ {
		_, e := f.create(fmt.Sprintf("seed%d", i), map[string]any{"name": "s"})
		require.Nil(t, e)
	}

	const n = 8
	var wg sync.WaitGroup
	var ok, full atomic.Int32
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, e := f.create(fmt.Sprintf("racer%d", i), map[string]any{"name": "r"})
			switch {
			case e == nil:
				ok.Add(1)
			case e.Code == NoteAppLimitReached:
				full.Add(1)
			default:
				t.Errorf("racer %d: %v", i, e)
			}
		}(i)
	}
	close(start)
	wg.Wait()
	require.Equal(t, int32(1), ok.Load(), "exactly one create wins the last slot")
	require.Equal(t, int32(n-1), full.Load())
	require.Equal(t, int64(3), f.entryCount())
	// Entry notes match the rows: nothing leaked past the cap.
	var notes int64
	require.NoError(t, ctx.db.Model(&models.Note{}).Where("owner_id = ?", group.ID).Count(&notes).Error)
	require.Equal(t, int64(3), notes)

	// Lowering the cap below the live count refuses further creates.
	require.NoError(t, ctx.db.Model(&models.NoteAppGrant{}).Where("block_id = ?", f.block.ID).
		Update("config", mustJSON(t, func() any { c := *g.Collection; c.MaxEntries = 2; return c }())).Error)
	_, e := f.create("late", map[string]any{"name": "l"})
	requireNACode(t, e, NoteAppLimitReached)
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	require.NoError(t, err)
	return b
}

func runNoteAppParallelUpdates(t *testing.T, newCtx naNewCtx) {
	ctx := newCtx(t)
	group := naGroup(t, ctx, "rsvps", nil)
	g := naForm(group.ID)
	g.Collection.Fields = []AppField{{Name: "name", Type: AppFieldString, Required: true}}
	for i := 0; i < 8; i++ {
		g.Collection.Fields = append(g.Collection.Fields, AppField{Name: fmt.Sprintf("f%d", i), Type: AppFieldString})
	}
	f := newNAFixture(t, ctx, g)
	id, e := f.create("a", map[string]any{"name": "n"})
	require.Nil(t, e)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, e := f.call("rsvp", "update", "a", map[string]any{"id": id, "fields": map[string]any{fmt.Sprintf("f%d", i): "v"}})
			if e != nil {
				t.Errorf("update %d: %v", i, e)
			}
		}(i)
	}
	wg.Wait()
	fields := naEntries(f.mustCall("rsvp", "list", "a", nil))[0]["fields"].(map[string]any)
	for i := 0; i < 8; i++ {
		require.Equal(t, "v", fields[fmt.Sprintf("f%d", i)], "update %d was lost", i)
	}
}

func runNoteAppAllScope(t *testing.T, newCtx naNewCtx) {
	ctx := newCtx(t)
	group := naGroup(t, ctx, "rsvps", nil)
	g := naForm(group.ID)
	g.Collection.ListScope = AppScopeAll
	f := newNAFixture(t, ctx, g)
	id, e := f.create("a", map[string]any{"name": "A", "secret": "hidden"})
	require.Nil(t, e)
	// Everyone sees the entry; only its creator is told it is theirs, and the
	// private value is never in the view.
	for _, v := range []string{"a", "b", ""} {
		list := naEntries(f.mustCall("rsvp", "list", v, nil))
		require.Len(t, list, 1, v)
		require.Equal(t, v == "a", list[0]["mine"], v)
		require.NotContains(t, list[0]["fields"], "secret")
	}
	// List scope all does not widen edits.
	_, e = f.call("rsvp", "update", "b", map[string]any{"id": id, "fields": map[string]any{"name": "x"}})
	requireNACode(t, e, NoteAppNotFound)
}

func runNoteAppPausedMidCreate(t *testing.T, newCtx naNewCtx) {
	ctx := newCtx(t)
	group := naGroup(t, ctx, "rsvps", nil)
	f := newNAFixture(t, ctx, naForm(group.ID))

	revokeAt := func(point string, revoke func()) {
		var once sync.Once
		noteAppTestHook = func(p string) {
			if p == point {
				once.Do(revoke)
			}
		}
		t.Cleanup(func() { noteAppTestHook = nil })
	}
	// Unshare lands after the note was created: the create is refused and the
	// note and reservation are cleaned up.
	revokeAt("create:created", func() { require.NoError(t, ctx.UnshareNote(f.note.ID)) })
	before := f.noteCount()
	_, e := f.create("a", map[string]any{"name": "A"})
	requireNACode(t, e, NoteAppNotFound)
	noteAppTestHook = nil
	require.Equal(t, before, f.noteCount(), "the entry note was deleted again")
	require.Zero(t, f.entryCount(), "no reservation or entry is left")

	// Disabling the grant while the reservation is held does the same.
	var err error
	f.token, err = ctx.ShareNote(f.note.ID)
	require.NoError(t, err)
	revokeAt("create:reserved", func() { f.setState("rsvp", models.NoteAppGrantDisabled) })
	_, e = f.create("a", map[string]any{"name": "A"})
	require.NotNil(t, e)
	noteAppTestHook = nil
	require.Zero(t, f.entryCount())
	require.Equal(t, before, f.noteCount())

	// A revoke between the read and the write of an update refuses it.
	f.setState("rsvp", models.NoteAppGrantEnabled)
	id, e := f.create("a", map[string]any{"name": "A"})
	require.Nil(t, e)
	revokeAt("update:before-write", func() { require.NoError(t, SetNoteAppPaused(ctx.db, f.block.ID, true, nil)) })
	_, e = f.call("rsvp", "update", "a", map[string]any{"id": id, "fields": map[string]any{"name": "B"}})
	requireNACode(t, e, NoteAppForbidden)
	noteAppTestHook = nil
	require.NoError(t, SetNoteAppPaused(ctx.db, f.block.ID, false, nil))
	require.Equal(t, "A", naEntries(f.mustCall("rsvp", "list", "a", nil))[0]["fields"].(map[string]any)["name"])

	// A panic in the hook is not a crash; the call ends as an error.
	noteAppTestHook = func(p string) {
		if p == "create:reserved" {
			panic("boom")
		}
	}
	t.Cleanup(func() { noteAppTestHook = nil })
	count := f.entryCount()
	require.NotPanics(t, func() {
		_, e = f.create("a", map[string]any{"name": "P"})
	})
	noteAppTestHook = nil
	requireNACode(t, e, NoteAppUnavailable)
	require.Equal(t, count, f.entryCount(), "the reservation was released")
}

func runNoteAppDeleteCleanup(t *testing.T, newCtx naNewCtx) {
	ctx := newCtx(t)
	group := naGroup(t, ctx, "rsvps", nil)
	g := naForm(group.ID)
	g.Collection.MaxEntries = 2
	f := newNAFixture(t, ctx, g)
	_, e := f.create("a", map[string]any{"name": "A"})
	require.Nil(t, e)
	_, e = f.create("b", map[string]any{"name": "B"})
	require.Nil(t, e)
	_, e = f.create("c", map[string]any{"name": "C"})
	requireNACode(t, e, NoteAppLimitReached)

	var ids []uint
	require.NoError(t, ctx.db.Model(&models.Note{}).Where("owner_id = ?", group.ID).Order("id").Pluck("id", &ids).Error)
	require.Len(t, ids, 2)

	// Deleting an entry note through the plain note path frees its slot and
	// removes its row.
	require.NoError(t, ctx.DeleteNote(ids[0]))
	require.Equal(t, int64(1), f.entryCount())
	_, e = f.create("c", map[string]any{"name": "C"})
	require.Nil(t, e)
	// And through the bulk path.
	require.NoError(t, ctx.db.Model(&models.Note{}).Where("owner_id = ?", group.ID).Order("id").Pluck("id", &ids).Error)
	require.NoError(t, ctx.BulkDeleteNotes(&query_models.BulkQuery{ID: ids}))
	require.Zero(t, f.entryCount())

	// Deleting the app block removes its grants, published row and entries.
	_, e = f.create("d", map[string]any{"name": "D"})
	require.Nil(t, e)
	require.NoError(t, ctx.DeleteBlock(f.block.ID))
	for _, m := range []any{&models.NoteAppGrant{}, &models.NoteAppPublished{}, &models.AppEntry{}} {
		var c int64
		require.NoError(t, ctx.db.Model(m).Count(&c).Error)
		require.Zero(t, c, "%T", m)
	}

	// Deleting the app note does the same for a second block.
	f2 := newNAFixture(t, ctx, naForm(group.ID))
	_, e = f2.create("a", map[string]any{"name": "A"})
	require.Nil(t, e)
	require.NoError(t, ctx.DeleteNote(f2.note.ID))
	for _, m := range []any{&models.NoteAppGrant{}, &models.NoteAppPublished{}, &models.AppEntry{}} {
		var c int64
		require.NoError(t, ctx.db.Model(m).Count(&c).Error)
		require.Zero(t, c, "%T", m)
	}
}

func runNoteAppQueries(t *testing.T, newCtx naNewCtx) {
	ctx := newCtx(t)
	inside := naGroup(t, ctx, "inside", nil)
	outside := naGroup(t, ctx, "outside", nil)
	mk := func(name, desc string, owner uint) {
		_, err := ctx.CreateOrUpdateNote(&query_models.NoteEditor{NoteCreator: query_models.NoteCreator{Name: name, Description: desc, OwnerId: owner}})
		require.NoError(t, err)
	}
	mk("alpha one", "d1", inside.ID)
	mk("alpha two", "d2", inside.ID)
	mk("beta", "d3", inside.ID)
	mk("alpha leaked", "d4", outside.ID)
	mk("100% sure", "d5", inside.ID)

	param := AppQueryParam{Name: "q", Type: "string", MaxLength: naIntPtr(50), Default: ""}
	g := naQuery("search", `type = note AND name ~ $q`, inside.ID, []string{"id", "name"}, param)
	f := newNAFixture(t, ctx, naForm(inside.ID), g)

	rows := func(args any) []any {
		body := f.mustCall("search", "query", "a", args)
		return body["rows"].([]any)
	}
	names := func(rs []any) []string {
		var out []string
		for _, r := range rs {
			out = append(out, r.(map[string]any)["name"].(string))
		}
		return out
	}
	require.ElementsMatch(t, []string{"alpha one", "alpha two"}, names(rows(map[string]any{"params": map[string]any{"q": "alpha"}})))

	// The scope group confines the query whatever the text asks for: the
	// outside note never appears, and widened queries go nowhere.
	for _, probe := range []string{
		`alpha" OR name ~ "leaked`, `alpha OR 1=1`, `*`, `alpha) OR (type = group`,
		`\" OR name ~ \"`, `$q`, `alpha" AND owner.name = "outside`,
	} {
		got := names(rows(map[string]any{"params": map[string]any{"q": probe}}))
		require.NotContains(t, got, "alpha leaked", probe)
	}
	// A number-looking string stays a string.
	require.NotContains(t, names(rows(map[string]any{"params": map[string]any{"q": "5"}})), "alpha leaked")

	// A literal percent is matched as text, not as a wildcard.
	require.Equal(t, []string{"100% sure"}, names(rows(map[string]any{"params": map[string]any{"q": "100%"}})))
	require.NotContains(t, names(rows(map[string]any{"params": map[string]any{"q": "%"}})), "alpha one")

	// Undeclared params, unknown arg keys, wrong types and bad pages are invalid.
	for _, args := range []string{
		`{"params":{"zzz":"x"}}`, `{"params":{"q":5}}`, `{"params":{"q":"a"},"extra":1}`,
		`{"params":[]}`, `{"page":0}`, `{"page":9999}`, `{"params":{"q":"a\u0007"}}`,
	} {
		_, e := f.call("search", "query", "a", args)
		require.NotNil(t, e, args)
		require.Equal(t, NoteAppInvalid, e.Code, args)
	}

	// total counts the reachable rows.
	body := f.mustCall("search", "query", "a", map[string]any{"params": map[string]any{"q": "alpha"}})
	require.EqualValues(t, 2, body["total"])
}

func runNoteAppScopedSharer(t *testing.T, newCtx naNewCtx) {
	ctx := newCtx(t)
	ctx.Config.AuthEnabled = true
	root := naGroup(t, ctx, "root", nil)
	sub := naGroup(t, ctx, "sub", &root.ID)
	elsewhere := naGroup(t, ctx, "elsewhere", nil)
	secretNote, err := ctx.CreateOrUpdateNote(&query_models.NoteEditor{NoteCreator: query_models.NoteCreator{Name: "classified", OwnerId: elsewhere.ID}})
	require.NoError(t, err)
	_, err = ctx.CreateOrUpdateNote(&query_models.NoteEditor{NoteCreator: query_models.NoteCreator{Name: "ordinary", OwnerId: sub.ID}})
	require.NoError(t, err)

	sharer := accountPrincipal(t, ctx, "scoped", models.RoleUser, &root.ID)
	// No stored editor account is ever confined (auth.FromUser drops the scope),
	// so the account is a confined user, and the principal gets an editor's
	// capabilities: the scope guard, not the role gate, must be what refuses.
	sharer.Role = models.RoleEditor
	// The app note itself lives inside the sharer's subtree.
	f := newNAFixture(t, ctx, naForm(sub.ID),
		naQuery("all", `type = note`, sub.ID, []string{"id", "name"}),
		naQuery("byid", fmt.Sprintf(`type = note OR id = %d`, secretNote.ID), sub.ID, []string{"id", "name"}),
		naQuery("owner", `type = note AND owner.name = "elsewhere"`, sub.ID, []string{"id", "name"}),
		naQuery("anc", `type = group AND ancestors.name = "root"`, sub.ID, []string{"id", "name"}),
		naQuery("grp", `type = group`, sub.ID, []string{"id", "name"}),
	)
	require.NoError(t, ctx.db.Model(&models.Note{}).Where("id = ?", f.note.ID).
		Updates(map[string]any{"share_created_by_user_id": sharer.UserID, "owner_id": sub.ID}).Error)
	require.NoError(t, ctx.db.Model(&models.NoteAppGrant{}).Where("block_id = ?", f.block.ID).Update("approved_by_user_id", sharer.UserID).Error)

	for _, name := range []string{"all", "byid", "owner", "anc", "grp"} {
		body, e := f.call(name, "query", "a", nil)
		if e != nil {
			continue // refused is as safe as filtered
		}
		for _, r := range body["rows"].([]any) {
			n := r.(map[string]any)["name"]
			require.NotEqual(t, "classified", n, name)
			require.NotEqual(t, "elsewhere", n, name)
		}
	}

	// A query grant that reads everything is refused while the sharer is confined.
	f.setGrants(naForm(sub.ID), AppGrant{Name: "everything", Kind: AppKindQuery, Label: "e",
		Query: &AppQueryConfig{MRQL: `type = note`, Fields: []string{"name"}, Scope: AppScopeEverything, Limit: 10}})
	require.NoError(t, ctx.db.Model(&models.NoteAppGrant{}).Where("block_id = ?", f.block.ID).Update("approved_by_user_id", sharer.UserID).Error)
	_, e := f.call("everything", "query", "a", nil)
	requireNACode(t, e, NoteAppUnavailable)

	// The scoped sharer's reserve and create stay inside the subtree.
	_, e = f.create("a", map[string]any{"name": "mine"})
	require.Nil(t, e)
	var inSub int64
	require.NoError(t, ctx.db.Model(&models.Note{}).Where("owner_id = ? AND name = ?", sub.ID, "mine").Count(&inSub).Error)
	require.Equal(t, int64(1), inSub)

	// A grant whose group is outside the sharer's subtree is unavailable.
	f.setGrants(naForm(elsewhere.ID))
	require.NoError(t, ctx.db.Model(&models.NoteAppGrant{}).Where("block_id = ?", f.block.ID).Update("approved_by_user_id", sharer.UserID).Error)
	_, e = f.create("a", map[string]any{"name": "nope"})
	requireNACode(t, e, NoteAppUnavailable)
	_, e = f.call("rsvp", "list", "a", nil)
	requireNACode(t, e, NoteAppUnavailable)
}

func runNoteAppPrivateFieldAfterMove(t *testing.T, newCtx naNewCtx) {
	ctx := newCtx(t)
	root := naGroup(t, ctx, "root", nil)
	home := naGroup(t, ctx, "home", &root.ID)
	moved := naGroup(t, ctx, "moved", &root.ID)
	// A query that projects meta.secret over the whole tree the entries live in.
	f := newNAFixture(t, ctx, naForm(home.ID),
		naQuery("peek", `type = note`, root.ID, []string{"name", "meta.secret", "meta.going"}))
	_, e := f.create("a", map[string]any{"name": "A", "secret": "hunter2", "going": true})
	require.Nil(t, e)

	find := func() map[string]any {
		body, e := f.call("peek", "query", "a", nil)
		require.Nil(t, e)
		for _, r := range body["rows"].([]any) {
			if r.(map[string]any)["name"] == "A" {
				return r.(map[string]any)
			}
		}
		return nil
	}
	row := find()
	require.NotNil(t, row)
	require.NotContains(t, row, "meta.secret")
	require.Equal(t, true, row["meta.going"])

	// Move the entry note to a sibling group inside the query's scope: the
	// secret must stay hidden, because the collection grant still declares it
	// private for notes in that subtree.
	require.NoError(t, ctx.db.Model(&models.Note{}).Where("owner_id = ?", home.ID).Update("owner_id", moved.ID).Error)
	row = find()
	require.NotNil(t, row)
	require.NotContains(t, row, "meta.secret")
}

func runNoteAppDraftMode(t *testing.T, newCtx naNewCtx) {
	ctx := newCtx(t)
	group := naGroup(t, ctx, "rsvps", nil)
	f := newNAFixture(t, ctx, naForm(group.ID))
	// A draft grant that is still pending has no stored approval.
	f.setState("rsvp", models.NoteAppGrantPending)
	notes, entries := f.noteCount(), f.entryCount()

	in := f.input("rsvp", "list", "", nil)
	in.Mode = NoteAppModeDraft
	res, e := ctx.DispatchNoteAppCall(context.TODO(), in)
	require.Nil(t, e)
	require.NotEmpty(t, res.Body["entries"], "draft mode answers with sample rows")

	in = f.input("rsvp", "create", "a", map[string]any{"fields": map[string]any{"name": "Draft"}})
	in.Mode = NoteAppModeDraft
	_, e = ctx.DispatchNoteAppCall(context.TODO(), in)
	require.Nil(t, e)
	// Writes are still validated for real.
	in = f.input("rsvp", "create", "a", map[string]any{"fields": map[string]any{"bogus": "x"}})
	in.Mode = NoteAppModeDraft
	_, e = ctx.DispatchNoteAppCall(context.TODO(), in)
	requireNACode(t, e, NoteAppInvalid)

	// Draft mode needs no share token and touches no entries or notes.
	require.Equal(t, notes, f.noteCount())
	require.Equal(t, entries, f.entryCount())
}

func runNoteAppSearchableDescription(t *testing.T, newCtx naNewCtx) {
	ctx := newCtx(t)
	group := naGroup(t, ctx, "rsvps", nil)
	f := newNAFixture(t, ctx, naForm(group.ID))
	hostile := "<script>alert(1)</script> [mrql query=\"x\"] {{ 7*7 }} {% if 1 %} @[mention:1] **bold** &#60; `tick` # head\n\nsecond"
	id, e := f.create("a", map[string]any{"name": "T", "note": hostile})
	require.Nil(t, e)
	var stored models.Note
	require.NoError(t, ctx.db.Where("owner_id = ?", group.ID).First(&stored).Error)
	bare := appEntityNumRE.ReplaceAllString(stored.Description, "")
	for _, c := range []string{"<", ">", "[", "]", "{", "}", "@", "*", "`", "#", "%", "&", "\\"} {
		require.NotContains(t, bare, c, "stored description must be inert")
	}
	// The visitor gets their exact text back.
	got := naEntries(f.mustCall("rsvp", "list", "a", nil))[0]["fields"].(map[string]any)["note"]
	require.Equal(t, hostile, got)

	// Updating a searchable field regenerates the description.
	f.mustCall("rsvp", "update", "a", map[string]any{"id": id, "fields": map[string]any{"note": "<b>two</b>"}})
	require.NoError(t, ctx.db.First(&stored, stored.ID).Error)
	require.NotContains(t, appEntityNumRE.ReplaceAllString(stored.Description, ""), "<")
	require.NotContains(t, stored.Description, "alert")
	require.Contains(t, stored.Description, "two")
}

// The owner deleting the entry note between the update's read and its write is
// the entry no longer existing: not_found, as for any other missing entry, not
// an unavailable error.
func runNoteAppUpdateRacingDelete(t *testing.T, newCtx naNewCtx) {
	ctx := newCtx(t)
	group := naGroup(t, ctx, "rsvps", nil)
	f := newNAFixture(t, ctx, naForm(group.ID))
	id, e := f.create("a", map[string]any{"name": "A"})
	require.Nil(t, e)
	var entry models.Note
	require.NoError(t, ctx.db.Where("owner_id = ?", group.ID).First(&entry).Error)

	var once sync.Once
	noteAppTestHook = func(p string) {
		if p == "update:before-write" {
			once.Do(func() { require.NoError(t, ctx.DeleteNote(entry.ID)) })
		}
	}
	t.Cleanup(func() { noteAppTestHook = nil })
	_, e = f.call("rsvp", "update", "a", map[string]any{"id": id, "fields": map[string]any{"name": "B"}})
	requireNACode(t, e, NoteAppNotFound)
}

// ---- SQLite entry points ----------------------------------------------------

func TestNoteAppDispatch_EntryLifecycle(t *testing.T) {
	runNoteAppEntryLifecycle(t, newNoteAppWALContext)
}
func TestNoteAppDispatch_ValidationRefusals(t *testing.T) {
	runNoteAppValidationRefusals(t, newNoteAppWALContext)
}
func TestNoteAppDispatch_Gates(t *testing.T) { runNoteAppGates(t, newNoteAppWALContext) }
func TestNoteAppDispatch_AuthPrincipal(t *testing.T) {
	runNoteAppAuthPrincipal(t, newNoteAppWALContext)
}
func TestNoteAppDispatch_MaxEntriesRace(t *testing.T) {
	runNoteAppMaxEntriesRace(t, newNoteAppWALContext)
}

// TestNoteAppDispatch_CreateSurvivesACommitBeforeItsNoteInsert pins the fixture
// MaxEntriesRace runs on (#251). A create's note transaction reads (the account,
// the owner group) before it inserts, and the racers' reservations commit in
// between; under a deferred BEGIN that made the insert fail at once with
// "database is locked" and the create answer "write failed". The commit is
// injected here instead of left to the scheduler: under IMMEDIATE it is refused,
// because the create already holds the writer lock, and the create succeeds.
func TestNoteAppDispatch_CreateSurvivesACommitBeforeItsNoteInsert(t *testing.T) {
	ctx := newNoteAppWALContext(t)
	group := naGroup(t, ctx, "rsvps", nil)
	f := newNAFixture(t, ctx, naForm(group.ID))
	fired := commitBeforeEveryWriteTo(t, ctx, "notes")

	_, e := f.create("a", map[string]any{"name": "Ann"})
	require.Nil(t, e)
	require.NotZero(t, fired.Load(), "the create wrote no note, so the interleave never happened")
	require.Equal(t, int64(1), f.entryCount())
}

func TestNoteAppDispatch_ParallelUpdates(t *testing.T) {
	runNoteAppParallelUpdates(t, newNoteAppWALContext)
}
func TestNoteAppDispatch_AllScope(t *testing.T) { runNoteAppAllScope(t, newNoteAppWALContext) }
func TestNoteAppDispatch_RevokeMidCall(t *testing.T) {
	runNoteAppPausedMidCreate(t, newNoteAppWALContext)
}
func TestNoteAppDispatch_DeleteCleanup(t *testing.T) {
	runNoteAppDeleteCleanup(t, newNoteAppWALContext)
}
func TestNoteAppDispatch_Queries(t *testing.T)      { runNoteAppQueries(t, newNoteAppWALContext) }
func TestNoteAppDispatch_ScopedSharer(t *testing.T) { runNoteAppScopedSharer(t, newNoteAppWALContext) }
func TestNoteAppDispatch_PrivateFieldAfterMove(t *testing.T) {
	runNoteAppPrivateFieldAfterMove(t, newNoteAppWALContext)
}
func TestNoteAppDispatch_DraftMode(t *testing.T) { runNoteAppDraftMode(t, newNoteAppWALContext) }
func TestNoteAppDispatch_SearchableDescription(t *testing.T) {
	runNoteAppSearchableDescription(t, newNoteAppWALContext)
}

// ---- Unit tests -------------------------------------------------------------

func TestNoteAppDescriptionEncodingRoundTrips(t *testing.T) {
	inputs := []string{
		"plain words", "<script>x</script>", "[shortcode]", "{{ a }}", "@mention", "&#60;", "&amp;", "a\u202eb",
		"emoji \U0001F600 and combining é", "tab\there", "line\nbreak", "\\ back", "`~|!*_#",
		"\u0000nul", "zero\u200bwidth", " nbsp",
	}
	rng := rand.New(rand.NewSource(7))
	for i := 0; i < 300; i++ {
		var b strings.Builder
		for j := 0; j < 1+rng.Intn(20); j++ {
			b.WriteRune(rune(rng.Intn(0x2FFF)))
		}
		inputs = append(inputs, b.String())
	}
	entity := appEntityNumRE
	for _, in := range inputs {
		enc := encodeAppDescriptionText(in)
		rest := entity.ReplaceAllString(enc, "")
		for _, r := range rest {
			if !(unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r) || r == ' ') {
				t.Fatalf("encoding of %q leaks %q: %q", in, r, enc)
			}
		}
		var want strings.Builder
		for _, r := range in {
			if r == '\n' || !unicode.In(r, unicode.Cc, unicode.Cf) {
				want.WriteRune(r)
			}
		}
		require.Equal(t, want.String(), decodeAppDescription(enc), "input %q", in)
	}
}

func TestNoteAppUpdateEditorSetsEveryNoteEditorField(t *testing.T) {
	// appUpdateEditor copies a note into the editor an update saves. A field
	// added to NoteEditor that it does not set would silently reset on every
	// visitor update, so adding one fails here until the helper handles it.
	when := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	note := &models.Note{
		ID: 3, Name: "n", Description: "d", StartDate: &when, EndDate: &when,
		OwnerId: new(uint), NoteTypeId: new(uint),
		Tags: []*models.Tag{{ID: 1}}, Groups: []*models.Group{{ID: 2}}, Resources: []*models.Resource{{ID: 4}},
	}
	*note.OwnerId, *note.NoteTypeId = 7, 8
	ed := appUpdateEditor(note, `{"a":1}`)
	var walk func(v reflect.Value)
	walk = func(v reflect.Value) {
		for i := 0; i < v.NumField(); i++ {
			f := v.Type().Field(i)
			if f.Anonymous {
				walk(v.Field(i))
				continue
			}
			require.False(t, v.Field(i).IsZero(), "NoteEditor.%s is not set by appUpdateEditor", f.Name)
		}
	}
	walk(reflect.ValueOf(*ed))
}

func TestNoteAppLintWiring(t *testing.T) {
	ctx := createBlockTestContext(t)
	migrateNoteAppTables(t, ctx.db)
	note, err := createTestNote(ctx, "n")
	require.NoError(t, err)

	good := json.RawMessage(`{"title":"T","html":"<p>fine</p>"}`)
	bad := json.RawMessage(`{"title":"T","html":"<main><p>x</p></main>"}`)

	_, err = ctx.CreateBlock(&query_models.NoteBlockEditor{NoteID: note.ID, Type: "app", Position: "a", Content: bad})
	var lintErr *NoteAppLintError
	require.ErrorAs(t, err, &lintErr)
	require.NotEmpty(t, lintErr.Errors)

	blk, err := ctx.CreateBlock(&query_models.NoteBlockEditor{NoteID: note.ID, Type: "app", Position: "b", Content: good})
	require.NoError(t, err)
	_, err = ctx.UpdateBlockContent(blk.ID, bad)
	require.ErrorAs(t, err, &lintErr)
	// The refused save left the stored content alone.
	var stored models.NoteBlock
	require.NoError(t, ctx.db.First(&stored, blk.ID).Error)
	require.JSONEq(t, string(good), string(stored.Content))

	// Other block types are not linted.
	_, err = ctx.CreateBlock(&query_models.NoteBlockEditor{NoteID: note.ID, Type: "text", Position: "c", Content: json.RawMessage(`{"text":"<main>"}`)})
	require.NoError(t, err)
}

// The entry note is named from the title field, so changing that field renames
// the note, sanitized as on create.
func runNoteAppUpdateRenamesTheNote(t *testing.T, newCtx naNewCtx) {
	ctx := newCtx(t)
	group := naGroup(t, ctx, "rsvps", nil)
	f := newNAFixture(t, ctx, naForm(group.ID))
	id, e := f.create("a", map[string]any{"name": "Before", "diet": "veg"})
	require.Nil(t, e)
	f.mustCall("rsvp", "update", "a", map[string]any{"id": id, "fields": map[string]any{"name": "  <b>After</b>  "}})
	var stored models.Note
	require.NoError(t, ctx.db.Where("owner_id = ?", group.ID).First(&stored).Error)
	require.Equal(t, appTitleFromValue("  <b>After</b>  "), stored.Name)
	require.Contains(t, stored.Name, "After")
	// An update that leaves the title alone keeps the name.
	f.mustCall("rsvp", "update", "a", map[string]any{"id": id, "fields": map[string]any{"diet": "none"}})
	var again models.Note
	require.NoError(t, ctx.db.First(&again, stored.ID).Error)
	require.Equal(t, stored.Name, again.Name)
}

func TestNoteAppDispatch_UpdateRenamesTheNote(t *testing.T) {
	runNoteAppUpdateRenamesTheNote(t, newNoteAppWALContext)
}

func TestNoteAppDispatch_UpdateRacingDelete(t *testing.T) {
	runNoteAppUpdateRacingDelete(t, newNoteAppWALContext)
}
