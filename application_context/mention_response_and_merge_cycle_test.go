package application_context

import (
	"fmt"
	"testing"

	"mahresources/models"
	"mahresources/models/query_models"
)

// A group saved with a valid tag mention must report that tag in the response,
// not only in a later read (#124 follow-up: the ID-only carrier wrote the link
// but the handler serialised the original object).
func TestGroupMentionAppearsInWriteResponse(t *testing.T) {
	ctx := createTestContext(t)
	tag := &models.Tag{Name: "resp-mention-tag"}
	explicit := &models.Tag{Name: "resp-explicit-tag"}
	for _, r := range []*models.Tag{tag, explicit} {
		if err := ctx.db.Create(r).Error; err != nil {
			t.Fatal(err)
		}
	}
	desc := fmt.Sprintf("see @[tag:%d:resp-mention-tag] and @[tag:%d:resp-explicit-tag] and @[tag:99999:ghost]", tag.ID, explicit.ID)

	created, err := ctx.CreateGroup(&query_models.GroupCreator{Name: "mention-resp", Description: desc, Tags: []uint{explicit.ID}})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if len(created.Tags) != 2 {
		t.Fatalf("create response has %d tags, want 2 (explicit link kept, mention merged once)", len(created.Tags))
	}
	got := map[uint]bool{}
	for _, tg := range created.Tags {
		got[tg.ID] = true
	}
	if !got[tag.ID] || !got[explicit.ID] {
		t.Errorf("response tag ids = %v, want %d and %d", got, tag.ID, explicit.ID)
	}
	var read models.Group
	if err := ctx.db.Preload("Tags").First(&read, created.ID).Error; err != nil || len(read.Tags) != 2 {
		t.Fatalf("read tags = %d (err %v), want 2", len(read.Tags), err)
	}

	edit := &query_models.GroupEditor{GroupCreator: query_models.GroupCreator{Name: "mention-resp", Description: desc, Tags: []uint{explicit.ID}}}
	edit.ID = created.ID
	updated, err := ctx.UpdateGroup(edit)
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if len(updated.Tags) != 2 {
		t.Fatalf("update response has %d tags, want 2", len(updated.Tags))
	}
}

func TestResourceMentionAppearsInWriteResponse(t *testing.T) {
	ctx := createTestContext(t)
	tag := &models.Tag{Name: "res-mention-tag"}
	res := &models.Resource{Name: "res-mention"}
	for _, r := range []any{tag, res} {
		if err := ctx.db.Create(r).Error; err != nil {
			t.Fatal(err)
		}
	}
	desc := fmt.Sprintf("@[tag:%d:res-mention-tag]", tag.ID)
	ed := &query_models.ResourceEditor{ResourceQueryBase: query_models.ResourceQueryBase{Name: "res-mention", Description: desc}}
	ed.ID = res.ID
	out, err := ctx.EditResource(ed)
	if err != nil {
		t.Fatalf("edit: %v", err)
	}
	if len(out.Tags) != 1 || out.Tags[0].ID != tag.ID {
		t.Fatalf("edit response tags = %+v, want the mentioned tag", out.Tags)
	}
	var read models.Resource
	if err := ctx.db.Preload("Tags").First(&read, res.ID).Error; err != nil || len(read.Tags) != 1 {
		t.Fatalf("read tags = %d (err %v), want 1", len(read.Tags), err)
	}
}

