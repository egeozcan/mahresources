package api_tests

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"mahresources/models"
)

// Spreadsheet blocks over the API: the validator is in
// models/block_types/spreadsheet_test.go, and these tests prove it is reached
// from create and update, that the route's 8 MiB limit leaves room for the
// escaped encoding the mr client sends, and that roles and subtree scope hold.

const (
	ssMaxBytes     = 1 << 20
	ssWireLimit    = 8 << 20
	ssWorkbookName = "workbook-rich.json"
)

func ssFixture(t *testing.T, name string) json.RawMessage {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "models", "block_types", "testdata", name))
	require.NoError(t, err)
	return b
}

// ssPadded is a valid one-sheet workbook whose compact encoding without HTML
// escaping is exactly size bytes, padded with filler in one cell.
func ssPadded(size int, filler string) map[string]any {
	build := func(n int) map[string]any {
		return map[string]any{
			"format":  "y11n-workbook",
			"version": 1,
			"sheets": []any{map[string]any{
				"id": "s", "name": "S", "rows": 5, "cols": 5,
				"cells": map[string]any{"0:0": map[string]any{"rawValue": strings.Repeat(filler, n)}},
			}},
		}
	}
	raw, _ := json.Marshal(build(0))
	overhead := len(raw)
	return build((size - overhead) / len(filler))
}

// ssWire encodes v the way the mr client does (json.Marshal, which writes <, >
// and & as six-byte escapes).
func ssWire(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	require.NoError(t, err)
	return b
}

var ssJSONHeader = map[string]string{"Content-Type": "application/json", "Accept": "application/json"}

func ssStoredContent(t *testing.T, tc *TestContext, id uint) string {
	t.Helper()
	var b models.NoteBlock
	require.NoError(t, tc.DB.First(&b, id).Error)
	return string(b.Content)
}

func ssBlockCount(t *testing.T, tc *TestContext, noteID uint) int64 {
	t.Helper()
	var n int64
	require.NoError(t, tc.DB.Model(&models.NoteBlock{}).Where("note_id = ?", noteID).Count(&n).Error)
	return n
}

func TestSpreadsheetBlock_CreateDefaultAndValid(t *testing.T) {
	tc := SetupTestEnv(t)
	note := tc.CreateDummyNote("Spreadsheet Note")

	t.Run("create without content stores the default workbook", func(t *testing.T) {
		resp := tc.MakeRequest(http.MethodPost, "/v1/note/block", map[string]any{
			"noteId": note.ID, "type": "spreadsheet", "position": "a",
		})
		require.Equal(t, http.StatusCreated, resp.Code, resp.Body.String())
		var block models.NoteBlock
		require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &block))
		assert.Equal(t, "spreadsheet", block.Type)
		assert.JSONEq(t, `{"format":"y11n-workbook","version":1,"sheets":[{"id":"sheet-1","name":"Sheet1","rows":20,"cols":8,"cells":{}}]}`, string(block.Content))
		assert.JSONEq(t, `{}`, string(block.State))
	})

	t.Run("create and update with a valid workbook", func(t *testing.T) {
		resp := tc.MakeRequest(http.MethodPost, "/v1/note/block", map[string]any{
			"noteId": note.ID, "type": "spreadsheet", "position": "b",
			"content": ssFixture(t, ssWorkbookName),
		})
		require.Equal(t, http.StatusCreated, resp.Code, resp.Body.String())
		var block models.NoteBlock
		require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &block))
		assert.JSONEq(t, string(ssFixture(t, ssWorkbookName)), string(block.Content))

		upd := tc.MakeRequest(http.MethodPut, fmt.Sprintf("/v1/note/block?id=%d&noteId=%d", block.ID, note.ID), map[string]any{
			"content": ssFixture(t, "workbook-default.json"),
		})
		require.Equal(t, http.StatusOK, upd.Code, upd.Body.String())
		assert.JSONEq(t, string(ssFixture(t, "workbook-default.json")), ssStoredContent(t, tc, block.ID))
	})

	t.Run("create with content {} is refused", func(t *testing.T) {
		resp := tc.MakeRequest(http.MethodPost, "/v1/note/block", map[string]any{
			"noteId": note.ID, "type": "spreadsheet", "position": "c", "content": map[string]any{},
		})
		assert.Equal(t, http.StatusBadRequest, resp.Code)
	})

	t.Run("state other than {} is refused", func(t *testing.T) {
		resp := tc.MakeRequest(http.MethodPost, "/v1/note/block", map[string]any{
			"noteId": note.ID, "type": "spreadsheet", "position": "d",
		})
		require.Equal(t, http.StatusCreated, resp.Code, resp.Body.String())
		var block models.NoteBlock
		require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &block))
		url := fmt.Sprintf("/v1/note/block/state?id=%d&noteId=%d", block.ID, note.ID)
		assert.Equal(t, http.StatusBadRequest, tc.MakeRequest(http.MethodPatch, url, map[string]any{"state": map[string]any{"x": 1}}).Code)
		assert.Equal(t, http.StatusOK, tc.MakeRequest(http.MethodPatch, url, map[string]any{"state": map[string]any{}}).Code)
	})
}

