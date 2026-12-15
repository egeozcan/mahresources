package application_context

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"mahresources/models"
)

// Private fields and query grants (docs/plans/2026-12-14-note-apps.md, "Private
// fields"). The bodies take a context builder so the Postgres wrappers in
// note_app_dispatch_pg_test.go run the same tests.

func rowsOfQuery(t *testing.T, body map[string]any) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, r := range body["rows"].([]any) {
		out = append(out, r.(map[string]any))
	}
	return out
}

// A $param compared against a key that is private, by a query saved before the
// field became private (or in another block), turns every visitor call into an
// oracle: the value is never shown, but the rows that match are. Refuse it.
func runNoteAppQueryParamCannotProbeAPrivateKey(t *testing.T, newCtx naNewCtx) {
	ctx := newCtx(t)
	root := naGroup(t, ctx, "root", nil)
	home := naGroup(t, ctx, "home", &root.ID)
	secret := AppQueryParam{Name: "s", Type: "string", MaxLength: naIntPtr(50), Default: ""}
	diet := AppQueryParam{Name: "d", Type: "string", MaxLength: naIntPtr(50), Default: ""}
	f := newNAFixture(t, ctx, naForm(home.ID),
		naQuery("probe", `type = note AND meta.secret = $s`, root.ID, []string{"name", "meta.secret"}, secret),
		naQuery("fine", `type = note AND meta.diet = $d`, root.ID, []string{"name", "meta.diet"}, diet))
	_, e := f.create("a", map[string]any{"name": "A", "secret": "hunter2", "diet": "veg"})
	require.Nil(t, e)

	_, e = f.call("probe", "query", "b", map[string]any{"params": map[string]any{"s": "hunter2"}})
	requireNACode(t, e, NoteAppUnavailable)
	_, e = f.call("probe", "query", "b", map[string]any{"params": map[string]any{"s": "wrong"}})
	requireNACode(t, e, NoteAppUnavailable)

	// A key that is not private still filters.
	body := f.mustCall("fine", "query", "b", map[string]any{"params": map[string]any{"d": "veg"}})
	rows := rowsOfQuery(t, body)
	require.Len(t, rows, 1)
	require.Equal(t, "veg", rows[0]["meta.diet"])
}

// An entry that was moved to a group outside every scope its collection grant
// reaches is still an entry of that grant: its private keys stay hidden wherever
// it now sits.
func runNoteAppPrivateKeyFollowsTheEntry(t *testing.T, newCtx naNewCtx) {
	ctx := newCtx(t)
	home := naGroup(t, ctx, "home", nil)
	elsewhere := naGroup(t, ctx, "elsewhere", nil)
	f := newNAFixture(t, ctx, naForm(home.ID),
		naQuery("peek", `type = note`, elsewhere.ID, []string{"name", "meta.secret", "meta.diet"}))
	_, e := f.create("a", map[string]any{"name": "A", "secret": "hunter2", "diet": "veg"})
	require.Nil(t, e)
	require.NoError(t, ctx.db.Model(&models.Note{}).Where("owner_id = ?", home.ID).Update("owner_id", elsewhere.ID).Error)

	rows := rowsOfQuery(t, f.mustCall("peek", "query", "b", nil))
	require.Len(t, rows, 1)
	require.Equal(t, "veg", rows[0]["meta.diet"], "the other keys still come back")
	require.NotContains(t, rows[0], "meta.secret", "the entry's private key follows it out of the collection's group")
}

