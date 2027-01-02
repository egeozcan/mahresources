//go:build postgres && json1 && fts5

package application_context

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"mahresources/models/database_scopes"
	"mahresources/models/query_models"
)

func TestCalendarCountsMatchDayLists_Postgres(t *testing.T) {
	useLocalZone(t, "Europe/Berlin")
	runCalendarCountsMatchDayLists(t, newMassEditPGContext(t))
}

func TestCalendarOfEveryEntity_Postgres(t *testing.T) {
	runCalendarOfEveryEntity(t, newMassEditPGContext(t))
}

func TestCalendarScope_Postgres(t *testing.T) { runCalendarScope(t, newMassEditPGContext(t)) }

func TestCalendarImpossibleDates_Postgres(t *testing.T) {
	runCalendarImpossibleDates(t, newMassEditPGContext(t))
}

func TestCalendarFilterErrors_Postgres(t *testing.T) {
	runCalendarFilterErrors(t, newMassEditPGContext(t))
}

// The SQLite half of this is in models/database_scopes/calendar_test.go.
func TestCalendarMetadataKeysAndYears_Postgres(t *testing.T) {
	useLocalZone(t, "Europe/Berlin")
	ctx := newMassEditPGContext(t)
	for _, key := range []string{"due date", "due-date", "fällig", "it's", "a?b", "100%", "due:at", "[0]", "$", "@at"} {
		meta, err := json.Marshal(map[string]string{key: "2026-03-03"})
		require.NoError(t, err)
		note := mkCalendarNote(t, ctx, key, nil, march2026(), march2026(), nil, string(meta))
		month, err := ctx.GetNoteCalendar(&query_models.NoteQuery{}, calendarDate(t, "notes", "meta."+key), march2026())
		require.NoError(t, err, key)
		require.EqualValues(t, 1, month.Total, key)
		require.Equal(t, note.ID, month.Days[2].Entries[0].ID, key)
	}

	first, last := database_scopes.CalendarFirstDay, database_scopes.CalendarLastDay.Add(23*time.Hour)
	mkCalendarNote(t, ctx, "first", nil, first, first, &first, `{"edge":"1000-01-01"}`)
	mkCalendarNote(t, ctx, "last", nil, last, last, &last, `{"edge":"9999-12-31T10:00"}`)
	for _, source := range []string{"startDate", "meta.edge"} {
		date := calendarDate(t, "notes", source)
		month, err := ctx.GetNoteCalendar(&query_models.NoteQuery{}, date, last)
		require.NoError(t, err)
		require.Equal(t, "last", month.Days[30].Entries[0].Name)
		month, err = ctx.GetNoteCalendar(&query_models.NoteQuery{}, date, first)
		require.NoError(t, err)
		require.Equal(t, "first", month.Days[0].Entries[0].Name)
		month, err = ctx.GetNoteCalendar(&query_models.NoteQuery{}, date, march2026())
		require.NoError(t, err)
		require.Equal(t, 1000, month.Earlier.Year())
		require.Equal(t, 9999, month.Later.Year())
	}
}
