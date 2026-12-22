package application_context

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"mahresources/auth"
	"mahresources/models"
	"mahresources/shortcodes"
)

// Shared with gallery_template_context_pg_test.go: each run* body is run on
// both databases.

type galleryWorld struct {
	*linksWorld
	base time.Time
}

func newGalleryWorld(t *testing.T, ctx *MahresourcesContext) *galleryWorld {
	return &galleryWorld{linksWorld: newLinksWorld(t, ctx), base: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}
}

// file creates a resource day days after the base date.
func (w *galleryWorld) file(t *testing.T, name, contentType string, owner *models.Group, day int) *models.Resource {
	t.Helper()
	r := &models.Resource{Name: name, Hash: "h-" + name, Location: name, ContentType: contentType, Width: 40, Height: 30,
		ResourceCategoryId: w.resCat.ID, CreatedAt: w.base.AddDate(0, 0, day)}
	if owner != nil {
		r.OwnerId = &owner.ID
	}
	if err := w.ctx.db.Create(r).Error; err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
	return r
}

func (w *galleryWorld) linkToGroup(t *testing.T, g *models.Group, r *models.Resource) {
	w.link(t, "groups_related_resources", "group_id", "resource_id", g.ID, r.ID)
}

func (w *galleryWorld) linkToNote(t *testing.T, n *models.Note, r *models.Resource) {
	w.link(t, "resource_notes", "resource_id", "note_id", r.ID, n.ID)
}

// gallery lists and renders the answer as "name name/total".
func gallery(t *testing.T, ctx *MahresourcesContext, typ string, id uint, limit int) string {
	t.Helper()
	images, total, err := ctx.ListGalleryImagesForTemplate(context.Background(), shortcodes.GalleryRequest{EntityType: typ, EntityID: id, Limit: limit})
	if err != nil {
		t.Fatalf("%s %d: %v", typ, id, err)
	}
	names := make([]string, len(images))
	for i, img := range images {
		names[i] = img.Name
	}
	return fmt.Sprintf("%s/%d", strings.Join(names, " "), total)
}

func TestGalleryImagesForTemplateListing(t *testing.T) {
	runGalleryImagesForTemplateListing(t, createTestContextWithPlugins(t, t.TempDir()))
}