// Making a field private in one block takes every enabled query grant that
// projects that key, in any other block or note, back to pending, and the panel
// says why.
func runNoteAppPrivateFieldSaveDemotesQueriesElsewhere(t *testing.T, newCtx naNewCtx) {
	ctx := newCtx(t)
	home := naGroup(t, ctx, "home", nil)
	form := naForm(home.ID)
	for i := range form.Collection.Fields {
		form.Collection.Fields[i].Private = false
	}
	dash := newNAFixture(t, ctx,
		naQuery("peek", `type = note`, home.ID, []string{"name", "meta.diet"}),
		naQuery("other", `type = note`, home.ID, []string{"name", "meta.going"}))
	forms := newNAFixture(t, ctx, form)
	require.Equal(t, models.NoteAppGrantEnabled, dash.grantRow("peek").State)

	stored, err := ListNoteAppGrants(ctx.db, forms.block.ID)
	require.NoError(t, err)
	versions := map[string]uint{}
	for _, s := range stored {
		versions[s.Row.Name] = s.Row.Version
	}
	private := form
	private.Collection = &AppCollectionConfig{}
	*private.Collection = *form.Collection
	private.Collection.Fields = append([]AppField(nil), form.Collection.Fields...)
	for i := range private.Collection.Fields {
		if private.Collection.Fields[i].Name == "diet" {
			private.Collection.Fields[i].Private = true
		}
	}
	cfg, err := private.ConfigJSON()
	require.NoError(t, err)
	raw, err := json.Marshal([]map[string]any{{"name": private.Name, "kind": private.Kind, "label": private.Label, "config": json.RawMessage(cfg)}})
	require.NoError(t, err)
	_, oe := ctx.PutNoteAppGrants(PutNoteAppGrantsInput{BlockID: forms.block.ID, Grants: raw, ExpectedVersions: versions})
	require.Nil(t, oe)

	require.Equal(t, models.NoteAppGrantPending, dash.grantRow("peek").State, "it projects the key that just became private")
	require.Equal(t, models.NoteAppGrantEnabled, dash.grantRow("other").State, "a query that does not project it is left alone")
	view, oe := ctx.GetNoteApp(dash.block.ID, false)
	require.Nil(t, oe)
	var problem string
	for _, g := range view.Grants {
		if g.Name == "peek" {
			problem = g.Problem
		}
	}
	require.Contains(t, problem, "now projects a private field")
	require.Contains(t, problem, "meta.diet")
}

// The group-move scenario: a query is scoped to one group, the collection that
// holds the private key is in another, and the entries are moved into the
// query's scope afterwards. A $param probe or a fixed ORDER BY on the private key
// must give one answer whether or not any row matches, because "unavailable
// when something matched, an empty list when nothing did" is the oracle.
func runNoteAppPrivateKeyProbeAndOrderAreUniformAfterAMove(t *testing.T, newCtx naNewCtx) {
	ctx := newCtx(t)
	home := naGroup(t, ctx, "home", nil)
	elsewhere := naGroup(t, ctx, "elsewhere", nil)
	secret := AppQueryParam{Name: "s", Type: "string", MaxLength: naIntPtr(50), Default: ""}
	f := newNAFixture(t, ctx, naForm(home.ID),
		naQuery("probe", `type = note AND meta.secret = $s`, elsewhere.ID, []string{"name"}, secret),
		naQuery("ranked", `type = note ORDER BY meta.secret`, elsewhere.ID, []string{"name"}))
	_, e := f.create("a", map[string]any{"name": "A", "secret": "hunter2"})
	require.Nil(t, e)
	require.NoError(t, ctx.db.Model(&models.Note{}).Where("owner_id = ?", home.ID).Update("owner_id", elsewhere.ID).Error)

	for _, value := range []string{"hunter2", "wrong"} {
		_, e = f.call("probe", "query", "b", map[string]any{"params": map[string]any{"s": value}})
		requireNACode(t, e, NoteAppUnavailable)
	}
	_, e = f.call("ranked", "query", "b", nil)
	requireNACode(t, e, NoteAppUnavailable)
}

// Approving a query grant is refused while the query reads a key that is private
// in a collection grant it reaches: saving checked this, but the collection
// grant may have been approved or moved since.
func runNoteAppApproveRefusesAQueryOnAPrivateKey(t *testing.T, newCtx naNewCtx) {
	ctx := newCtx(t)
	home := naGroup(t, ctx, "home", nil)
	newNAFixture(t, ctx, naForm(home.ID))
	dash := newNAFixture(t, ctx, naQuery("peek", `type = note`, home.ID, []string{"name", "meta.secret"}))
	dash.setState("peek", models.NoteAppGrantPending)
	row := dash.grantRow("peek")
	hash := noteAppHashOf(t, dash.block.Content)

	_, oe := ctx.ApproveNoteApp(context.Background(), ApproveNoteAppInput{BlockID: dash.block.ID, ContentHash: hash,
		Grants: []NoteAppGrantRef{{ID: row.ID, Version: row.Version}}})
	require.NotNil(t, oe)
	require.Equal(t, "private_field", oe.Err, oe.Error())
	require.Contains(t, oe.Message, "meta.secret")
	require.Equal(t, models.NoteAppGrantPending, dash.grantRow("peek").State)
}

