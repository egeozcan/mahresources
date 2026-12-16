package api_tests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"mahresources/models"

	"github.com/stretchr/testify/require"
)

func (f renderAccessFixture) listedPluginBlockTypes(t *testing.T, bearer, query string) map[string]bool {
	t.Helper()
	headers := map[string]string{"Accept": "application/json"}
	if bearer != "" {
		headers["Authorization"] = bearer
	}
	rr := doReq(f.tc, http.MethodGet, "/v1/note/block/types"+query, headers, nil, nil)
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	var entries []struct {
		Type   string `json:"type"`
		Plugin bool   `json:"plugin"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &entries))
	listed := map[string]bool{}
	for _, e := range entries {
		if e.Plugin {
			listed[e.Type] = true
		}
	}
	return listed
}

func (f renderAccessFixture) createBlock(t *testing.T, bearer, blockType string) int {
	t.Helper()
	body := fmt.Sprintf(`{"noteId":%d,"type":%q,"position":"z"}`, f.noteID, blockType)
	rr := doReq(f.tc, http.MethodPost, "/v1/note/block", map[string]string{
		"Accept": "application/json", "Content-Type": "application/json", "Authorization": bearer,
	}, nil, strings.NewReader(body))
	return rr.Code
}

func (f renderAccessFixture) updateBlock(t *testing.T, bearer string, blockID uint) int {
	t.Helper()
	rr := doReq(f.tc, http.MethodPut, fmt.Sprintf("/v1/note/block?id=%d&noteId=%d", blockID, f.noteID), map[string]string{
		"Accept": "application/json", "Content-Type": "application/json", "Authorization": bearer,
	}, nil, strings.NewReader(`{"content":{}}`))
	return rr.Code
}

func (f renderAccessFixture) patchBlockState(t *testing.T, bearer string, blockID uint, state string) int {
	t.Helper()
	rr := doReq(f.tc, http.MethodPatch, fmt.Sprintf("/v1/note/block/state?id=%d&noteId=%d", blockID, f.noteID), map[string]string{
		"Accept": "application/json", "Content-Type": "application/json", "Authorization": bearer,
	}, nil, strings.NewReader(fmt.Sprintf(`{"state":%s}`, state)))
	return rr.Code
}

func (f renderAccessFixture) storedBlockState(t *testing.T, blockID uint) string {
	t.Helper()
	var b models.NoteBlock
	require.NoError(t, f.tc.DB.First(&b, blockID).Error)
	return string(b.State)
}

// A scoped writer who cannot reach a plugin must not write the state of its
// existing block either: the state reaches the closed plugin at render (#161).
func TestPluginBlockTypes_StateWriteFollowsPluginReach(t *testing.T) {
	f := buildRenderAccessFixture(t, nil)
	before := f.storedBlockState(t, f.closedID)

	require.GreaterOrEqual(t, f.patchBlockState(t, f.scoped, f.closedID, `{"injected":"x"}`), 400, "scoped user wrote a closed plugin's block state")
	require.Equal(t, before, f.storedBlockState(t, f.closedID), "closed block state changed")

	require.Equal(t, http.StatusOK, f.patchBlockState(t, f.scoped, f.openedID, `{"collapsed":true}`))
	require.JSONEq(t, `{"collapsed":true}`, f.storedBlockState(t, f.openedID))

	require.Equal(t, http.StatusOK, f.patchBlockState(t, f.unscope, f.closedID, `{"ok":true}`))
	require.JSONEq(t, `{"ok":true}`, f.storedBlockState(t, f.closedID))
}

// The block-type listing and the create path follow plugin reach, as the batch
// render already does: a group-limited account is neither shown nor allowed to
// add a block type of a plugin the operator has not opened to it (#161).
func TestPluginBlockTypes_FollowPluginReach(t *testing.T) {
	f := buildRenderAccessFixture(t, nil)
	noteQuery := fmt.Sprintf("?noteId=%d", f.noteID)

	for label, bearer := range map[string]string{"scoped user": f.scoped, "guest": f.guest} {
		for _, q := range []string{"", noteQuery} {
			listed := f.listedPluginBlockTypes(t, bearer, q)
			require.True(t, listed["plugin:opened:b"], "%s %q: opened block type missing", label, q)
			require.False(t, listed["plugin:closed:b"], "%s %q: closed block type listed", label, q)
		}
	}
	require.GreaterOrEqual(t, f.createBlock(t, f.scoped, "plugin:closed:b"), 400, "scoped user created a closed plugin's block")
	require.Equal(t, http.StatusCreated, f.createBlock(t, f.scoped, "plugin:opened:b"))
	require.GreaterOrEqual(t, f.updateBlock(t, f.scoped, f.closedID), 400, "scoped user edited a closed plugin's block")
	require.Equal(t, http.StatusOK, f.updateBlock(t, f.scoped, f.openedID))

	for label, bearer := range map[string]string{"admin": f.admin, "editor": f.editor, "unscoped user": f.unscope} {
		listed := f.listedPluginBlockTypes(t, bearer, "")
		require.True(t, listed["plugin:opened:b"] && listed["plugin:closed:b"], "%s: %v", label, listed)
	}
	require.Equal(t, http.StatusCreated, f.createBlock(t, f.unscope, "plugin:closed:b"))
	require.Equal(t, http.StatusOK, f.updateBlock(t, f.unscope, f.closedID))

	require.NoError(t, f.tc.AppCtx.SetPluginScopedAccess("opened", false))
	listed := f.listedPluginBlockTypes(t, f.scoped, "")
	require.False(t, listed["plugin:opened:b"], "closing the plugin left its block type listed")
}