// Merging a group into the scope root of a pre-existing two-node ownership
// cycle must be refused: the heir would be the winner and the cycle break would
// write winner.owner_id = winner.
func TestScopedMergeRefusesCyclicAncestry(t *testing.T) {
	ctx := createTestContextWithPlugins(t, t.TempDir())
	s := &models.Group{Name: "S"}
	l := &models.Group{Name: "L"}
	for _, g := range []*models.Group{s, l} {
		if err := ctx.db.Create(g).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := ctx.db.Model(&models.Group{}).Where("id = ?", s.ID).Update("owner_id", l.ID).Error; err != nil {
		t.Fatal(err)
	}
	if err := ctx.db.Model(&models.Group{}).Where("id = ?", l.ID).Update("owner_id", s.ID).Error; err != nil {
		t.Fatal(err)
	}
	principal := accountPrincipal(t, ctx, "cyclemerge", models.RoleUser, &s.ID)

	if err := ctx.WithPrincipal(principal).MergeGroups(s.ID, []uint{l.ID}); err == nil {
		t.Fatal("merge over a cyclic ancestry succeeded")
	}
	var gs, gl models.Group
	if err := ctx.db.First(&gs, s.ID).Error; err != nil {
		t.Fatalf("winner gone: %v", err)
	}
	if err := ctx.db.First(&gl, l.ID).Error; err != nil {
		t.Fatalf("loser deleted despite the refusal: %v", err)
	}
	if gs.OwnerId == nil || *gs.OwnerId != l.ID || gl.OwnerId == nil || *gl.OwnerId != s.ID {
		t.Fatalf("ownership changed by a refused merge: S.owner=%v L.owner=%v", gs.OwnerId, gl.OwnerId)
	}
}

// Cloning keeps the tags, notes, resources and related groups of the original
// even though Save no longer upserts them.
func TestDuplicateGroupKeepsAssociations(t *testing.T) {
	ctx := createTestContext(t)
	tag := &models.Tag{Name: "dup-tag"}
	note := &models.Note{Name: "dup-note"}
	res := &models.Resource{Name: "dup-res"}
	other := &models.Group{Name: "dup-other"}
	for _, r := range []any{tag, note, res, other} {
		if err := ctx.db.Create(r).Error; err != nil {
			t.Fatal(err)
		}
	}
	orig := &models.Group{Name: "dup-orig", Tags: []*models.Tag{tag}, RelatedNotes: []*models.Note{note},
		RelatedResources: []*models.Resource{res}, RelatedGroups: []*models.Group{other}}
	if err := ctx.db.Omit("Tags.*", "RelatedNotes.*", "RelatedResources.*", "RelatedGroups.*").Create(orig).Error; err != nil {
		t.Fatal(err)
	}
	clone, err := ctx.DuplicateGroup(orig.ID)
	if err != nil {
		t.Fatalf("duplicate: %v", err)
	}
	var got models.Group
	if err := ctx.db.Preload("Tags").Preload("RelatedNotes").Preload("RelatedResources").Preload("RelatedGroups").First(&got, clone.ID).Error; err != nil {
		t.Fatal(err)
	}
	if len(got.Tags) != 1 || len(got.RelatedNotes) != 1 || len(got.RelatedResources) != 1 || len(got.RelatedGroups) != 1 {
		t.Fatalf("clone associations = %d/%d/%d/%d, want 1 each", len(got.Tags), len(got.RelatedNotes), len(got.RelatedResources), len(got.RelatedGroups))
	}
}

// A scoped delete of C in a two-node legacy cycle (R scope root, C its child,
// each owning the other) would choose R as heir and reparent R to itself.
func TestScopedDeleteRefusesCyclicHeir(t *testing.T) {
	for _, bulk := range []bool{false, true} {
		t.Run(map[bool]string{false: "single", true: "bulk"}[bulk], func(t *testing.T) {
			ctx := createTestContextWithPlugins(t, t.TempDir())
			r := &models.Group{Name: "R"}
			c := &models.Group{Name: "C"}
			for _, g := range []*models.Group{r, c} {
				if err := ctx.db.Create(g).Error; err != nil {
					t.Fatal(err)
				}
			}
			if err := ctx.db.Model(&models.Group{}).Where("id = ?", c.ID).Update("owner_id", r.ID).Error; err != nil {
				t.Fatal(err)
			}
			if err := ctx.db.Model(&models.Group{}).Where("id = ?", r.ID).Update("owner_id", c.ID).Error; err != nil {
				t.Fatal(err)
			}
			scoped := ctx.WithPrincipal(accountPrincipal(t, ctx, "cycledel", models.RoleUser, &r.ID))
			var err error
			if bulk {
				err = scoped.BulkDeleteGroups(&query_models.BulkQuery{ID: []uint{c.ID}})
			} else {
				err = scoped.DeleteGroup(c.ID)
			}
			if err == nil {
				t.Fatal("scoped delete over a cyclic ancestry succeeded")
			}
			var gr, gc models.Group
			if err := ctx.db.First(&gr, r.ID).Error; err != nil {
				t.Fatal(err)
			}
			if err := ctx.db.First(&gc, c.ID).Error; err != nil {
				t.Fatalf("C deleted despite the refusal: %v", err)
			}
			if gr.OwnerId == nil || *gr.OwnerId != c.ID {
				t.Fatalf("R.owner = %v after a refused delete, want C", gr.OwnerId)
			}
		})
	}
}

// A mention merged into the response is an id-only stub: the linked group may
// have left the caller's subtree, and its current fields must not be loaded.
func TestGroupMentionResponseCarriesIDOnlyStubs(t *testing.T) {
	ctx := createTestContext(t)
	far := &models.Group{Name: "far", Description: "secret far description"}
	if err := ctx.db.Create(far).Error; err != nil {
		t.Fatal(err)
	}
	desc := fmt.Sprintf("see @[group:%d:far]", far.ID)
	created, err := ctx.CreateGroup(&query_models.GroupCreator{Name: "stub-resp", Description: desc})
	if err != nil {
		t.Fatal(err)
	}
	if len(created.RelatedGroups) != 1 || created.RelatedGroups[0].ID != far.ID {
		t.Fatalf("related groups = %+v, want the mentioned id", created.RelatedGroups)
	}
	if g := created.RelatedGroups[0]; g.Description != "" || g.Name != "" {
		t.Fatalf("response carries the far group's fields: %+v", g)
	}
}
