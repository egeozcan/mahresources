//go:build postgres && json1 && fts5

package application_context

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
	"gorm.io/gorm"

	"mahresources/models"
	"mahresources/models/query_models"
)

// The lock-order and delete-ordering rules of the association writers (#124):
//
//   - an endpoint lock (group, then note) is taken BEFORE the carrier's own row
//     lock, so a group delete (FOR UPDATE on the group, then an UPDATE of the
//     rows it reparents) and a note mass edit (note before resource) cannot
//     wait on a writer that already holds the row they need next;
//   - the mass edit's owner destination is held FOR UPDATE, so an ordinary
//     UPDATE of its owner_id waits for the edit;
//   - note and tag deletes lock the row FOR UPDATE before cleaning join rows,
//     so a link a writer inserts after validating is never left dangling.
//
// All of them are made deterministic with a second connection that holds one
// row and a watcher that waits until the writer under test is blocked.

type lockOrderFixture struct {
	t        *testing.T
	ctx      *MahresourcesContext
	dsn      string
	owner    *models.Group
	group    *models.Group // an endpoint to link
	resource *models.Resource
	note     *models.Note
}

func newLockOrderFixture(t *testing.T) *lockOrderFixture {
	t.Helper()
	ctx, dsn := newMassEditPGContextWithDSN(t)
	f := &lockOrderFixture{t: t, ctx: ctx, dsn: dsn, owner: &models.Group{Name: "lo-owner"}}
	if err := ctx.db.Create(f.owner).Error; err != nil {
		t.Fatalf("create owner: %v", err)
	}
	ownerID := f.owner.ID
	f.group = &models.Group{Name: "lo-group", OwnerId: &ownerID}
	f.resource = &models.Resource{Name: "lo-resource", OwnerId: &ownerID}
	f.note = &models.Note{Name: "lo-note", OwnerId: &ownerID}
	for _, row := range []any{f.group, f.resource, f.note} {
		if err := ctx.db.Create(row).Error; err != nil {
			t.Fatalf("create %T: %v", row, err)
		}
	}
	return f
}

// hold opens a transaction on a second connection, runs stmt in it, and returns
// the transaction. It is rolled back at cleanup unless the test ends it first.
func (f *lockOrderFixture) hold(stmt string, args ...any) *sqlx.Tx {
	f.t.Helper()
	conn, err := sqlx.Connect("pgx", f.dsn)
	if err != nil {
		f.t.Fatalf("open holder connection: %v", err)
	}
	f.t.Cleanup(func() { conn.Close() })
	tx, err := conn.Beginx()
	if err != nil {
		f.t.Fatalf("begin holder: %v", err)
	}
	f.t.Cleanup(func() { _ = tx.Rollback() })
	if _, err := tx.Exec(stmt, args...); err != nil {
		f.t.Fatalf("hold %q: %v", stmt, err)
	}
	return tx
}

// waitBlocked waits until some statement of this database is waiting on a lock,
// failing if the writer finishes first.
func (f *lockOrderFixture) waitBlocked(done <-chan error) {
	f.t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case err := <-done:
			f.t.Fatalf("the writer returned before blocking (err=%v): the held row was never needed", err)
		default:
		}
		var waiting int
		if err := f.ctx.db.Raw("SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'").Scan(&waiting).Error; err != nil {
			f.t.Fatalf("read pg_stat_activity: %v", err)
		}
		if waiting > 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	f.t.Fatal("the writer never blocked on the held row")
}

func (f *lockOrderFixture) waitDone(done <-chan error) error {
	f.t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(30 * time.Second):
		f.t.Fatal("the writer never finished")
		return nil
	}
}