func TestSpreadsheetBlock_InvalidWorkbooksAre400AndChangeNothing(t *testing.T) {
	tc := SetupTestEnv(t)
	note := tc.CreateDummyNote("Spreadsheet Note")

	create := tc.MakeRequest(http.MethodPost, "/v1/note/block", map[string]any{
		"noteId": note.ID, "type": "spreadsheet", "position": "a", "content": ssFixture(t, ssWorkbookName),
	})
	require.Equal(t, http.StatusCreated, create.Code, create.Body.String())
	var block models.NoteBlock
	require.NoError(t, json.Unmarshal(create.Body.Bytes(), &block))
	before := ssStoredContent(t, tc, block.ID)

	sheet := func(rest string) string {
		return `{"format":"y11n-workbook","version":1,"sheets":[{"id":"s","name":"S",` + rest + `}]}`
	}
	cases := map[string]string{
		"not a workbook":      `{}`,
		"wrong format":        `{"format":"other","version":1,"sheets":[{"id":"s","name":"S","rows":5,"cols":5}]}`,
		"version 2":           `{"format":"y11n-workbook","version":2,"sheets":[{"id":"s","name":"S","rows":5,"cols":5}]}`,
		"no sheets":           `{"format":"y11n-workbook","version":1,"sheets":[]}`,
		"invalid sheet name":  `{"format":"y11n-workbook","version":1,"sheets":[{"id":"s","name":"a/b","rows":5,"cols":5}]}`,
		"duplicate names":     `{"format":"y11n-workbook","version":1,"sheets":[{"id":"s","name":"A","rows":5,"cols":5},{"id":"t","name":"a","rows":5,"cols":5}]}`,
		"rows 0":              sheet(`"rows":0,"cols":5`),
		"cell out of bounds":  sheet(`"rows":5,"cols":5,"cells":{"5:0":{"rawValue":"x"}}`),
		"cell key not a pair": sheet(`"rows":5,"cols":5,"cells":{"a:b":{"rawValue":"x"}}`),
		"missing rawValue":    sheet(`"rows":5,"cols":5,"cells":{"0:0":{}}`),
		"numeric rawValue":    sheet(`"rows":5,"cols":5,"cells":{"0:0":{"rawValue":5}}`),
		"null rawValue":       sheet(`"rows":5,"cols":5,"cells":{"0:0":{"rawValue":null}}`),
		"local sheet":         sheet(`"rows":5,"cols":5,"local":true`),
	}
	for name, content := range cases {
		t.Run("create: "+name, func(t *testing.T) {
			resp := tc.MakeRequest(http.MethodPost, "/v1/note/block", map[string]any{
				"noteId": note.ID, "type": "spreadsheet", "position": "z", "content": json.RawMessage(content),
			})
			assert.Equal(t, http.StatusBadRequest, resp.Code, resp.Body.String())
			assert.EqualValues(t, 1, ssBlockCount(t, tc, note.ID))
		})
		t.Run("update: "+name, func(t *testing.T) {
			resp := tc.MakeRequest(http.MethodPut, fmt.Sprintf("/v1/note/block?id=%d&noteId=%d", block.ID, note.ID), map[string]any{
				"content": json.RawMessage(content),
			})
			assert.Equal(t, http.StatusBadRequest, resp.Code, resp.Body.String())
			assert.Equal(t, before, ssStoredContent(t, tc, block.ID), "a refused update must leave the stored content as it was")
		})
	}
}

