package api_tests

import (
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"mahresources/application_context"
	"mahresources/models"
	"mahresources/models/query_models"
)

// A scope root's row used to serialise its hidden parent's id through OwnerId,
// and ?OwnerId=<parent> confirmed a guess. runGroupOwnerIdHiddenParent is the
// shared body for the SQLite and Postgres variants (#158).
func runGroupOwnerIdHiddenParent(t *testing.T, tc *TestContext) {
	t.Helper()
	f := buildParentFilterFixture(t, tc)

	bearerFor := func(name string, role models.Role) string {
		u, err := tc.AppCtx.CreateUser(&application_context.UserInput{
			Username: name, Password: "password1", Role: role, ScopeGroupId: &f.mine,
		})
		require.NoError(t, err)
		raw, _, err := tc.AppCtx.CreateApiToken(u.ID, "t", nil)
		require.NoError(t, err)
		return "Bearer " + raw
	}
	principals := map[string]string{
		"scoped guest": bearerFor("owner-guest", models.RoleGuest),
		"scoped user":  bearerFor("owner-user", models.RoleUser),
	}
	adminBearer := unscopedAdminBearer(t, tc)

	get := func(bearer, path string) []byte {
		rr := doReq(tc, http.MethodGet, path,
			map[string]string{"Accept": "application/json", "Authorization": bearer}, nil, nil)
		require.Equal(t, http.StatusOK, rr.Code, "%s: %s", path, rr.Body.String())
		return rr.Body.Bytes()
	}
	postMRQL := func(bearer, query string) []byte {
		body, _ := json.Marshal(map[string]any{"query": query})
		rr := doReq(tc, http.MethodPost, "/v1/mrql",
			map[string]string{"Content-Type": "application/json", "Authorization": bearer},
			nil, strings.NewReader(string(body)))
		require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
		return rr.Body.Bytes()
	}
	// ownerOf decodes a group object and returns its OwnerId (nil when null or absent).
	ownerOf := func(raw json.RawMessage) *uint {
		var g struct {
			ID      uint
			OwnerId *uint
		}
		require.NoError(t, json.Unmarshal(raw, &g), string(raw))
		return g.OwnerId
	}
	ownerByID := func(rows []json.RawMessage, id uint) (*uint, bool) {
		for _, r := range rows {
			var g struct{ ID uint }
			require.NoError(t, json.Unmarshal(r, &g))
			if g.ID == id {
				return ownerOf(r), true
			}
		}
		return nil, false
	}
	idStr := func(id uint) string { return url.QueryEscape(jsonNum(id)) }

	type surface struct {
		name string
		// ownerOfMine and ownerOfKid read the two groups' OwnerId from one response.
		fetch func(bearer string) (mine, kid *uint, foundMine, foundKid bool)
	}
	list := func(raw []byte) []json.RawMessage {
		var rows []json.RawMessage
		require.NoError(t, json.Unmarshal(raw, &rows), string(raw))
		return rows
	}
	surfaces := []surface{
		{"GET /v1/group", func(b string) (*uint, *uint, bool, bool) {
			m := ownerOf(get(b, "/v1/group?id="+idStr(f.mine)))
			k := ownerOf(get(b, "/v1/group?id="+idStr(f.kid)))
			return m, k, true, true
		}},
		{"GET /group.json", func(b string) (*uint, *uint, bool, bool) {
			var out struct{ Group json.RawMessage }
			require.NoError(t, json.Unmarshal(get(b, "/group.json?id="+idStr(f.mine)), &out))
			m := ownerOf(out.Group)
			require.NoError(t, json.Unmarshal(get(b, "/group.json?id="+idStr(f.kid)), &out))
			return m, ownerOf(out.Group), true, true
		}},
		{"GET /v1/groups", func(b string) (*uint, *uint, bool, bool) {
			rows := list(get(b, "/v1/groups"))
			m, fm := ownerByID(rows, f.mine)
			k, fk := ownerByID(rows, f.kid)
			return m, k, fm, fk
		}},
		{"GET /group/compare.json", func(b string) (*uint, *uint, bool, bool) {
			var out struct {
				Comparison struct{ Group1, Group2 json.RawMessage }
			}
			require.NoError(t, json.Unmarshal(get(b, "/group/compare.json?g1="+idStr(f.mine)+"&g2="+idStr(f.kid)), &out))
			return ownerOf(out.Comparison.Group1), ownerOf(out.Comparison.Group2), true, true
		}},
		{"POST /v1/mrql type = group", func(b string) (*uint, *uint, bool, bool) {
			var out struct{ Groups []json.RawMessage }
			require.NoError(t, json.Unmarshal(postMRQL(b, "type = group"), &out))
			m, fm := ownerByID(out.Groups, f.mine)
			k, fk := ownerByID(out.Groups, f.kid)
			return m, k, fm, fk
		}},
		{"POST /v1/mrql parent IS NULL", func(b string) (*uint, *uint, bool, bool) {
			var out struct{ Groups []json.RawMessage }
			require.NoError(t, json.Unmarshal(postMRQL(b, "type = group AND parent IS NULL"), &out))
			m, fm := ownerByID(out.Groups, f.mine)
			return m, nil, fm, true
		}},
	}

	for who, bearer := range principals {
		for _, s := range surfaces {
			mine, kid, foundMine, foundKid := s.fetch(bearer)
			require.True(t, foundMine && foundKid, "%s %s: rows missing", who, s.name)
			assert.Nil(t, mine, "%s %s: scope root must not carry its hidden parent's id", who, s.name)
			if s.name != "POST /v1/mrql parent IS NULL" {
				require.NotNil(t, kid, "%s %s: Kid keeps its visible owner", who, s.name)
				assert.Equal(t, f.mine, *kid, "%s %s: Kid owner", who, s.name)
			}
		}

		// The filter must not confirm the hidden parent's id.
		assert.Equal(t, "[]", strings.TrimSpace(string(get(bearer, "/v1/groups?OwnerId="+idStr(f.parent)))),
			"%s: ?OwnerId=<hidden parent>", who)
		// A visible owner still filters.
		rows := list(get(bearer, "/v1/groups?OwnerId="+idStr(f.mine)))
		require.Len(t, rows, 1, who)
		_, ok := ownerByID(rows, f.kid)
		assert.True(t, ok, "%s: ?OwnerId=<mine> finds Kid", who)
	}

	// Controls: an admin still sees the real owner and the filter still works.
	for _, s := range surfaces {
		if s.name == "POST /v1/mrql parent IS NULL" {
			continue
		}
		mine, _, _, _ := s.fetch(adminBearer)
		require.NotNil(t, mine, "admin %s", s.name)
		assert.Equal(t, f.parent, *mine, "admin %s", s.name)
	}
	adminRows := list(get(adminBearer, "/v1/groups?OwnerId="+idStr(f.parent)))
	_, ok := ownerByID(adminRows, f.mine)
	assert.True(t, ok, "admin ?OwnerId=<parent> finds Mine")
	require.Len(t, adminRows, 1)

	// Write path: a partial update by the scoped user must not re-parent the
	// scope root by reading the masked value back.
	user := principals["scoped user"]
	rr := doReq(tc, http.MethodPost, "/v1/group",
		map[string]string{"Content-Type": "application/x-www-form-urlencoded", "Accept": "application/json", "Authorization": user},
		nil, strings.NewReader(url.Values{"ID": {jsonNum(f.mine)}, "Name": {"Mine2"}}.Encode()))
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	var stored models.Group
	require.NoError(t, tc.DB.First(&stored, f.mine).Error)
	assert.Equal(t, "Mine2", stored.Name)
	require.NotNil(t, stored.OwnerId, "partial update cleared the scope root's owner")
	assert.Equal(t, f.parent, *stored.OwnerId)
}

