package api_tests

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestMRQLSharedIn_ValidateSaveAndExecuteAgree pins #167: shared IN / NOT IN
// is refused by validation, saved-query creation and execution alike.
func TestMRQLSharedIn_ValidateSaveAndExecuteAgree(t *testing.T) {
	tc := setupMRQLTest(t)

	for _, q := range []string{
		`type = "note" AND shared IN (true)`,
		`type = "note" AND shared NOT IN (true, false)`,
	} {
		resp := tc.MakeRequest(http.MethodPost, "/v1/mrql/validate", map[string]any{"query": q})
		assert.Equal(t, http.StatusOK, resp.Code, q)
		var result map[string]any
		assert.NoError(t, json.Unmarshal(resp.Body.Bytes(), &result))
		assert.Equal(t, false, result["valid"], "validate must reject %s", q)
		errs, _ := result["errors"].([]any)
		if assert.NotEmpty(t, errs, q) {
			first := errs[0].(map[string]any)
			assert.Contains(t, first["message"], "shared only supports = or != with true or false")
			_, hasPos := first["pos"]
			assert.True(t, hasPos, "error must carry a position")
		}

		resp = tc.MakeRequest(http.MethodPost, "/v1/mrql/saved", map[string]any{"name": "shared in " + q, "query": q})
		assert.Equal(t, http.StatusBadRequest, resp.Code, "saving must reject %s: %s", q, resp.Body.String())

		resp = tc.MakeRequest(http.MethodPost, "/v1/mrql", map[string]any{"query": q})
		assert.GreaterOrEqual(t, resp.Code, 400, "execution must reject %s", q)
		assert.Contains(t, resp.Body.String(), "shared only supports")
	}

	resp := tc.MakeRequest(http.MethodPost, "/v1/mrql/saved", map[string]any{"name": "shared ok", "query": `type = "note" AND shared = true`})
	assert.Equal(t, http.StatusCreated, resp.Code, resp.Body.String())
}