func TestSpreadsheetBlock_EscapedEncodingAndRequestSize(t *testing.T) {
	tc := SetupTestEnv(t)
	note := tc.CreateDummyNote("Spreadsheet Note")

	// A valid workbook just under the 1 MiB cap made mostly of "<", encoded as
	// the mr client does: json.Marshal writes each "<" as <, so the body is
	// over 2 MiB (about 6 MiB) while the content is under the cap.
	big := ssPadded(ssMaxBytes-64, "<")
	wire := ssWire(t, map[string]any{"noteId": note.ID, "type": "spreadsheet", "position": "a", "content": big})
	require.Greater(t, len(wire), 2<<20, "the escaped body must exceed 2 MiB for this test to prove anything")
	require.Less(t, len(wire), ssWireLimit)

	var blockID uint
	t.Run("POST of an escaped workbook under the cap is accepted", func(t *testing.T) {
		rr := doReq(tc, http.MethodPost, "/v1/note/block", ssJSONHeader, nil, bytes.NewReader(wire))
		require.Equal(t, http.StatusCreated, rr.Code, ssTrunc(rr.Body.String()))
		var block models.NoteBlock
		require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &block))
		blockID = block.ID
	})

	t.Run("PUT of an escaped workbook under the cap is accepted", func(t *testing.T) {
		require.NotZero(t, blockID)
		body := ssWire(t, map[string]any{"content": ssPadded(ssMaxBytes-128, "&")})
		require.Greater(t, len(body), 2<<20)
		rr := doReq(tc, http.MethodPut, fmt.Sprintf("/v1/note/block?id=%d&noteId=%d", blockID, note.ID), ssJSONHeader, nil, bytes.NewReader(body))
		require.Equal(t, http.StatusOK, rr.Code, ssTrunc(rr.Body.String()))
	})

	t.Run("a workbook over the cap is refused on POST and PUT", func(t *testing.T) {
		before := ssStoredContent(t, tc, blockID)
		over := ssPadded(ssMaxBytes+64, "<")
		rr := doReq(tc, http.MethodPost, "/v1/note/block", ssJSONHeader, nil,
			bytes.NewReader(ssWire(t, map[string]any{"noteId": note.ID, "type": "spreadsheet", "position": "b", "content": over})))
		assert.Equal(t, http.StatusBadRequest, rr.Code)
		assert.Contains(t, rr.Body.String(), "1 MiB")
		assert.EqualValues(t, 1, ssBlockCount(t, tc, note.ID))

		rr = doReq(tc, http.MethodPut, fmt.Sprintf("/v1/note/block?id=%d&noteId=%d", blockID, note.ID), ssJSONHeader, nil,
			bytes.NewReader(ssWire(t, map[string]any{"content": over})))
		assert.Equal(t, http.StatusBadRequest, rr.Code)
		assert.Equal(t, before, ssStoredContent(t, tc, blockID))
	})

	t.Run("a body over 8 MiB is refused before it is decoded, with nothing written", func(t *testing.T) {
		before := ssStoredContent(t, tc, blockID)
		pad := strings.Repeat(" ", ssWireLimit+1)

		// A valid request followed by whitespace past the limit: the value
		// decodes, so only the cap on the whole body stops it.
		post := append(ssWire(t, map[string]any{"noteId": note.ID, "type": "spreadsheet", "position": "c"}), pad...)
		rr := doReq(tc, http.MethodPost, "/v1/note/block", ssJSONHeader, nil, bytes.NewReader(post))
		assert.GreaterOrEqual(t, rr.Code, 400, "POST over 8 MiB, body %q", ssTrunc(rr.Body.String()))
		assert.EqualValues(t, 1, ssBlockCount(t, tc, note.ID))

		put := append(ssWire(t, map[string]any{"content": ssFixture(t, "workbook-default.json")}), pad...)
		rr = doReq(tc, http.MethodPut, fmt.Sprintf("/v1/note/block?id=%d&noteId=%d", blockID, note.ID), ssJSONHeader, nil, bytes.NewReader(put))
		assert.GreaterOrEqual(t, rr.Code, 400, "PUT over 8 MiB, body %q", ssTrunc(rr.Body.String()))
		assert.Equal(t, before, ssStoredContent(t, tc, blockID))

		// And a body that is over the limit inside the value itself.
		huge := ssWire(t, map[string]any{"noteId": note.ID, "type": "text", "position": "d", "content": map[string]string{"text": strings.Repeat("a", ssWireLimit+1)}})
		rr = doReq(tc, http.MethodPost, "/v1/note/block", ssJSONHeader, nil, bytes.NewReader(huge))
		assert.GreaterOrEqual(t, rr.Code, 400)
		assert.EqualValues(t, 1, ssBlockCount(t, tc, note.ID))
	})
}