// Removing a collection grant used to delete the only marker that said which
// keys of its entry notes are private, so a query grant projecting them started
// returning the values. A removal that would orphan private values is refused
// until the owner asks for those keys to be stripped from the entry notes.
func runNoteAppRemovingACollectionGrantProtectsItsPrivateKeys(t *testing.T, newCtx naNewCtx) {
	ctx := newCtx(t)
	home := naGroup(t, ctx, "home", nil)
	f := newNAFixture(t, ctx, naForm(home.ID))
	dash := newNAFixture(t, ctx, naQuery("peek", `type = note`, home.ID, []string{"name", "meta.secret", "meta.diet"}))
	_, e := f.create("a", map[string]any{"name": "A", "secret": "hunter2", "diet": "veg"})
	require.Nil(t, e)
	row := f.grantRow("rsvp")
	remove := func(strip bool) *NoteAppOwnerError {
		_, oe := ctx.PutNoteAppGrants(PutNoteAppGrantsInput{BlockID: f.block.ID, Grants: json.RawMessage(`[]`),
			ExpectedVersions: map[string]uint{"rsvp": row.Version}, StripPrivateFields: strip, DropEntries: true})
		return oe
	}
	peek := func() map[string]any { return rowsOfQuery(t, dash.mustCall("peek", "query", "b", nil))[0] }

	// Refused: nothing is removed, the entry keeps its marker, the query still hides the key.
	oe := remove(false)
	require.NotNil(t, oe)
	require.Equal(t, "private_entries", oe.Err, oe.Error())
	require.Contains(t, oe.Message, "secret")
	require.EqualValues(t, 1, f.entryCount())
	require.NotContains(t, peek(), "meta.secret")

	// Asked for: the private keys leave the entry notes, the other keys stay, and
	// the query has nothing to return for the key.
	require.Nil(t, remove(true))
	require.EqualValues(t, 0, f.entryCount())
	var note models.Note
	require.NoError(t, ctx.db.Where("owner_id = ?", home.ID).First(&note).Error)
	meta := string(note.Meta)
	require.NotContains(t, meta, "hunter2")
	require.NotContains(t, meta, "secret")
	require.Contains(t, meta, "veg")
	got := peek()
	require.Equal(t, "veg", got["meta.diet"])
	require.Nil(t, got["meta.secret"])
}

// Removing a grant that has no entries, or no private fields, needs no flag.
func runNoteAppRemovingAGrantWithNothingPrivateNeedsNoFlag(t *testing.T, newCtx naNewCtx) {
	ctx := newCtx(t)
	home := naGroup(t, ctx, "home", nil)
	empty := newNAFixture(t, ctx, naForm(home.ID))
	row := empty.grantRow("rsvp")
	_, oe := ctx.PutNoteAppGrants(PutNoteAppGrantsInput{BlockID: empty.block.ID, Grants: json.RawMessage(`[]`), ExpectedVersions: map[string]uint{"rsvp": row.Version}})
	require.Nil(t, oe, "no entries, nothing to protect")

	plain := naForm(home.ID)
	plain.Collection.Fields = []AppField{{Name: "name", Type: AppFieldString, Required: true, MaxLength: naIntPtr(100)}}
	g := newNAFixture(t, ctx, plain)
	_, e := g.create("a", map[string]any{"name": "A"})
	require.Nil(t, e)
	row = g.grantRow("rsvp")
	_, oe = ctx.PutNoteAppGrants(PutNoteAppGrantsInput{BlockID: g.block.ID, Grants: json.RawMessage(`[]`), ExpectedVersions: map[string]uint{"rsvp": row.Version}})
	require.NotNil(t, oe, "the entries would lose their link to the app")
	require.Equal(t, "grant_has_entries", oe.Err)
	require.EqualValues(t, 1, g.entryCount(), "the refusal removed nothing")
	_, oe = ctx.PutNoteAppGrants(PutNoteAppGrantsInput{BlockID: g.block.ID, Grants: json.RawMessage(`[]`), ExpectedVersions: map[string]uint{"rsvp": row.Version}, DropEntries: true})
	require.Nil(t, oe, "entries without private fields need only dropEntries, not stripPrivateFields")
	require.EqualValues(t, 0, g.entryCount())
}

