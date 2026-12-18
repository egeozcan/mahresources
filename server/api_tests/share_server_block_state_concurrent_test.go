package api_tests

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"mahresources/models"
)

// Anonymous visitors tick to-dos through the share server while the owner
// saves the label's text. UpdateBlockState now writes inside a transaction
// (write first, read back after): concurrent ticks must all land (the last
// writer wins), none may fail with a busy snapshot, and a content save that
// follows must keep the state.
func TestShareBlockState_ConcurrentTicksAllLand(t *testing.T) {
	tc := setupShareEnabledTestEnv(t)
	shareRouter := setupShareServer(t, tc)
	note := tc.CreateDummyNote("concurrent-ticks")
	token := shareNote(t, tc, note.ID)
	todos := createBlock(t, tc, note.ID, "todos", "a",
		[]byte(`{"items":[{"id":"t1","label":"a"},{"id":"t2","label":"b"},{"id":"t3","label":"c"}]}`))

	bodies := []string{`{"checked":["t1"]}`, `{"checked":["t2"]}`, `{"checked":["t1","t3"]}`, `{"checked":[]}`, `{"checked":["t1","t2","t3"]}`}
	codes := make([]int, len(bodies))
	var wg sync.WaitGroup
	for i, b := range bodies {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("/s/%s/block/%d/state", token, todos.ID), bytes.NewReader([]byte(b)))
			req.Header.Set("Content-Type", "application/json")
			rr := httptest.NewRecorder()
			shareRouter.ServeHTTP(rr, req)
			codes[i] = rr.Code
		}()
	}
	wg.Wait()
	for i, c := range codes {
		assert.Equal(t, http.StatusOK, c, "tick %d", i)
	}

	var got models.NoteBlock
	require.NoError(t, tc.DB.First(&got, todos.ID).Error)
	var state struct{ Checked []string }
	require.NoError(t, json.Unmarshal(got.State, &state))
	assert.Contains(t, []string{`["t1"]`, `["t2"]`, `["t1","t3"]`, `[]`, `["t1","t2","t3"]`}, stateJSON(t, state.Checked),
		"the stored state is exactly one of the submitted states")

	// The owner's content save keeps whatever was ticked.
	url := fmt.Sprintf("/v1/note/block?id=%d&noteId=%d", todos.ID, note.ID)
	rr := tc.MakeRequest(http.MethodPut, url, map[string]any{"content": map[string]any{
		"items": []map[string]any{{"id": "t1", "label": "a!"}, {"id": "t2", "label": "b"}, {"id": "t3", "label": "c"}},
	}})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	var after models.NoteBlock
	require.NoError(t, tc.DB.First(&after, todos.ID).Error)
	assert.JSONEq(t, string(got.State), string(after.State), "a content save leaves the ticks alone")
}

func stateJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	require.NoError(t, err)
	return string(b)
}
