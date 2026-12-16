package api_tests

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"mahresources/models"
)

// #105, the group side of scoped_update_spares_unseen_test.go: a group-limited
// user saving a group it can see must not drop its related-group links to
// groups outside the subtree. The handler rebuilds an omitted Groups list from
// the caller's scoped read, and UpdateGroup replaced the whole association.
func TestScopedGroupUpdateSparesUnseenRelatedGroups(t *testing.T) {
	checkScopedGroupUpdateSparesUnseen(t, setupAuthEnv(t))
}

func checkScopedGroupUpdateSparesUnseen(t *testing.T, tc *TestContext) {
	t.Helper()
	root := &models.Group{Name: "sg-root"}
	tc.DB.Create(root)
	outside := &models.Group{Name: "sg-outside"}
	tc.DB.Create(outside)
	group := &models.Group{Name: "sg-group", OwnerId: &root.ID}
	tc.DB.Create(group)
	visible := &models.Group{Name: "sg-visible", OwnerId: &root.ID}
	tc.DB.Create(visible)
	const danglingID = 1_000_000
	for _, far := range []uint{outside.ID, visible.ID, danglingID} {
		tc.DB.Exec("INSERT INTO group_related_groups (group_id, related_group_id) VALUES (?, ?)", group.ID, far)
	}

	bearer := scopedUserBearer(t, tc, root.ID)
	h := map[string]string{"Accept": "application/json", "Content-Type": "application/json", "Authorization": bearer}
	post := func(body string) {
		t.Helper()
		rr := doReq(tc, http.MethodPost, "/v1/group", h, nil, strings.NewReader(body))
		if rr.Code != http.StatusOK {
			t.Fatalf("scoped group update %s = %d %s", body, rr.Code, rr.Body.String())
		}
	}
	related := func(far uint) int64 {
		return linkCount(tc, "group_related_groups", "group_id", group.ID, "related_group_id", far)
	}

	post(`{"ID":` + fmt.Sprint(group.ID) + `,"Name":"sg-renamed"}`)
	if n := related(outside.ID); n != 1 {
		t.Errorf("a rename deleted the link to an unseen group (%d rows)", n)
	}
	if n := related(visible.ID); n != 1 {
		t.Errorf("a rename deleted the link to a visible group (%d rows)", n)
	}

	// An explicit replacement still replaces what the caller can see, and a
	// link to a group that no longer exists protects nothing.
	post(`{"ID":` + fmt.Sprint(group.ID) + `,"Name":"sg-renamed","Groups":[]}`)
	if n := related(visible.ID); n != 0 {
		t.Errorf("Groups: [] kept a visible link (%d rows)", n)
	}
	if n := related(outside.ID); n != 1 {
		t.Errorf("Groups: [] deleted the link to an unseen group (%d rows)", n)
	}
	if n := related(danglingID); n != 0 {
		t.Errorf("a dangling link survived the clear (%d rows)", n)
	}

	// Unscoped callers keep replace-all semantics.
	admin := map[string]string{"Accept": "application/json", "Content-Type": "application/json", "Authorization": roleBearer(t, tc, models.RoleAdmin)}
	rr := doReq(tc, http.MethodPost, "/v1/group", admin, nil,
		strings.NewReader(`{"ID":`+fmt.Sprint(group.ID)+`,"Name":"sg-renamed","OwnerId":`+fmt.Sprint(root.ID)+`,"Groups":[]}`))
	if rr.Code != http.StatusOK {
		t.Fatalf("admin group update = %d %s", rr.Code, rr.Body.String())
	}
	if n := related(outside.ID); n != 0 {
		t.Errorf("an admin's Groups: [] kept a link (%d rows)", n)
	}
}
