package template_filters

import (
	"testing"

	"mahresources/models"
	"mahresources/mrql"
)

type presentationScopeResolver struct{ root uint }

func (r presentationScopeResolver) DeferredSigningKey() []byte             { return nil }
func (r presentationScopeResolver) ResolveParentScopeID(groupID uint) uint { return r.root }
func (r presentationScopeResolver) ResolveRootScopeID(groupID uint) uint   { return r.root }

// Carrier types (Category/ResourceCategory/NoteType) drive the CustomListHeader
// list-header slot. buildMetaContext must accept them, resolve global scope
// (0/0/0 — a carrier is not a group), and leave Meta empty.
func TestBuildMetaContextForCarrier(t *testing.T) {
	cases := []struct {
		name           string
		entity         any
		wantEntityType string
		wantID         uint
	}{
		{"category", &models.Category{ID: 5, Name: "Projects"}, "category", 5},
		{"resourceCategory", &models.ResourceCategory{ID: 7, Name: "Photos"}, "resource_category", 7},
		{"noteType", &models.NoteType{ID: 9, Name: "Meeting"}, "note_type", 9},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// appCtx is nil: carriers must not need DB resolution for scope.
			mctx := BuildMetaContextForEntity(tc.entity, nil)
			if mctx == nil {
				t.Fatalf("expected a meta context for carrier %s, got nil", tc.name)
			}
			if mctx.EntityType != tc.wantEntityType {
				t.Errorf("EntityType = %q, want %q", mctx.EntityType, tc.wantEntityType)
			}
			if mctx.EntityID != tc.wantID {
				t.Errorf("EntityID = %d, want %d", mctx.EntityID, tc.wantID)
			}
			// Global scope is the whole point: dashboard [mrql] must not scope to a group.
			if mctx.ScopeGroupID != 0 || mctx.ParentGroupID != 0 || mctx.RootGroupID != 0 {
				t.Errorf("scope = (%d,%d,%d), want (0,0,0)", mctx.ScopeGroupID, mctx.ParentGroupID, mctx.RootGroupID)
			}
			// Carriers carry no Meta; MetaSchema is not the carrier's own meta schema.
			if len(mctx.Meta) != 0 {
				t.Errorf("Meta = %q, want empty", string(mctx.Meta))
			}
			if mctx.MetaSchema != "" {
				t.Errorf("MetaSchema = %q, want empty", mctx.MetaSchema)
			}
			if mctx.Entity == nil {
				t.Error("Entity should be the carrier itself, got nil")
			}
		})
	}
}

func TestBuildMetaContextUsesPreloadedOwnerPresentation(t *testing.T) {
	projectCategory := &models.Category{Name: "PM Project"}
	epicCategory := &models.Category{Name: "PM Epic"}
	project := &models.Group{ID: 3, Name: "Launch", Category: projectCategory}
	projectID := project.ID
	epic := &models.Group{ID: 7, Name: "Frontend", Category: epicCategory, OwnerId: &projectID, Owner: project}
	epicID := epic.ID
	note := &models.Note{ID: 11, Name: "Ship", OwnerId: &epicID, Owner: epic}

	mctx := BuildMetaContextForEntity(note, presentationScopeResolver{root: project.ID})
	if mctx == nil {
		t.Fatal("missing meta context")
	}
	if mctx.ScopeGroupName != "Frontend" || mctx.ScopeCategoryName != "PM Epic" ||
		mctx.ParentGroupName != "Launch" || mctx.ParentCategoryName != "PM Project" {
		t.Fatalf("presentation names = %#v", mctx)
	}
}

// clampedScopeResolver answers like a group-limited principal's context whose
// scope root is root: the root's parent is unresolved.
type clampedScopeResolver struct{ root uint }

func (r clampedScopeResolver) DeferredSigningKey() []byte { return nil }
func (r clampedScopeResolver) ResolveParentScopeID(groupID uint) uint {
	if groupID == r.root {
		return mrql.UnresolvedScopeSentinel
	}
	return r.root
}
func (r clampedScopeResolver) ResolveRootScopeID(uint) uint { return r.root }

// A group's parent comes from the resolver, not the raw OwnerId, so a scope
// root does not hand its hidden parent's id to a template (#122).
func TestBuildMetaContextGroupParentComesFromTheResolver(t *testing.T) {
	hiddenParent := uint(2)
	root := &models.Group{OwnerId: &hiddenParent}
	root.ID = 3
	mctx := buildMetaContext(root, clampedScopeResolver{root: 3})
	if mctx == nil {
		t.Fatal("no meta context")
	}
	if mctx.ParentGroupID != mrql.UnresolvedScopeSentinel {
		t.Fatalf("ParentGroupID = %d, want the sentinel", mctx.ParentGroupID)
	}
}
