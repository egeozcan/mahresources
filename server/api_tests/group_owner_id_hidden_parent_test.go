package api_tests

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"mahresources/application_context"
	"mahresources/models"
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
	// Whether the update succeeds is not this test's concern (today the scoped
	// user's re-validation of the unchanged hidden owner refuses it with a 400);
	// what matters is that the owner is neither cleared nor changed.
	t.Logf("partial update status %d: %s", rr.Code, rr.Body.String())
	var stored models.Group
	require.NoError(t, tc.DB.First(&stored, f.mine).Error)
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
