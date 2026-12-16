//go:build postgres && json1 && fts5

package application_context

import (
	"sync"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
	"gorm.io/gorm"

	"mahresources/models"
	"mahresources/models/query_models"
)

// #124: GORM's Association.Append/Replace upserts its target, so on Postgres
// READ COMMITTED a delete committing between a writer's validation and its
// association write resurrected the row as a blank stub carrying only its id.
// The writers now link through appendLinks, which writes the join rows only.
//
// Each case injects the delete from a second connection at the moment the
// writer's association write starts (a Before("gorm:create") callback on the
// victim's table, which only a stub upsert reaches, or on the join-table
// insert), lets it commit, and then requires that the row stays deleted.
func TestAssociationWritersDoNotResurrectADeletedTarget_Postgres(t *testing.T) {
	type fixture struct {
		ctx      *MahresourcesContext
		owner    *models.Group
		resource *models.Resource
		note     *models.Note
		group    *models.Group
	}
	type racedCase struct {
		table  string // the victim's table
		scoped bool   // run the writer as a user confined to the owner group
		write  func(f *fixture, ctx *MahresourcesContext, victim uint) error
	}
	cases := map[string]racedCase{
		"EditResource groups": {"groups", false, func(f *fixture, ctx *MahresourcesContext, v uint) error {
			_, err := ctx.EditResource(&query_models.ResourceEditor{ID: f.resource.ID, ResourceQueryBase: query_models.ResourceQueryBase{Name: "r", OwnerId: f.owner.ID, Groups: []uint{v}}})
			return err
		}},
		"EditResource groups, scoped": {"groups", true, func(f *fixture, ctx *MahresourcesContext, v uint) error {
			_, err := ctx.EditResource(&query_models.ResourceEditor{ID: f.resource.ID, ResourceQueryBase: query_models.ResourceQueryBase{Name: "r", OwnerId: f.owner.ID, Groups: []uint{v}}})
			return err
		}},
		"EditResource tags": {"tags", false, func(f *fixture, ctx *MahresourcesContext, v uint) error {
			_, err := ctx.EditResource(&query_models.ResourceEditor{ID: f.resource.ID, ResourceQueryBase: query_models.ResourceQueryBase{Name: "r", OwnerId: f.owner.ID, Tags: []uint{v}}})
			return err
		}},
		"CreateOrUpdateNote groups": {"groups", false, func(f *fixture, ctx *MahresourcesContext, v uint) error {
			_, err := ctx.CreateOrUpdateNote(&query_models.NoteEditor{ID: f.note.ID, NoteCreator: query_models.NoteCreator{Name: "n", OwnerId: f.owner.ID, Groups: []uint{v}}})
			return err
		}},
		"CreateOrUpdateNote tags": {"tags", false, func(f *fixture, ctx *MahresourcesContext, v uint) error {
			_, err := ctx.CreateOrUpdateNote(&query_models.NoteEditor{ID: f.note.ID, NoteCreator: query_models.NoteCreator{Name: "n", OwnerId: f.owner.ID, Tags: []uint{v}}})
			return err
		}},
		"CreateGroup related groups": {"groups", false, func(f *fixture, ctx *MahresourcesContext, v uint) error {
			_, err := ctx.CreateGroup(&query_models.GroupCreator{Name: "new", OwnerId: f.owner.ID, Groups: []uint{v}})
			return err
		}},
		"CreateGroup tags": {"tags", false, func(f *fixture, ctx *MahresourcesContext, v uint) error {
			_, err := ctx.CreateGroup(&query_models.GroupCreator{Name: "new", OwnerId: f.owner.ID, Tags: []uint{v}})
			return err
		}},
		"UpdateGroup related groups": {"groups", false, func(f *fixture, ctx *MahresourcesContext, v uint) error {
			ed := query_models.GroupEditor{ID: f.group.ID}
			ed.Name, ed.OwnerId, ed.Groups = "g", f.owner.ID, []uint{v}
			_, err := ctx.UpdateGroup(&ed)
			return err
		}},
		"UpdateGroup tags": {"tags", false, func(f *fixture, ctx *MahresourcesContext, v uint) error {
			ed := query_models.GroupEditor{ID: f.group.ID}
			ed.Name, ed.OwnerId, ed.Tags = "g", f.owner.ID, []uint{v}
			_, err := ctx.UpdateGroup(&ed)
			return err
		}},
		"AddGroupsToNote": {"groups", false, func(f *fixture, ctx *MahresourcesContext, v uint) error {
			return ctx.AddGroupsToNote(f.note.ID, []uint{v})
		}},
		"AddTagsToNote": {"tags", false, func(f *fixture, ctx *MahresourcesContext, v uint) error {
			return ctx.AddTagsToNote(f.note.ID, []uint{v})
		}},
		"AddResourcesToNote": {"resources", false, func(f *fixture, ctx *MahresourcesContext, v uint) error {
			return ctx.AddResourcesToNote(f.note.ID, []uint{v})
		}},
		"DuplicateGroup tags": {"tags", false, func(f *fixture, ctx *MahresourcesContext, v uint) error {
			return duplicateGroupLinkedTo(f.group.ID, ctx, "group_tags", "tag_id", v)
		}},
		"DuplicateGroup related groups": {"groups", false, func(f *fixture, ctx *MahresourcesContext, v uint) error {
			return duplicateGroupLinkedTo(f.group.ID, ctx, "group_related_groups", "related_group_id", v)
		}},
		"DuplicateGroup related notes": {"notes", false, func(f *fixture, ctx *MahresourcesContext, v uint) error {
			return duplicateGroupLinkedTo(f.group.ID, ctx, "groups_related_notes", "note_id", v)
		}},
		"DuplicateGroup related resources": {"resources", false, func(f *fixture, ctx *MahresourcesContext, v uint) error {
			return duplicateGroupLinkedTo(f.group.ID, ctx, "groups_related_resources", "resource_id", v)
		}},
		"EditResource notes": {"notes", false, func(f *fixture, ctx *MahresourcesContext, v uint) error {
			_, err := ctx.EditResource(&query_models.ResourceEditor{ID: f.resource.ID, ResourceQueryBase: query_models.ResourceQueryBase{Name: "r", OwnerId: f.owner.ID, Notes: []uint{v}}})
			return err
		}},
		"CreateOrUpdateNote resources": {"resources", false, func(f *fixture, ctx *MahresourcesContext, v uint) error {
			_, err := ctx.CreateOrUpdateNote(&query_models.NoteEditor{ID: f.note.ID, NoteCreator: query_models.NoteCreator{Name: "n", OwnerId: f.owner.ID, Resources: []uint{v}}})
			return err
		}},
	}

	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			ctx, dsn := newMassEditPGContextWithDSN(t)
			f := &fixture{ctx: ctx, owner: &models.Group{Name: "owner"}}
			if err := ctx.db.Create(f.owner).Error; err != nil {
				t.Fatalf("create owner: %v", err)
			}
			ownerID := f.owner.ID
			f.resource = &models.Resource{Name: "r", OwnerId: &ownerID}
			f.note = &models.Note{Name: "n", OwnerId: &ownerID}
			f.group = &models.Group{Name: "g", OwnerId: &ownerID}
			for _, row := range []any{f.resource, f.note, f.group} {
				if err := ctx.db.Create(row).Error; err != nil {
					t.Fatalf("create %T: %v", row, err)
				}
			}
			var victim uint
			switch c.table {
			case "groups":
				v := &models.Group{Name: "victim", OwnerId: &ownerID}
				if err := ctx.db.Create(v).Error; err != nil {
					t.Fatalf("create victim: %v", err)
				}
				victim = v.ID
			case "tags":
				v := &models.Tag{Name: "victim"}
				if err := ctx.db.Create(v).Error; err != nil {
					t.Fatalf("create victim: %v", err)
				}
				victim = v.ID
			case "notes":
				v := &models.Note{Name: "victim", OwnerId: &ownerID}
				if err := ctx.db.Create(v).Error; err != nil {
					t.Fatalf("create victim: %v", err)
				}
				victim = v.ID
			case "resources":
				v := &models.Resource{Name: "victim", OwnerId: &ownerID}
				if err := ctx.db.Create(v).Error; err != nil {
					t.Fatalf("create victim: %v", err)
				}
				victim = v.ID
			default:
				t.Fatalf("unknown victim table %q", c.table)
			}
			writer := ctx
			if c.scoped {
				writer = ctx.WithPrincipal(accountPrincipal(t, ctx, "race", models.RoleUser, &ownerID))
			}

			deleter, err := sqlx.Connect("pgx", dsn)
			if err != nil {
				t.Fatalf("open deleter connection: %v", err)
			}
			t.Cleanup(func() { deleter.Close() })

			var once sync.Once
			var fired, deleteTimedOut bool
			var deleteErr error
			deleteDone := make(chan struct{})
			callback := "test:delete_validated_" + c.table
			if err := ctx.db.Callback().Create().Before("gorm:create").Register(callback, func(tx *gorm.DB) {
				if tx.Statement == nil {
					return
				}
				// The victim's own stub upsert (a writer still upserting its
				// targets), or the join-table insert appendLinks issues. Entity
				// tables other than the victim's never match.
				switch tx.Statement.Table {
				case c.table:
				case "groups", "tags", "notes", "resources":
					return
				}
				if _, upsert := tx.Statement.Clauses["ON CONFLICT"]; !upsert {
					return
				}
				once.Do(func() {
					fired = true
					go func() {
						defer close(deleteDone)
						_, deleteErr = deleter.Exec("DELETE FROM "+c.table+" WHERE id = $1", victim)
					}()
					select {
					case <-deleteDone:
					case <-time.After(10 * time.Second):
						// The delete did not commit before the writer went on, so
						// the interleaving this case needs never happened.
						deleteTimedOut = true
					}
				})
			}); err != nil {
				t.Fatalf("register callback: %v", err)
			}
			t.Cleanup(func() { _ = ctx.db.Callback().Create().Remove(callback) })

			writeErr := c.write(f, writer, victim)

			if !fired {
				t.Fatalf("the delete was never injected (write err: %v), so nothing was raced", writeErr)
			}
			<-deleteDone
			if deleteTimedOut {
				t.Fatalf("the injected delete did not commit before the write continued (write err: %v), so the race was not forced", writeErr)
			}
			if deleteErr != nil {
				t.Fatalf("the injected delete failed: %v", deleteErr)
			}
			if writeErr != nil {
				t.Fatalf("the writer failed: %v", writeErr)
			}
			var n int64
			if err := ctx.db.Table(c.table).Where("id = ?", victim).Count(&n).Error; err != nil {
				t.Fatalf("count victim: %v", err)
			}
			if n != 0 {
				t.Fatalf("%s row %d was resurrected by the association write", c.table, victim)
			}
		})
	}
}

// duplicateGroupLinkedTo links f.group to the victim straight in SQL (no GORM
// create callback, so the injected delete does not fire early), then clones it.
// The clone's preload sees the victim; the delete lands before its write.
func duplicateGroupLinkedTo(groupID uint, ctx *MahresourcesContext, table, col string, victim uint) error {
	if err := ctx.db.Exec("INSERT INTO "+table+" (group_id, "+col+") VALUES (?, ?)", groupID, victim).Error; err != nil {
		return err
	}
	_, err := ctx.DuplicateGroup(groupID)
	return err
}