func runGalleryImagesForTemplateListing(t *testing.T, ctx *MahresourcesContext) {
	w := newGalleryWorld(t, ctx)
	sub := &models.Group{Name: "sub", OwnerId: &w.gIn2.ID}
	if err := ctx.db.Create(sub).Error; err != nil {
		t.Fatal(err)
	}
	w.file(t, "owned-old", "image/png", w.gIn2, 1)
	w.file(t, "owned-doc", "application/pdf", w.gIn2, 9)
	both := w.file(t, "both", "image/jpeg", w.gIn2, 3)
	linked := w.file(t, "linked-new", "image/svg+xml", w.gOut, 4)
	tieA := w.file(t, "tie-a", "image/png", w.gOut, 2)
	tieB := w.file(t, "tie-b", "image/png", w.gIn2, 2)
	linkedDoc := w.file(t, "linked-doc", "text/plain", w.gOut, 8)
	unowned := w.file(t, "unowned", "image/png", nil, 0)
	w.file(t, "in-subgroup", "image/png", sub, 7)
	for _, r := range []*models.Resource{both, linked, tieA, linkedDoc, unowned} {
		w.linkToGroup(t, w.gIn2, r)
	}

	// Owned and linked, images only, "both" once, newest first, the higher
	// ID first on a tie.
	if got, want := gallery(t, ctx, "group", w.gIn2.ID, 12), "linked-new both tie-b tie-a owned-old unowned/6"; got != want {
		t.Errorf("group = %s, want %s", got, want)
	}
	if tieA.ID > tieB.ID {
		t.Fatal("the tie is not decided by ID")
	}
	for limit, want := range map[int]string{1: "linked-new/6", 2: "linked-new both/6", 5: "linked-new both tie-b tie-a owned-old/6", 6: "linked-new both tie-b tie-a owned-old unowned/6"} {
		if got := gallery(t, ctx, "group", w.gIn2.ID, limit); got != want {
			t.Errorf("limit %d = %s, want %s", limit, got, want)
		}
	}

	for _, r := range []*models.Resource{tieA, linkedDoc, linked} {
		w.linkToNote(t, w.note, r)
	}
	// newLinksWorld links two files that are not images to this note too.
	if got, want := gallery(t, ctx, "note", w.note.ID, 12), "linked-new tie-a/2"; got != want {
		t.Errorf("note = %s, want %s", got, want)
	}
	if got := gallery(t, ctx, "group", w.gOut.ID, 1); got != "linked-new/2" {
		t.Errorf("a group with owned images only = %s", got)
	}
	if got := gallery(t, ctx, "group", w.root.ID, 12); got != "/0" {
		t.Errorf("a group with no image = %s", got)
	}

	images, _, err := ctx.ListGalleryImagesForTemplate(context.Background(), shortcodes.GalleryRequest{EntityType: "group", EntityID: w.gIn2.ID, Limit: 1})
	want := shortcodes.GalleryImage{ID: linked.ID, Name: "linked-new", Hash: "h-linked-new", ContentType: "image/svg+xml", Width: 40, Height: 30}
	if err != nil || len(images) != 1 || images[0] != want {
		t.Errorf("fields = %+v, %v; want %+v", images, err, want)
	}

	if _, _, err := ctx.ListGalleryImagesForTemplate(context.Background(), shortcodes.GalleryRequest{EntityType: "resource", EntityID: linked.ID, Limit: 1}); err == nil {
		t.Error("a resource has no images of its own")
	}
}

func TestGalleryImagesForTemplateScope(t *testing.T) {
	runGalleryImagesForTemplateScope(t, createTestContextWithPlugins(t, t.TempDir()))
}

func runGalleryImagesForTemplateScope(t *testing.T, ctx *MahresourcesContext) {
	w := newGalleryWorld(t, ctx)
	guest := w.guest()
	inside := w.file(t, "inside", "image/png", w.gIn2, 1)
	owned := w.file(t, "owned", "image/png", w.gIn, 2)
	unowned := w.file(t, "unowned", "image/png", nil, 20)
	for i := 0; i < 5; i++ {
		// Newer than everything visible: hidden rows must not use up the limit
		// or show in the total.
		hidden := w.file(t, fmt.Sprintf("hidden-%d", i), "image/png", w.gOut, 10+i)
		w.linkToGroup(t, w.gIn, hidden)
		w.linkToNote(t, w.note, hidden)
	}
	for _, r := range []*models.Resource{inside, unowned} {
		w.linkToGroup(t, w.gIn, r)
		w.linkToNote(t, w.note, r)
		w.linkToNote(t, w.nOut, r)
		w.linkToGroup(t, w.gOut, r)
	}

	for _, tc := range []struct {
		typ          string
		id           uint
		guest, admin string
	}{
		{"group", w.gIn.ID, "owned/2", "unowned/8"},
		{"note", w.note.ID, "inside/1", "unowned/7"},
		// Carriers outside the subtree have nothing to say, not even about an
		// image the viewer could see elsewhere.
		{"group", w.gOut.ID, "/0", "unowned/7"},
		{"note", w.nOut.ID, "/0", "unowned/2"},
	} {
		if got := gallery(t, guest, tc.typ, tc.id, 1); got != tc.guest {
			t.Errorf("guest %s %d = %s, want %s", tc.typ, tc.id, got, tc.guest)
		}
		if got := gallery(t, ctx, tc.typ, tc.id, 1); got != tc.admin {
			t.Errorf("control: admin %s %d = %s, want %s", tc.typ, tc.id, got, tc.admin)
		}
	}
	if got := gallery(t, guest, "group", w.gIn.ID, 12); got != "owned inside/2" {
		t.Errorf("guest sees %s", got)
	}

	// Moved out of the subtree, an owned image leaves the gallery. A fresh model
	// keeps GORM from writing the new owner through owned's pointer to w.gIn.ID.
	if err := ctx.db.Model(&models.Resource{ID: owned.ID}).Update("owner_id", w.gOut.ID).Error; err != nil {
		t.Fatal(err)
	}
	if got := gallery(t, guest, "group", w.gIn.ID, 12); got != "inside/1" {
		t.Errorf("after the move the guest sees %s", got)
	}
}

