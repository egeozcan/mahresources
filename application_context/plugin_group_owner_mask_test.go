package application_context

import (
	"mahresources/auth"
	"testing"

	"mahresources/models"
	"mahresources/models/query_models"
)

// The plugin mah.db maps for a confined principal's scope root carry no
// owner_id, since its owner is outside the subtree (#158).
func TestPluginGroupMapsHideTheScopeRootsOwner(t *testing.T) {
	ctx := createTestContext(t)
	parent, err := ctx.CreateGroup(&query_models.GroupCreator{Name: "parent"})
	if err != nil {
		t.Fatal(err)
	}
	mine, err := ctx.CreateGroup(&query_models.GroupCreator{Name: "mine", OwnerId: parent.ID})
	if err != nil {
		t.Fatal(err)
	}
	kid, err := ctx.CreateGroup(&query_models.GroupCreator{Name: "kid", OwnerId: mine.ID})
	if err != nil {
		t.Fatal(err)
	}

	scoped := ctx.WithPrincipal(&auth.Principal{UserID: 77, Role: models.RoleGuest, ScopeGroupID: &mine.ID})
	for who, c := range map[string]*MahresourcesContext{"scoped": scoped, "admin": ctx} {
		a := &pluginDBAdapter{ctx: c}
		hidden := who == "scoped"

		got, err := a.GetGroupData(mine.ID)
		if err != nil || got == nil {
			t.Fatalf("%s get_group: %v %v", who, got, err)
		}
		if _, has := got["owner_id"]; has == hidden {
			t.Errorf("%s get_group(mine): owner_id present = %v, want %v", who, has, !hidden)
		}
		kidData, err := a.GetGroupData(kid.ID)
		if err != nil || kidData["owner_id"] != float64(mine.ID) {
			t.Errorf("%s get_group(kid): %v %v", who, kidData, err)
		}

		rows, err := a.QueryGroups(map[string]any{"limit": float64(100)})
		if err != nil {
			t.Fatal(err)
		}
		byID := map[float64]map[string]any{}
		for _, r := range rows {
			if id, ok := r["id"].(float64); ok {
				byID[id] = r
			}
		}
		root, child := byID[float64(mine.ID)], byID[float64(kid.ID)]
		if root == nil || child == nil {
			t.Fatalf("%s query_groups: root %v, child %v; want both", who, root, child)
		}
		if owner, has := root["owner_id"]; hidden && has {
			t.Errorf("scoped query_groups(mine): owner_id %v present, want absent", owner)
		} else if !hidden && owner != float64(parent.ID) {
			t.Errorf("admin query_groups(mine): owner_id %v, want %d", owner, parent.ID)
		}
		if child["owner_id"] != float64(mine.ID) {
			t.Errorf("%s query_groups(kid): owner_id %v, want %d", who, child["owner_id"], mine.ID)
		}
	}
}