func TestNoteAppPrivate_RemovingACollectionGrantProtectsItsPrivateKeys(t *testing.T) {
	runNoteAppRemovingACollectionGrantProtectsItsPrivateKeys(t, newNoteAppWALContext)
}
func TestNoteAppPrivate_RemovingAGrantWithNothingPrivateNeedsNoFlag(t *testing.T) {
	runNoteAppRemovingAGrantWithNothingPrivateNeedsNoFlag(t, newNoteAppWALContext)
}

func TestNoteAppPrivate_RemovingAPrivateFieldProtectsItsEntries(t *testing.T) {
	runNoteAppRemovingAPrivateFieldProtectsItsEntries(t, newNoteAppWALContext)
}
func TestNoteAppPrivate_FieldChangesThatKeepTheMarkerNeedNoFlag(t *testing.T) {
	runNoteAppFieldChangesThatKeepTheMarkerNeedNoFlag(t, newNoteAppWALContext)
}

func TestNoteAppPrivate_ProbeAndOrderAreUniformAfterAMove(t *testing.T) {
	runNoteAppPrivateKeyProbeAndOrderAreUniformAfterAMove(t, newNoteAppWALContext)
}
func TestNoteAppPrivate_ApproveRefusesAQueryOnAPrivateKey(t *testing.T) {
	runNoteAppApproveRefusesAQueryOnAPrivateKey(t, newNoteAppWALContext)
}
func TestNoteAppPrivate_QueryParamCannotProbeAPrivateKey(t *testing.T) {
	runNoteAppQueryParamCannotProbeAPrivateKey(t, newNoteAppWALContext)
}
func TestNoteAppPrivate_PrivateKeyFollowsTheEntry(t *testing.T) {
	runNoteAppPrivateKeyFollowsTheEntry(t, newNoteAppWALContext)
}
func TestNoteAppPrivate_SaveDemotesQueriesElsewhere(t *testing.T) {
	runNoteAppPrivateFieldSaveDemotesQueriesElsewhere(t, newNoteAppWALContext)
}

func TestAppQueryPrivateConflicts(t *testing.T) {
	q := &AppQueryConfig{MRQL: `type = note AND meta.phone.area = $p AND name ~ $n`, Fields: []string{"name", "meta.email", "meta.ok"}}
	got := appQueryPrivateConflicts(q, map[string]bool{"email": true, "phone": true, "other": true})
	require.Equal(t, []string{"email", "phone"}, got, "a projected key and a $param-compared key, each once, nested paths by their first segment")
	require.Empty(t, appQueryPrivateConflicts(q, map[string]bool{"other": true}))
	require.Equal(t, "", appMetaKey("name"))
	require.Equal(t, "Mixed", appMetaKey("META.Mixed.x"), "only the prefix is case-folded")
}

// naPutGrants saves the fixture's grants through PutNoteAppGrants with the
// stored versions, as the owner's save does.
func naPutGrants(t *testing.T, ctx *MahresourcesContext, f *naFixture, grants ...AppGrant) *PutNoteAppGrantsResult {
	t.Helper()
	res, oe := naPutGrantsFlag(t, ctx, f, false, grants...)
	require.Nil(t, oe)
	return res
}

// naPutGrantsFlag is naPutGrants that returns the owner error and can ask for
// the private fields of entries to be stripped.
func naPutGrantsFlag(t *testing.T, ctx *MahresourcesContext, f *naFixture, strip bool, grants ...AppGrant) (*PutNoteAppGrantsResult, *NoteAppOwnerError) {
	t.Helper()
	stored, err := ListNoteAppGrants(ctx.db, f.block.ID)
	require.NoError(t, err)
	versions := map[string]uint{}
	for _, s := range stored {
		versions[s.Row.Name] = s.Row.Version
	}
	var list []map[string]any
	for _, g := range grants {
		cfg, err := g.ConfigJSON()
		require.NoError(t, err)
		list = append(list, map[string]any{"name": g.Name, "kind": g.Kind, "label": g.Label, "config": json.RawMessage(cfg)})
	}
	raw, err := json.Marshal(list)
	require.NoError(t, err)
	return ctx.PutNoteAppGrants(PutNoteAppGrantsInput{BlockID: f.block.ID, Grants: raw, ExpectedVersions: versions, StripPrivateFields: strip})
}