func jsonNum(id uint) string {
	b, _ := json.Marshal(id)
	return string(b)
}

func TestGroupOwnerIdHiddenParentOverHTTP(t *testing.T) {
	runGroupOwnerIdHiddenParent(t, setupAuthEnv(t))
}

func TestGroupOwnerIdHiddenParentNestedOverHTTP(t *testing.T) {
	runGroupOwnerIdHiddenParentNested(t, setupAuthEnv(t))
}

// runGroupOwnerIdHiddenParentNested covers the routes that reach the scope root
// as a nested association or through its own handler, with ids far from every
// other number in a response so a substring match means something.
func runGroupOwnerIdHiddenParentNested(t *testing.T, tc *TestContext) {
	t.Helper()
	ctx := tc.AppCtx
	for i := 0; i < 57; i++ {
		_, err := ctx.CreateGroup(&query_models.GroupCreator{Name: "filler " + strconv.Itoa(i)})
		require.NoError(t, err)
	}
	mine, err := ctx.CreateGroup(&query_models.GroupCreator{Name: "NMine"})
	require.NoError(t, err)
	kid1, err := ctx.CreateGroup(&query_models.GroupCreator{Name: "NKid1", OwnerId: mine.ID})
	require.NoError(t, err)
	parent, err := ctx.CreateGroup(&query_models.GroupCreator{Name: "NHidden parent"})
	require.NoError(t, err)
	kid2, err := ctx.CreateGroup(&query_models.GroupCreator{Name: "NKid2", OwnerId: mine.ID})
	require.NoError(t, err)
	kid3, err := ctx.CreateGroup(&query_models.GroupCreator{Name: "NKid3", OwnerId: kid2.ID})
	require.NoError(t, err)
	// parent.ID sits between the visible owners (mine < parent < kid2), so a
	// sort that leaks the root's raw owner_id puts the root mid-list.
	require.Less(t, mine.ID, parent.ID)
	require.Less(t, parent.ID, kid2.ID)
	require.NoError(t, tc.DB.Exec("UPDATE groups SET owner_id = ? WHERE id = ?", parent.ID, mine.ID).Error)
	note := &models.Note{Name: "n-in-mine", OwnerId: &mine.ID}
	require.NoError(t, tc.DB.Create(note).Error)
	res := &models.Resource{Name: "r-in-mine", OwnerId: &mine.ID}
	require.NoError(t, tc.DB.Create(res).Error)

	leak := regexp.MustCompile(`(?i)"[a-z_]*owner_?id"\s*:\s*` + strconv.Itoa(int(parent.ID)) + `\b`)

	bearerFor := func(name string, role models.Role) string {
		u, err := ctx.CreateUser(&application_context.UserInput{
			Username: name, Password: "password1", Role: role, ScopeGroupId: &mine.ID,
		})
		require.NoError(t, err)
		raw, _, err := ctx.CreateApiToken(u.ID, "t", nil)
		require.NoError(t, err)
		return "Bearer " + raw
	}
	principals := map[string]string{
		"scoped guest": bearerFor("nested-guest", models.RoleGuest),
		"scoped user":  bearerFor("nested-user", models.RoleUser),
	}
	adminBearer := unscopedAdminBearer(t, tc)
	get := func(bearer, path string) string {
		rr := doReq(tc, http.MethodGet, path,
			map[string]string{"Accept": "application/json", "Authorization": bearer}, nil, nil)
		require.Equal(t, http.StatusOK, rr.Code, "%s: %s", path, rr.Body.String())
		return rr.Body.String()
	}
	q := func(id uint) string { return strconv.Itoa(int(id)) }

	paths := map[string]string{
		"/v1/groups":              "/v1/groups",
		"/v1/group (kid)":         "/v1/group?id=" + q(kid1.ID),
		"/v1/group (root)":        "/v1/group?id=" + q(mine.ID),
		"/v1/group/parents":       "/v1/group/parents?id=" + q(kid1.ID),
		"/v1/note":                "/v1/note?id=" + q(note.ID),
		"/v1/resource":            "/v1/resource?id=" + q(res.ID),
		"/group/tree.json":        "/group/tree.json?root=" + q(mine.ID),
		"/v1/group/tree/children": "/v1/group/tree/children",
		"picker browse":           "/v1/entity-picker?entity=group",
		"picker resolve":          "/v1/entity-picker/resolve?entity=group&id=" + q(mine.ID) + "&id=" + q(kid1.ID),
		"/v1/groups sort":         "/v1/groups?SortBy=owner_id",
		"/v1/groups sort desc":    "/v1/groups?SortBy=owner_id%20desc",
		"/v1/groups sort tab":     "/v1/groups?SortBy=owner_id%09desc",
	}
	for who, bearer := range principals {
		for name, path := range paths {
			body := get(bearer, path)
			assert.False(t, leak.MatchString(body), "%s %s leaks the hidden parent id %d: %s", who, name, parent.ID, body)
		}
		if who == "scoped user" {
			body := get(bearer, "/group/edit.json?id="+q(mine.ID))
			assert.False(t, leak.MatchString(body), "%s /group/edit.json leaks the hidden parent", who)
		}
		// A visible owner is still reported.
		var kid struct{ OwnerId *uint }
		require.NoError(t, json.Unmarshal([]byte(get(bearer, paths["/v1/group (kid)"])), &kid))
		require.NotNil(t, kid.OwnerId, who)
		assert.Equal(t, mine.ID, *kid.OwnerId, who)

		// The scope root sorts as ownerless: first or last, never between the
		// visible owners it would fall among by its hidden parent's id.
		// /group/tree.json carries the rows as a JSON string inside the JSON
		// response, where the leak pattern above cannot see an escaped key:
		// decode both layers and check the rows themselves.
		var treePage struct {
			TreeRowsJSON string `json:"treeRowsJSON"`
		}
		require.NoError(t, json.Unmarshal([]byte(get(bearer, paths["/group/tree.json"])), &treePage), who)
		var treeRows []query_models.GroupTreeRow
		require.NoError(t, json.Unmarshal([]byte(treePage.TreeRowsJSON), &treeRows), "%s tree rows: %q", who, treePage.TreeRowsJSON)
		treeOwners := map[uint]*uint{}
		for _, r := range treeRows {
			treeOwners[r.ID] = r.OwnerID
		}
		rootOwner, ok := treeOwners[mine.ID]
		require.True(t, ok, "%s: the scope root is missing from the tree rows", who)
		assert.Nil(t, rootOwner, "%s: the scope root's tree row carries an owner", who)
		kidOwner, ok := treeOwners[kid1.ID]
		require.True(t, ok, "%s: a child is missing from the tree rows", who)
		require.NotNil(t, kidOwner, "%s: a child's tree row lost its visible owner", who)
		assert.Equal(t, mine.ID, *kidOwner, who)

		for _, dir := range []string{"", "%20desc", "%09desc"} {
			var rows []struct {
				ID uint
			}
			require.NoError(t, json.Unmarshal([]byte(get(bearer, "/v1/groups?SortBy=owner_id"+dir)), &rows))
			pos := -1
			for i, r := range rows {
				if r.ID == mine.ID {
					pos = i
				}
			}
			require.GreaterOrEqual(t, pos, 0, who)
			assert.True(t, pos == 0 || pos == len(rows)-1, "%s sort%s: scope root at %d of %d", who, dir, pos, len(rows))
		}
	}
	_ = kid3.ID

	// Control: an admin still sees the real parent on the same surfaces.
	assert.True(t, leak.MatchString(get(adminBearer, "/v1/group?id="+q(mine.ID))), "admin sees the real parent")
	assert.True(t, leak.MatchString(get(adminBearer, "/v1/note?id="+q(note.ID))), "admin note owner carries the parent")

	// A partial rename of the scope root by the scoped user succeeds and keeps
	// its placement, on both a form and a JSON body.
	user := principals["scoped user"]
	rr := doReq(tc, http.MethodPost, "/v1/group",
		map[string]string{"Content-Type": "application/x-www-form-urlencoded", "Accept": "application/json", "Authorization": user},
		nil, strings.NewReader(url.Values{"ID": {q(mine.ID)}, "Name": {"NMine renamed"}}.Encode()))
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	assert.False(t, leak.MatchString(rr.Body.String()), "rename response leaks the parent")
	// The same partial rename as a JSON body, which the handler decodes on a
	// separate path: it omits OwnerId and must not detach the root.
	rr = doReq(tc, http.MethodPost, "/v1/group",
		map[string]string{"Content-Type": "application/json", "Accept": "application/json", "Authorization": user},
		nil, strings.NewReader(`{"ID":`+q(mine.ID)+`,"Name":"NMine json"}`))
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	assert.False(t, leak.MatchString(rr.Body.String()), "JSON rename response leaks the parent")
	var jsonRenamed models.Group
	require.NoError(t, tc.DB.First(&jsonRenamed, mine.ID).Error)
	assert.Equal(t, "NMine json", jsonRenamed.Name)
	require.NotNil(t, jsonRenamed.OwnerId, "the JSON rename detached the root")
	assert.Equal(t, parent.ID, *jsonRenamed.OwnerId)
	// An explicit OwnerId=0 asks to detach the root, which a group-limited
	// caller may not do (403, #104); any other value cannot move it either.
	for owner, want := range map[string]int{"0": http.StatusForbidden, q(kid1.ID): http.StatusOK} {
		rr = doReq(tc, http.MethodPost, "/v1/group",
			map[string]string{"Content-Type": "application/x-www-form-urlencoded", "Accept": "application/json", "Authorization": user},
			nil, strings.NewReader(url.Values{"ID": {q(mine.ID)}, "Name": {"NMine again"}, "OwnerId": {owner}}.Encode()))
		require.Equal(t, want, rr.Code, "OwnerId=%s: %s", owner, rr.Body.String())
	}
	var stored models.Group
	require.NoError(t, tc.DB.First(&stored, mine.ID).Error)
	assert.Equal(t, "NMine again", stored.Name)
	require.NotNil(t, stored.OwnerId)
	assert.Equal(t, parent.ID, *stored.OwnerId)

	// A scope root with a hidden parent and a truly ownerless one answer an
	// owner change identically, so the response says nothing about which one
	// the caller's root is, and neither moves.
	lone, err := ctx.CreateGroup(&query_models.GroupCreator{Name: "NLone"})
	require.NoError(t, err)
	loneKid, err := ctx.CreateGroup(&query_models.GroupCreator{Name: "NLoneKid", OwnerId: lone.ID})
	require.NoError(t, err)
	loneUser, err := ctx.CreateUser(&application_context.UserInput{
		Username: "lone-user", Password: "password1", Role: models.RoleUser, ScopeGroupId: &lone.ID,
	})
	require.NoError(t, err)
	loneRaw, _, err := ctx.CreateApiToken(loneUser.ID, "t", nil)
	require.NoError(t, err)
	edit := func(bearer string, id uint, owner string) int {
		form := url.Values{"ID": {q(id)}, "Name": {"renamed root"}}
		if owner != "" {
			form["OwnerId"] = []string{owner}
		}
		rr := doReq(tc, http.MethodPost, "/v1/group",
			map[string]string{"Content-Type": "application/x-www-form-urlencoded", "Accept": "application/json", "Authorization": bearer},
			nil, strings.NewReader(form.Encode()))
		return rr.Code
	}
	for _, c := range []struct{ label, hidden, ownerless string }{
		{"none", "", ""},
		{"zero", "0", "0"},
		{"own child", q(kid1.ID), q(loneKid.ID)},
		{"itself", q(mine.ID), q(lone.ID)},
		{"missing group", "99999999", "99999999"},
		{"outside group", q(parent.ID), q(parent.ID)},
	} {
		hiddenCode := edit(user, mine.ID, c.hidden)
		ownerlessCode := edit("Bearer "+loneRaw, lone.ID, c.ownerless)
		assert.Equal(t, hiddenCode, ownerlessCode, "OwnerId %s: a root with a hidden parent answers %d, an ownerless root %d", c.label, hiddenCode, ownerlessCode)
	}
	require.NoError(t, tc.DB.First(&stored, mine.ID).Error)
	require.NotNil(t, stored.OwnerId)
	assert.Equal(t, parent.ID, *stored.OwnerId, "the root with a hidden parent moved")
	var loneRow models.Group
	require.NoError(t, tc.DB.First(&loneRow, lone.ID).Error)
	assert.Nil(t, loneRow.OwnerId, "the ownerless root moved")

	// A visible child keeps its owner.
	var kidRow models.Group
	require.NoError(t, tc.DB.First(&kidRow, kid1.ID).Error)
	require.NotNil(t, kidRow.OwnerId)
	assert.Equal(t, mine.ID, *kidRow.OwnerId)
}
