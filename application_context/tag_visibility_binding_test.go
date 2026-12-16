package application_context

import (
	"context"
	"strings"
	"sync"
	"testing"

	"mahresources/auth"
	"mahresources/models"
	"mahresources/models/query_models"

	"gorm.io/gorm"
)

// The tag routes bind the principal with WithListVisibilityPrincipal: a tag
// suggestion reads no group tree when it binds or when it matches by name, and
// a usage-ordered list is still confined to the caller's subtree (#157).
func TestTagReadsBindNoSubtreeAndStayConfined(t *testing.T) {
	ctx := createTestContextWithPlugins(t, "")
	root := models.Group{Name: "tagvis-root"}
	outside := models.Group{Name: "tagvis-outside"}
	for _, g := range []*models.Group{&root, &outside} {
		if err := ctx.db.Create(g).Error; err != nil {
			t.Fatalf("create group: %v", err)
		}
	}
	child := models.Group{Name: "tagvis-child", OwnerId: &root.ID}
	if err := ctx.db.Create(&child).Error; err != nil {
		t.Fatalf("create child: %v", err)
	}
	seen, hidden := models.Tag{Name: "tagvis-seen"}, models.Tag{Name: "tagvis-hidden"}
	for _, tg := range []*models.Tag{&seen, &hidden} {
		if err := ctx.db.Create(tg).Error; err != nil {
			t.Fatalf("create tag: %v", err)
		}
	}
	// hidden is used more, but only outside the subtree.
	for i := 0; i < 3; i++ {
		n := models.Note{Name: "tagvis-out", OwnerId: &outside.ID}
		if err := ctx.db.Create(&n).Error; err != nil {
			t.Fatalf("create note: %v", err)
		}
		if err := ctx.db.Exec("INSERT INTO note_tags (note_id, tag_id) VALUES (?, ?)", n.ID, hidden.ID).Error; err != nil {
			t.Fatalf("tag note: %v", err)
		}
	}
	in := models.Note{Name: "tagvis-in", OwnerId: &child.ID}
	if err := ctx.db.Create(&in).Error; err != nil {
		t.Fatalf("create note: %v", err)
	}
	if err := ctx.db.Exec("INSERT INTO note_tags (note_id, tag_id) VALUES (?, ?)", in.ID, seen.ID).Error; err != nil {
		t.Fatalf("tag note: %v", err)
	}

	var mu sync.Mutex
	var statements []string
	record := func(db *gorm.DB) {
		mu.Lock()
		defer mu.Unlock()
		statements = append(statements, db.Statement.SQL.String())
	}
	for _, reg := range []error{
		ctx.db.Callback().Query().After("gorm:query").Register("test:tagvis-query", record),
		ctx.db.Callback().Raw().After("gorm:raw").Register("test:tagvis-raw", record),
		ctx.db.Callback().Row().After("gorm:row").Register("test:tagvis-row", record),
	} {
		if reg != nil {
			t.Fatalf("register recorder: %v", reg)
		}
	}
	t.Cleanup(func() {
		_ = ctx.db.Callback().Query().Remove("test:tagvis-query")
		_ = ctx.db.Callback().Raw().Remove("test:tagvis-raw")
		_ = ctx.db.Callback().Row().Remove("test:tagvis-row")
	})

	p := &auth.Principal{UserID: 0, Role: models.RoleUser, ScopeGroupID: &root.ID}
	bound := ctx.WithListVisibilityPrincipal(context.Background(), p)
	if _, err := bound.GetTags(0, 10, &query_models.TagQuery{Name: "tagvis"}); err != nil {
		t.Fatalf("name-only suggestion: %v", err)
	}
	mu.Lock()
	for _, sql := range statements {
		if strings.Contains(sql, "scope_tree") || strings.Contains(strings.ToUpper(sql), "RECURSIVE") {
			t.Errorf("a name-only tag suggestion read the group tree: %s", sql)
		}
	}
	mu.Unlock()

	tags, err := bound.GetTags(0, 10, &query_models.TagQuery{Name: "tagvis", SortBy: []string{"most_used_note desc"}})
	if err != nil {
		t.Fatalf("usage-ordered tags: %v", err)
	}
	if len(tags) != 2 || tags[0].ID != seen.ID {
		names := []string{}
		for _, tg := range tags {
			names = append(names, tg.Name)
		}
		t.Fatalf("usage order = %v, want tagvis-seen first: the hidden notes were counted", names)
	}
}