// Dropping a private field from a grant that stays a collection also drops the
// marker for that key: the entries keep the value in their meta, and a query
// grant projecting it would return it. The save is refused until the owner asks
// for the key to be stripped from the entry notes.
func runNoteAppRemovingAPrivateFieldProtectsItsEntries(t *testing.T, newCtx naNewCtx) {
	ctx := newCtx(t)
	home := naGroup(t, ctx, "home", nil)
	form := naForm(home.ID)
	f := newNAFixture(t, ctx, form)
	dash := newNAFixture(t, ctx, naQuery("peek", `type = note`, home.ID, []string{"name", "meta.secret", "meta.diet"}))
	_, e := f.create("a", map[string]any{"name": "A", "secret": "hunter2", "diet": "veg"})
	require.Nil(t, e)
	peek := func() map[string]any { return rowsOfQuery(t, dash.mustCall("peek", "query", "b", nil))[0] }

	without := form
	c := *form.Collection
	c.Fields = nil
	for _, fl := range form.Collection.Fields {
		if fl.Name != "secret" {
			c.Fields = append(c.Fields, fl)
		}
	}
	without.Collection = &c

	_, oe := naPutGrantsFlag(t, ctx, f, false, without)
	require.NotNil(t, oe)
	require.Equal(t, "private_entries", oe.Err, oe.Error())
	require.Contains(t, oe.Message, "secret")
	require.EqualValues(t, 1, f.entryCount())
	require.NotContains(t, peek(), "meta.secret", "the refused save changed nothing, the key is still private")

	_, oe = naPutGrantsFlag(t, ctx, f, true, without)
	require.Nil(t, oe)
	var note models.Note
	require.NoError(t, ctx.db.Where("owner_id = ?", home.ID).First(&note).Error)
	require.NotContains(t, string(note.Meta), "hunter2")
	require.Contains(t, string(note.Meta), "veg")
	got := peek()
	require.Equal(t, "veg", got["meta.diet"])
	require.Nil(t, got["meta.secret"], "after the removal a query finds nothing to return for the key")
}

// Deleting the app block (or the note that holds it) deletes the grants, and with
// them the only marker saying which keys of the entry notes are private. The
// entry notes stay, so the private keys leave them in the same transaction.
func runNoteAppDeletingTheAppStripsPrivateEntryKeys(t *testing.T, newCtx naNewCtx) {
	for _, how := range []string{"block", "note"} {
		t.Run(how, func(t *testing.T) {
			ctx := newCtx(t)
			home := naGroup(t, ctx, "home", nil)
			f := newNAFixture(t, ctx, naForm(home.ID))
			dash := newNAFixture(t, ctx, naQuery("peek", `type = note`, home.ID, []string{"name", "meta.secret", "meta.diet"}))
			_, e := f.create("a", map[string]any{"name": "A", "secret": "hunter2", "diet": "veg"})
			require.Nil(t, e)
			view, oe := ctx.GetNoteApp(f.block.ID, false)
			require.Nil(t, oe)
			require.EqualValues(t, 1, view.PrivateEntryCount, "the confirmation counts the entries whose private fields go")

			if how == "block" {
				require.NoError(t, ctx.DeleteBlock(f.block.ID))
			} else {
				require.NoError(t, ctx.DeleteNote(f.note.ID))
			}
			var note models.Note
			require.NoError(t, ctx.db.Where("owner_id = ?", home.ID).First(&note).Error, "the entry note itself stays")
			require.NotContains(t, string(note.Meta), "hunter2")
			require.NotContains(t, string(note.Meta), "secret")
			require.Contains(t, string(note.Meta), "veg", "other fields stay")
			got := rowsOfQuery(t, dash.mustCall("peek", "query", "b", nil))[0]
			require.Equal(t, "veg", got["meta.diet"])
			require.Nil(t, got["meta.secret"])
		})
	}
}

// A block whose entries hold no private fields deletes without touching them.
func runNoteAppDeletingTheAppLeavesPlainEntriesAlone(t *testing.T, newCtx naNewCtx) {
	ctx := newCtx(t)
	home := naGroup(t, ctx, "home", nil)
	plain := naForm(home.ID)
	plain.Collection.Fields = []AppField{{Name: "name", Type: AppFieldString, Required: true, MaxLength: naIntPtr(100)}}
	f := newNAFixture(t, ctx, plain)
	_, e := f.create("a", map[string]any{"name": "A"})
	require.Nil(t, e)
	view, oe := ctx.GetNoteApp(f.block.ID, false)
	require.Nil(t, oe)
	require.EqualValues(t, 0, view.PrivateEntryCount)
	require.NoError(t, ctx.DeleteBlock(f.block.ID))
	var note models.Note
	require.NoError(t, ctx.db.Where("owner_id = ?", home.ID).First(&note).Error)
	require.Contains(t, string(note.Meta), "A")
}