// A confined principal bound for MRQL only has no scope on the handle: the
// listing must refuse rather than read unscoped.
func TestGalleryImagesForTemplateFailClosed(t *testing.T) {
	ctx := createTestContextWithPlugins(t, t.TempDir())
	w := newGalleryWorld(t, ctx)
	w.linkToNote(t, w.note, w.file(t, "a", "image/png", w.gIn, 1))
	mrqlOnly := ctx.WithMRQLPrincipal(context.Background(), &auth.Principal{Role: models.RoleGuest, ScopeGroupID: &w.root.ID})
	for typ, id := range map[string]uint{"group": w.gIn.ID, "note": w.note.ID} {
		images, _, err := mrqlOnly.ListGalleryImagesForTemplate(context.Background(), shortcodes.GalleryRequest{EntityType: typ, EntityID: id, Limit: 5})
		if !errors.Is(err, shortcodes.ErrRelationsUnavailable) || len(images) != 0 {
			t.Errorf("%s: %v, %v; want ErrRelationsUnavailable", typ, images, err)
		}
	}
	admin := ctx.WithMRQLPrincipal(context.Background(), &auth.Principal{Role: models.RoleAdmin})
	if got := gallery(t, admin, "group", w.gIn.ID, 5); got != "a/1" {
		t.Errorf("control: admin = %s", got)
	}
}

func TestGalleryImagesForTemplateHonoursTheRequestContext(t *testing.T) {
	ctx := createTestContextWithPlugins(t, t.TempDir())
	w := newGalleryWorld(t, ctx)
	done, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := ctx.ListGalleryImagesForTemplate(done, shortcodes.GalleryRequest{EntityType: "group", EntityID: w.gIn.ID, Limit: 5}); err == nil {
		t.Error("a cancelled request must not be answered")
	}
}

func TestGalleryImagesForTemplateTotalIsCapped(t *testing.T) {
	runGalleryImagesForTemplateTotalIsCapped(t, createTestContextWithPlugins(t, t.TempDir()))
}

