package application_context

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"mahresources/models"
)

// A date a visitor gives covers its whole day, month or year, and one that does
// not exist is reported on the param instead of as a broken app.
func runNoteAppQueryDates(t *testing.T, newCtx naNewCtx) {
	ctx := newCtx(t)
	home := naGroup(t, ctx, "home", nil)
	until := AppQueryParam{Name: "until", Type: "string", MaxLength: naIntPtr(50), Default: "2030"}
	f := newNAFixture(t, ctx, naForm(home.ID),
		naQuery("until", `type = note AND created <= $until`, home.ID, []string{"name", "created"}, until),
		naQuery("due", `type = note AND meta.note <= TODAY()`, home.ID, []string{"name", "meta.note"}))
	_, e := f.create("a", map[string]any{"name": "A", "note": time.Now().Format("2006-01-02")})
	require.Nil(t, e)
	require.NoError(t, ctx.db.Model(&models.Note{}).Where("owner_id = ?", home.ID).
		UpdateColumn("created_at", time.Date(2026, 7, 14, 15, 0, 0, 0, time.UTC)).Error)

	for value, want := range map[string]int{"2026-07-14": 1, "2026-07": 1, "2026": 1, "2026-07-13": 0, "2026-06": 0} {
		body, e := f.call("until", "query", "b", map[string]any{"params": map[string]any{"until": value}})
		require.Nil(t, e)
		require.Len(t, rowsOfQuery(t, body), want, value)
	}
	_, e = f.call("until", "query", "b", map[string]any{"params": map[string]any{"until": "2026-13"}})
	requireNACode(t, e, NoteAppInvalid)
	require.Contains(t, e.FieldErrors["params.until"], `"2026-13" is not a date`)

	body, e := f.call("due", "query", "b", nil)
	require.Nil(t, e)
	require.Len(t, rowsOfQuery(t, body), 1)
}

func TestNoteAppQueryDates(t *testing.T) { runNoteAppQueryDates(t, newNoteAppWALContext) }