func TestNoteAppPrivate_DeletingTheAppStripsPrivateEntryKeys(t *testing.T) {
	runNoteAppDeletingTheAppStripsPrivateEntryKeys(t, newNoteAppWALContext)
}
func TestNoteAppPrivate_DeletingTheAppLeavesPlainEntriesAlone(t *testing.T) {
	runNoteAppDeletingTheAppLeavesPlainEntriesAlone(t, newNoteAppWALContext)
}

// Keeping the field private, or making it public, needs no flag: the first has
// nothing to strip and the second is a widening the owner re-approves.
func runNoteAppFieldChangesThatKeepTheMarkerNeedNoFlag(t *testing.T, newCtx naNewCtx) {
	ctx := newCtx(t)
	home := naGroup(t, ctx, "home", nil)
	form := naForm(home.ID)
	f := newNAFixture(t, ctx, form)
	_, e := f.create("a", map[string]any{"name": "A", "secret": "hunter2"})
	require.Nil(t, e)
	public := form
	c := *form.Collection
	c.Fields = append([]AppField(nil), form.Collection.Fields...)
	for i := range c.Fields {
		if c.Fields[i].Name == "secret" {
			c.Fields[i].Private = false
		}
	}
	public.Collection = &c
	res, oe := naPutGrantsFlag(t, ctx, f, false, public)
	require.Nil(t, oe)
	require.Equal(t, models.NoteAppGrantPending, res.Grants[0].State, "making a field public is a widening that needs a new approval")
}

// A value that was searchable ended up in the entry note's generated
// description. Narrowing the field (private, removed, or not searchable) keeps
// the grant enabled, so a query grant that projects description must stop
// returning the value in the same save, not at the entry's next update.
func runNoteAppNarrowingRegeneratesEntryDescriptions(t *testing.T, newCtx naNewCtx) {
	narrowings := map[string]func(c *AppCollectionConfig){
		"private": func(c *AppCollectionConfig) {
			for i := range c.Fields {
				if c.Fields[i].Name == "note" {
					c.Fields[i].Private, c.Fields[i].Searchable = true, false
				}
			}
		},
		"not searchable": func(c *AppCollectionConfig) {
			for i := range c.Fields {
				if c.Fields[i].Name == "note" {
					c.Fields[i].Searchable = false
				}
			}
		},
		"removed": func(c *AppCollectionConfig) {
			kept := c.Fields[:0:0]
			for _, f := range c.Fields {
				if f.Name != "note" {
					kept = append(kept, f)
				}
			}
			c.Fields = kept
		},
	}
	for name, narrow := range narrowings {
		t.Run(name, func(t *testing.T) {
			ctx := newCtx(t)
			home := naGroup(t, ctx, "home", nil)
			form := naForm(home.ID)
			peek := naQuery("peek", `type = note`, home.ID, []string{"name", "description"})
			f := newNAFixture(t, ctx, form, peek)
			// The fixture stores raw configs; a save stores them normalized.
			naPutGrants(t, ctx, f, form, peek)
			f.setState("rsvp", models.NoteAppGrantEnabled)
			f.setState("peek", models.NoteAppGrantEnabled)
			_, e := f.create("a", map[string]any{"name": "A", "note": "needle-in-the-description"})
			require.Nil(t, e)
			rows := rowsOfQuery(t, f.mustCall("peek", "query", "b", nil))
			require.Contains(t, rows[0]["description"], "needle-in-the-description", "the value is searchable before the save")

			narrowed := form
			c := *form.Collection
			c.Fields = append([]AppField(nil), form.Collection.Fields...)
			narrow(&c)
			narrowed.Collection = &c
			res := naPutGrants(t, ctx, f, narrowed, peek)
			for _, g := range res.Grants {
				require.Equal(t, models.NoteAppGrantEnabled, g.State, "a narrowing save keeps the grants enabled: "+g.Name+" "+g.Change)
			}

			rows = rowsOfQuery(t, f.mustCall("peek", "query", "b", nil))
			require.Len(t, rows, 1)
			require.NotContains(t, rows[0]["description"], "needle-in-the-description")
			var stored models.Note
			require.NoError(t, ctx.db.Where("owner_id = ?", home.ID).First(&stored).Error)
			require.NotContains(t, stored.Description, "needle")
		})
	}
}