// tryUpdate runs one UPDATE on a third connection under a short lock_timeout and
// returns its error (nil: it did not wait; 55P03: it waited on a held row).
func (f *lockOrderFixture) tryUpdate(stmt string, args ...any) error {
	f.t.Helper()
	conn, err := sqlx.Connect("pgx", f.dsn)
	if err != nil {
		f.t.Fatalf("open probe connection: %v", err)
	}
	defer conn.Close()
	tx, err := conn.Beginx()
	if err != nil {
		f.t.Fatalf("begin probe: %v", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec("SET LOCAL lock_timeout = '1s'"); err != nil {
		f.t.Fatalf("set lock_timeout: %v", err)
	}
	_, err = tx.Exec(stmt, args...)
	return err
}

// R2-3: EditResource must lock the group endpoint before its own row. A group
// delete holds the group and then UPDATEs the resource it reparents, so a
// resource edit already holding the resource while it waits for the group is
// the other half of a deadlock.
func TestEditResourceLocksGroupEndpointBeforeItsRowPG(t *testing.T) {
	f := newLockOrderFixture(t)
	holder := f.hold("SELECT id FROM groups WHERE id = $1 FOR UPDATE", f.group.ID)

	done := make(chan error, 1)
	go func() {
		_, err := f.ctx.EditResource(&query_models.ResourceEditor{ID: f.resource.ID, ResourceQueryBase: query_models.ResourceQueryBase{
			Name: "lo-resource", OwnerId: f.owner.ID, Groups: []uint{f.group.ID},
		}})
		done <- err
	}()
	f.waitBlocked(done)

	if err := f.tryUpdate("UPDATE resources SET description = 'probe' WHERE id = $1", f.resource.ID); err != nil {
		t.Errorf("EditResource holds the resource row while it waits for the group, so a group delete reparenting it would deadlock: %v", err)
	}
	if err := holder.Rollback(); err != nil {
		t.Fatalf("release the group: %v", err)
	}
	if err := f.waitDone(done); err != nil {
		t.Fatalf("EditResource: %v", err)
	}
}

// R2-3: and the note endpoint, which a note mass edit locks before the resource.
func TestEditResourceLocksNoteEndpointBeforeItsRowPG(t *testing.T) {
	f := newLockOrderFixture(t)
	holder := f.hold("SELECT id FROM notes WHERE id = $1 FOR UPDATE", f.note.ID)

	done := make(chan error, 1)
	go func() {
		_, err := f.ctx.EditResource(&query_models.ResourceEditor{ID: f.resource.ID, ResourceQueryBase: query_models.ResourceQueryBase{
			Name: "lo-resource", OwnerId: f.owner.ID, Notes: []uint{f.note.ID},
		}})
		done <- err
	}()
	f.waitBlocked(done)

	if err := f.tryUpdate("UPDATE resources SET description = 'probe' WHERE id = $1", f.resource.ID); err != nil {
		t.Errorf("EditResource holds the resource row while it waits for the note, which inverts a note mass edit's note-then-resource order: %v", err)
	}
	if err := holder.Rollback(); err != nil {
		t.Fatalf("release the note: %v", err)
	}
	if err := f.waitDone(done); err != nil {
		t.Fatalf("EditResource: %v", err)
	}
}

// R2-3: CreateOrUpdateNote locks its group endpoints before it updates the note
// row, which a group delete reparenting the note also needs.
func TestCreateOrUpdateNoteLocksGroupEndpointBeforeItsRowPG(t *testing.T) {
	f := newLockOrderFixture(t)
	holder := f.hold("SELECT id FROM groups WHERE id = $1 FOR UPDATE", f.group.ID)

	done := make(chan error, 1)
	go func() {
		_, err := f.ctx.CreateOrUpdateNote(&query_models.NoteEditor{ID: f.note.ID, NoteCreator: query_models.NoteCreator{
			Name: "lo-note", OwnerId: f.owner.ID, Groups: []uint{f.group.ID},
		}})
		done <- err
	}()
	f.waitBlocked(done)

	if err := f.tryUpdate("UPDATE notes SET description = 'probe' WHERE id = $1", f.note.ID); err != nil {
		t.Errorf("CreateOrUpdateNote holds the note row while it waits for the group, so a group delete reparenting it would deadlock: %v", err)
	}
	if err := holder.Rollback(); err != nil {
		t.Fatalf("release the group: %v", err)
	}
	if err := f.waitDone(done); err != nil {
		t.Fatalf("CreateOrUpdateNote: %v", err)
	}
}

// R2-2: the mass edit's owner destination stays locked FOR UPDATE, so an admin's
// ordinary UPDATE of its owner_id (moving it out of a scoped caller's subtree)
// waits for the edit instead of landing between validation and write.
func TestMassEditOwnerDestinationBlocksAnOrdinaryUpdatePG(t *testing.T) {
	f := newLockOrderFixture(t)
	// Held target: the edit locks the group model first, then waits here, with
	// the destination group already locked.
	holder := f.hold("SELECT id FROM notes WHERE id = $1 FOR UPDATE", f.note.ID)

	done := make(chan error, 1)
	go func() {
		_, err := f.ctx.MassEditNotes(&query_models.MassEditQuery{ID: []uint{f.note.ID}, OwnerOp: "set", OwnerId: f.group.ID})
		done <- err
	}()
	f.waitBlocked(done)

	err := f.tryUpdate("UPDATE groups SET owner_id = NULL WHERE id = $1", f.group.ID)
	if err == nil || !strings.Contains(err.Error(), "lock timeout") {
		t.Errorf("an ordinary UPDATE of the destination group's owner_id did not wait for the mass edit (err=%v): the owner row is not held FOR UPDATE", err)
	}
	if err := holder.Rollback(); err != nil {
		t.Fatalf("release the note: %v", err)
	}
	if err := f.waitDone(done); err != nil {
		t.Fatalf("mass edit: %v", err)
	}
}

// R2-4: a delete must lock the endpoint FOR UPDATE before cleaning join rows.
// The writer validated the endpoint (FOR KEY SHARE) and has not inserted its
// link; the delete has to wait for it, then clean the link it inserts, because
// Postgres has no join-table foreign key to cascade it.
func TestDeleteWaitsForAWriterBeforeCleaningLinksPG(t *testing.T) {
	type deleteCase struct {
		name   string
		table  string
		linkOf func(f *lockOrderFixture, victim uint) (insert string, args []any, count string)
		victim func(f *lockOrderFixture) uint
		run    func(f *lockOrderFixture, victim uint) error
	}
	tagVictim := func(f *lockOrderFixture) uint {
		tag := &models.Tag{Name: "lo-victim-tag"}
		if err := f.ctx.db.Create(tag).Error; err != nil {
			f.t.Fatalf("create tag: %v", err)
		}
		return tag.ID
	}
	noteVictim := func(f *lockOrderFixture) uint { return f.note.ID }
	tagLink := func(f *lockOrderFixture, victim uint) (string, []any, string) {
		return "INSERT INTO note_tags (note_id, tag_id) VALUES ($1, $2)", []any{f.note.ID, victim}, "SELECT count(*) FROM note_tags WHERE tag_id = ?"
	}
	noteLink := func(f *lockOrderFixture, victim uint) (string, []any, string) {
		return "INSERT INTO resource_notes (resource_id, note_id) VALUES ($1, $2)", []any{f.resource.ID, victim}, "SELECT count(*) FROM resource_notes WHERE note_id = ?"
	}
	cases := []deleteCase{
		{"DeleteNote", "notes", noteLink, noteVictim, func(f *lockOrderFixture, v uint) error { return f.ctx.DeleteNote(v) }},
		{"BulkDeleteNotes", "notes", noteLink, noteVictim, func(f *lockOrderFixture, v uint) error {
			return f.ctx.BulkDeleteNotes(&query_models.BulkQuery{ID: []uint{v}})
		}},
		{"DeleteTag", "tags", tagLink, tagVictim, func(f *lockOrderFixture, v uint) error { return f.ctx.DeleteTag(v) }},
		{"BulkDeleteTags", "tags", tagLink, tagVictim, func(f *lockOrderFixture, v uint) error {
			return f.ctx.BulkDeleteTags(&query_models.BulkQuery{ID: []uint{v}})
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newLockOrderFixture(t)
			victim := c.victim(f)
			insert, args, count := c.linkOf(f, victim)
			holder := f.hold("SELECT id FROM "+c.table+" WHERE id = $1 FOR KEY SHARE", victim)

			done := make(chan error, 1)
			go func() { done <- c.run(f, victim) }()
			f.waitBlocked(done)

			// The writer's link, committed while the delete is waiting.
			if _, err := holder.Exec(insert, args...); err != nil {
				t.Fatalf("insert the writer's link: %v", err)
			}
			if err := holder.Commit(); err != nil {
				t.Fatalf("commit the writer: %v", err)
			}
			if err := f.waitDone(done); err != nil {
				t.Fatalf("%s: %v", c.name, err)
			}

			var rows int64
			if err := f.ctx.db.Table(c.table).Where("id = ?", victim).Count(&rows).Error; err != nil {
				t.Fatalf("count victim: %v", err)
			}
			if rows != 0 {
				t.Fatalf("the %s row survived", c.table)
			}
			var links int64
			if err := f.ctx.db.Raw(count, victim).Scan(&links).Error; err != nil {
				t.Fatalf("count links: %v", err)
			}
			if links != 0 {
				t.Errorf("%d join rows outlived the deleted %s: the delete cleaned links before it locked the row", links, c.table)
			}
		})
	}
}

// R2-4, merge: the losers are locked before their links are transferred, so a
// link a writer commits to a loser lands on the winner instead of dangling.
func TestMergeTagsWaitsForAWriterOnALoserPG(t *testing.T) {
	f := newLockOrderFixture(t)
	winner := &models.Tag{Name: "lo-winner"}
	loser := &models.Tag{Name: "lo-loser"}
	for _, tag := range []*models.Tag{winner, loser} {
		if err := f.ctx.db.Create(tag).Error; err != nil {
			t.Fatalf("create tag: %v", err)
		}
	}
	holder := f.hold("SELECT id FROM tags WHERE id = $1 FOR KEY SHARE", loser.ID)

	done := make(chan error, 1)
	go func() { done <- f.ctx.MergeTags(winner.ID, []uint{loser.ID}) }()
	f.waitBlocked(done)

	if _, err := holder.Exec("INSERT INTO note_tags (note_id, tag_id) VALUES ($1, $2)", f.note.ID, loser.ID); err != nil {
		t.Fatalf("insert the writer's link: %v", err)
	}
	if err := holder.Commit(); err != nil {
		t.Fatalf("commit the writer: %v", err)
	}
	if err := f.waitDone(done); err != nil {
		t.Fatalf("MergeTags: %v", err)
	}

	var onLoser, onWinner int64
	f.ctx.db.Raw("SELECT count(*) FROM note_tags WHERE tag_id = ?", loser.ID).Scan(&onLoser)
	f.ctx.db.Raw("SELECT count(*) FROM note_tags WHERE tag_id = ?", winner.ID).Scan(&onWinner)
	if onLoser != 0 || onWinner != 1 {
		t.Errorf("links on the deleted loser = %d, on the winner = %d, want 0 and 1", onLoser, onWinner)
	}
}

// R2-5: a scalar-only resource patch must not write join rows at all. The
// resource is loaded with its notes preloaded; if one of them is deleted before
// Save, omitting only "Notes.*" still lets Save re-insert the resource_notes row.
func TestScalarResourcePatchDoesNotRecreateAJoinRowPG(t *testing.T) {
	f := newLockOrderFixture(t)
	if err := f.ctx.db.Exec("INSERT INTO resource_notes (resource_id, note_id) VALUES (?, ?)", f.resource.ID, f.note.ID).Error; err != nil {
		t.Fatalf("link: %v", err)
	}
	deleter, err := sqlx.Connect("pgx", f.dsn)
	if err != nil {
		t.Fatalf("open deleter: %v", err)
	}
	t.Cleanup(func() { deleter.Close() })

	fired := false
	const cb = "test:delete_preloaded_note"
	if err := f.ctx.db.Callback().Update().Before("gorm:update").Register(cb, func(tx *gorm.DB) {
		if tx.Statement == nil || tx.Statement.Table != "resources" || fired {
			return
		}
		fired = true
		// What DeleteNote does, committed between the preload and the Save.
		if _, err := deleter.Exec("DELETE FROM resource_notes WHERE note_id = $1", f.note.ID); err != nil {
			t.Errorf("clean links: %v", err)
		}
		if _, err := deleter.Exec("DELETE FROM notes WHERE id = $1", f.note.ID); err != nil {
			t.Errorf("delete note: %v", err)
		}
	}); err != nil {
		t.Fatalf("register callback: %v", err)
	}
	t.Cleanup(func() { _ = f.ctx.db.Callback().Update().Remove(cb) })

	q := &query_models.ResourceEditor{ID: f.resource.ID, ResourceQueryBase: query_models.ResourceQueryBase{
		Name: "lo-resource-renamed",
	}, PatchFields: map[string]bool{"name": true}}
	if _, err := f.ctx.EditResource(q); err != nil {
		t.Fatalf("EditResource: %v", err)
	}
	if !fired {
		t.Fatal("the note was never deleted between the preload and the save")
	}
	var links int64
	if err := f.ctx.db.Raw("SELECT count(*) FROM resource_notes WHERE note_id = ?", f.note.ID).Scan(&links).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if links != 0 {
		t.Errorf("the scalar patch re-inserted %d resource_notes rows for a deleted note", links)
	}
}

// R2-6: mention sync and the duplicate-upload merge append against an ID-only
// carrier, so a link already on the loaded row (to a tag deleted since) is not
// replayed.
func TestMentionSyncDoesNotReplayStaleLinksPG(t *testing.T) {
	f := newLockOrderFixture(t)
	gone := &models.Tag{Name: "lo-gone"}
	tag := &models.Tag{Name: "lo-tag"}
	for _, row := range []any{gone, tag} {
		if err := f.ctx.db.Create(row).Error; err != nil {
			t.Fatalf("create: %v", err)
		}
	}
	if err := f.ctx.db.Exec("DELETE FROM tags WHERE id = ?", gone.ID).Error; err != nil {
		t.Fatalf("delete tag: %v", err)
	}
	// The row as a caller loaded it before the delete.
	stale := &models.Resource{ID: f.resource.ID, Tags: []*models.Tag{{ID: gone.ID}}}
	stale.Description = "see @[tag:" + strconv.FormatUint(uint64(tag.ID), 10) + ":lo-tag]"
	f.ctx.syncMentionsForResource(stale)

	var onTag, onGone int64
	f.ctx.db.Raw("SELECT count(*) FROM resource_tags WHERE resource_id = ? AND tag_id = ?", f.resource.ID, tag.ID).Scan(&onTag)
	f.ctx.db.Raw("SELECT count(*) FROM resource_tags WHERE tag_id = ?", gone.ID).Scan(&onGone)
	if onTag != 1 {
		t.Errorf("the mentioned tag was not linked (%d rows)", onTag)
	}
	if onGone != 0 {
		t.Errorf("the stale link to the deleted tag was replayed (%d rows)", onGone)
	}
}