func runGalleryImagesForTemplateTotalIsCapped(t *testing.T, ctx *MahresourcesContext) {
	w := newGalleryWorld(t, ctx)
	add := func(owner *models.Group, n int) {
		t.Helper()
		rows := make([]models.Resource, n)
		for i := range rows {
			rows[i] = models.Resource{Name: "bulk", ContentType: "image/png", OwnerId: &owner.ID, ResourceCategoryId: w.resCat.ID, CreatedAt: w.base}
		}
		if err := ctx.db.CreateInBatches(rows, 200).Error; err != nil {
			t.Fatal(err)
		}
	}
	total := func() int64 {
		t.Helper()
		_, n, err := ctx.ListGalleryImagesForTemplate(context.Background(), shortcodes.GalleryRequest{EntityType: "group", EntityID: w.gIn2.ID, Limit: 3})
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	add(w.gIn2, shortcodes.GalleryTotalCap)
	if n := total(); n != shortcodes.GalleryTotalCap {
		t.Errorf("total = %d, want exactly %d", n, shortcodes.GalleryTotalCap)
	}
	add(w.gIn2, 500)
	if n := total(); n != shortcodes.GalleryTotalCap+1 {
		t.Errorf("total = %d, want the cap plus one", n)
	}
}

// An allow-list past either driver's bind limit is one JSON parameter.
func TestGalleryImagesForTemplateLargeAllowList(t *testing.T) {
	runGalleryImagesForTemplateLargeAllowList(t, createTestContextWithPlugins(t, t.TempDir()), 40000)
}

func runGalleryImagesForTemplateLargeAllowList(t *testing.T, ctx *MahresourcesContext, size int) {
	w := newGalleryWorld(t, ctx)
	allowed := make([]uint, 0, size+2)
	for i := 0; i < size; i++ {
		allowed = append(allowed, uint(1_000_000+i))
	}
	allowed = append(allowed, w.root.ID, w.gIn.ID)
	big := ctx.WithPrincipal(&auth.Principal{Role: models.RoleGuest, ScopeGroupID: &w.root.ID})
	big.db = big.db.WithContext(context.WithValue(big.db.Statement.Context, scopeCtxKey{}, &scopeFilter{allowed: allowed}))
	in := w.file(t, "in", "image/png", w.gIn, 1)
	out := w.file(t, "out", "image/png", w.gOut, 2)
	for _, r := range []*models.Resource{in, out} {
		w.linkToGroup(t, w.gIn, r)
		w.linkToNote(t, w.note, r)
	}
	for typ, id := range map[string]uint{"group": w.gIn.ID, "note": w.note.ID} {
		if got := gallery(t, big, typ, id, 5); got != "in/1" {
			t.Errorf("%s = %s, want in/1", typ, got)
		}
	}
}

// Owned images come off the owner and creation-date index and linked ones off
// the junction's index, never from a scan of either table.
func TestGalleryImagesForTemplateUseIndexes(t *testing.T) {
	ctx := createTestContextWithPlugins(t, t.TempDir())
	if err := models.EnsureSupplementalIndexes(ctx.db); err != nil {
		t.Fatal(err)
	}
	if err := models.EnsureResourceListIndexes(ctx.db); err != nil {
		t.Fatal(err)
	}
	for _, typ := range []string{"group", "note"} {
		for _, scope := range []*scopeFilter{nil, {allowed: []uint{7, 8, 9}}} {
			sql, args := galleryQuery(ctx.db, shortcodes.GalleryRequest{EntityType: typ, EntityID: 7}, 12, scope)
			plan := sqliteQueryPlan(t, ctx.db, ctx.db.ToSQL(func(tx *gorm.DB) *gorm.DB { return tx.Raw(sql, args...).Scan(&[]galleryRow{}) }))
			if typ == "group" {
				// The count needs no order, so any index on the owner serves it.
				if !strings.Contains(plan, "SEARCH r USING INDEX idx_resources_owner_created (owner_id=?)") {
					t.Errorf("group (scoped=%v): owned images are not read by owner and date:\n%s", scope != nil, plan)
				}
				if n := strings.Count(plan, "SEARCH r USING INDEX idx_resources_owner"); n != 2 {
					t.Errorf("%s (scoped=%v): %d of 2 owned reads use the owner index:\n%s", typ, scope != nil, n, plan)
				}
			}
			if n := strings.Count(plan, "SEARCH j USING"); n != 2 {
				t.Errorf("%s (scoped=%v): %d of 2 linked reads search the junction:\n%s", typ, scope != nil, n, plan)
			}
			if n := strings.Count(plan, "SEARCH r USING INTEGER PRIMARY KEY"); n != 2 {
				t.Errorf("%s (scoped=%v): %d of 2 linked reads look resources up by ID:\n%s", typ, scope != nil, n, plan)
			}
			for _, bad := range []string{"SCAN r\n", "SCAN j\n", "SCAN res\n", "SCAN r USING", "SCAN j USING"} {
				if strings.Contains(plan, bad) {
					t.Errorf("%s (scoped=%v) scans a table (%s):\n%s", typ, scope != nil, strings.TrimSpace(bad), plan)
				}
			}
		}
	}
}