func TestNoteAppPrivate_NarrowingRegeneratesEntryDescriptions(t *testing.T) {
	runNoteAppNarrowingRegeneratesEntryDescriptions(t, newNoteAppWALContext)
}

// A fixed WHERE on a private key is an oracle as well as a $param: the rows that
// match show the value even though the key is dropped from every row. Every
// reference counts, whatever the operator, and the answer must be the same
// whether or not anything matched.
func runNoteAppFixedWhereCannotProbeAPrivateKey(t *testing.T, newCtx naNewCtx) {
	ctx := newCtx(t)
	root := naGroup(t, ctx, "root", nil)
	home := naGroup(t, ctx, "home", &root.ID)
	where := map[string]string{
		"eq":    `type = note AND meta.secret = "hunter2"`,
		"miss":  `type = note AND meta.secret = "wrong"`,
		"like":  `type = note AND meta.secret ~ "hun%"`,
		"in":    `type = note AND meta.secret IN ("hunter2", "x")`,
		"empty": `type = note AND meta.secret IS NOT EMPTY`,
		"not":   `type = note AND NOT (meta.secret = "wrong")`,
		"deep":  `type = note AND (name ~ "a" OR meta.secret.x = 1)`,
	}
	grants := []AppGrant{naForm(home.ID), naQuery("fine", `type = note AND meta.diet = "veg"`, root.ID, []string{"name"})}
	for name, q := range where {
		grants = append(grants, naQuery(name, q, root.ID, []string{"name"}))
	}
	f := newNAFixture(t, ctx, grants...)
	_, e := f.create("a", map[string]any{"name": "A", "secret": "hunter2", "diet": "veg"})
	require.Nil(t, e)

	for name := range where {
		_, e = f.call(name, "query", "b", nil)
		requireNACode(t, e, NoteAppUnavailable)
	}
	// A key that is not private still filters.
	rows := rowsOfQuery(t, f.mustCall("fine", "query", "b", nil))
	require.Len(t, rows, 1)
}

// Saving refuses a query grant whose filter reads a private key, whatever the
// operator, and so does approving one that got there after the save.
func runNoteAppSaveAndApproveRefuseAFixedWhereOnAPrivateKey(t *testing.T, newCtx naNewCtx) {
	ctx := newCtx(t)
	home := naGroup(t, ctx, "home", nil)
	f := newNAFixture(t, ctx, naForm(home.ID))
	peek := naQuery("peek", `type = note AND meta.secret = "hunter2"`, home.ID, []string{"name"})
	_, oe := naPutGrantsFlag(t, ctx, f, false, naForm(home.ID), peek)
	require.NotNil(t, oe)
	require.Equal(t, "invalid", oe.Err)
	detail := fmt.Sprint(oe.Extra["errors"])
	require.Contains(t, detail, "meta.secret")
	require.Contains(t, detail, "private")

	dash := newNAFixture(t, ctx, naQuery("peek", `type = note AND meta.secret = "hunter2"`, home.ID, []string{"name"}))
	dash.setState("peek", models.NoteAppGrantPending)
	row := dash.grantRow("peek")
	_, oe = ctx.ApproveNoteApp(context.Background(), ApproveNoteAppInput{BlockID: dash.block.ID, ContentHash: noteAppHashOf(t, dash.block.Content),
		Grants: []NoteAppGrantRef{{ID: row.ID, Version: row.Version}}})
	require.NotNil(t, oe)
	require.Equal(t, "private_field", oe.Err, oe.Error())
	require.Equal(t, models.NoteAppGrantPending, dash.grantRow("peek").State)
}

func TestNoteAppPrivate_FixedWhereCannotProbeAPrivateKey(t *testing.T) {
	runNoteAppFixedWhereCannotProbeAPrivateKey(t, newNoteAppWALContext)
}
func TestNoteAppPrivate_SaveAndApproveRefuseAFixedWhereOnAPrivateKey(t *testing.T) {
	runNoteAppSaveAndApproveRefuseAFixedWhereOnAPrivateKey(t, newNoteAppWALContext)
}