func ssTrunc(s string) string {
	if len(s) > 300 {
		return s[:300]
	}
	return s
}

func TestSpreadsheetBlock_RolesAndScope(t *testing.T) {
	tc := setupAuthEnv(t)

	root := &models.Group{Name: "ss-root"}
	require.NoError(t, tc.DB.Create(root).Error)
	outside := &models.Group{Name: "ss-outside"}
	require.NoError(t, tc.DB.Create(outside).Error)
	noteIn := &models.Note{Name: "ss-in", OwnerId: &root.ID}
	require.NoError(t, tc.DB.Create(noteIn).Error)
	noteOut := &models.Note{Name: "ss-out", OwnerId: &outside.ID}
	require.NoError(t, tc.DB.Create(noteOut).Error)

	adminAuth := roleBearer(t, tc, models.RoleAdmin)
	h := func(bearer string) map[string]string {
		return map[string]string{"Content-Type": "application/json", "Accept": "application/json", "Authorization": bearer}
	}
	createBody := func(noteID uint, pos string) *bytes.Reader {
		return bytes.NewReader(ssWire(t, map[string]any{"noteId": noteID, "type": "spreadsheet", "position": pos}))
	}
	// A block on each note, made by the admin.
	mk := func(noteID uint) uint {
		rr := doReq(tc, http.MethodPost, "/v1/note/block", h(adminAuth), nil, createBody(noteID, "a"))
		require.Equal(t, http.StatusCreated, rr.Code, rr.Body.String())
		var b models.NoteBlock
		require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &b))
		return b.ID
	}
	blockIn, blockOut := mk(noteIn.ID), mk(noteOut.ID)
	beforeIn, beforeOut := ssStoredContent(t, tc, blockIn), ssStoredContent(t, tc, blockOut)
	update := func(bearer string, blockID, noteID uint) *http.Response {
		rr := doReq(tc, http.MethodPut, fmt.Sprintf("/v1/note/block?id=%d&noteId=%d", blockID, noteID), h(bearer), nil,
			bytes.NewReader(ssWire(t, map[string]any{"content": json.RawMessage(ssFixture(t, ssWorkbookName))})))
		return rr.Result()
	}

	t.Run("a guest cannot create or update", func(t *testing.T) {
		guest := roleBearer(t, tc, models.RoleGuest)
		rr := doReq(tc, http.MethodPost, "/v1/note/block", h(guest), nil, createBody(noteIn.ID, "g"))
		assert.Equal(t, http.StatusForbidden, rr.Code, rr.Body.String())
		assert.Equal(t, http.StatusForbidden, update(guest, blockIn, noteIn.ID).StatusCode)
		assert.Equal(t, beforeIn, ssStoredContent(t, tc, blockIn))
		assert.EqualValues(t, 1, ssBlockCount(t, tc, noteIn.ID))
	})

	t.Run("a subtree-confined user works inside the subtree and not outside it", func(t *testing.T) {
		scoped := scopedUserBearer(t, tc, root.ID)

		rr := doReq(tc, http.MethodPost, "/v1/note/block", h(scoped), nil, createBody(noteIn.ID, "s"))
		assert.Equal(t, http.StatusCreated, rr.Code, "positive control: in-subtree create. %s", rr.Body.String())
		assert.Equal(t, http.StatusOK, update(scoped, blockIn, noteIn.ID).StatusCode, "positive control: in-subtree update")

		rr = doReq(tc, http.MethodPost, "/v1/note/block", h(scoped), nil, createBody(noteOut.ID, "s"))
		// CreateBlock looks the note up through the scope callback, so it reads as
		// "note N not found", which the handler reports as a bad request.
		assert.Equal(t, http.StatusBadRequest, rr.Code, "out-of-subtree create: %s", rr.Body.String())
		assert.Contains(t, rr.Body.String(), "not found")
		assert.EqualValues(t, 1, ssBlockCount(t, tc, noteOut.ID))

		assert.Equal(t, http.StatusNotFound, update(scoped, blockOut, noteOut.ID).StatusCode, "out-of-subtree update")
		assert.Equal(t, beforeOut, ssStoredContent(t, tc, blockOut))
	})
}
