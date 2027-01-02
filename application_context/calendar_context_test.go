package application_context

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"mahresources/auth"
	"mahresources/models"
	"mahresources/models/database_scopes"
	"mahresources/models/query_models"
	"mahresources/models/types"
)

func useLocalZone(t *testing.T, name string) {
	t.Helper()
	loc, err := time.LoadLocation(name)
	require.NoError(t, err)
	old := time.Local
	time.Local = loc
	t.Cleanup(func() { time.Local = old })
}

func calendarDate(t *testing.T, table, raw string) database_scopes.CalendarDate {
	t.Helper()
	date, ok := database_scopes.ParseCalendarDate(table, raw)
	require.True(t, ok, "%s on %s", raw, table)
	return date
}

func march2026() time.Time { return time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC) }

func mkCalendarNote(t *testing.T, ctx *MahresourcesContext, name string, owner *uint, created, updated time.Time, start *time.Time, meta string) *models.Note {
	t.Helper()
	note := &models.Note{Name: name, OwnerId: owner, StartDate: start, Meta: types.JSON(meta)}
	require.NoError(t, ctx.db.Create(note).Error)
	require.NoError(t, ctx.db.Table("notes").Where("id = ?", note.ID).
		UpdateColumns(map[string]any{"created_at": created, "updated_at": updated}).Error)
	return note
}

// runCalendarCountsMatchDayLists is the promise the page makes: the number on a
// day is the length of the list its link opens, whatever filters are applied.
func runCalendarCountsMatchDayLists(t *testing.T, ctx *MahresourcesContext) {
	t.Helper()
	east := time.FixedZone("", 14*3600)
	west := time.FixedZone("", -11*3600)
	at := func(s string) time.Time {
		instant, err := time.Parse(time.RFC3339, s)
		require.NoError(t, err)
		return instant
	}
	stamps := []time.Time{
		at("2026-02-28T22:59:59Z"), at("2026-02-28T23:00:00Z"),
		at("2026-03-28T22:59:59Z").In(east), at("2026-03-28T23:00:00Z").In(west),
		at("2026-03-29T00:59:59Z"), at("2026-03-29T01:00:00Z"),
		at("2026-03-29T21:59:59Z").In(west), at("2026-03-29T22:00:00Z").In(east),
		at("2026-03-31T21:59:59.999999Z"), at("2026-03-31T22:00:00Z"),
		at("2026-03-15T12:00:00Z"), at("2026-03-15T11:00:00Z"), at("2026-03-15T13:00:00Z"),
		at("2026-03-15T10:00:00Z"), at("2026-03-15T09:00:00Z"),
	}
	metas := []string{
		`{"due":"2026-03-01"}`, `{"due":"2026-03-31T23:59:59-11:00"}`, `{"due":"2026-03-15 08:00"}`,
		`{"due":"2026-02-31"}`, `{"due":"soon"}`, `{"due":20260315}`, `{"due":["2026-03-15"]}`, `{}`,
		`{"due":"2026-04-01"}`, `{"due":{"at":"2026-03-15"}}`, `{"due":"2026-03-15x"}`, `{"due":"2026-03-15"}`,
	}
	tag := &models.Tag{Name: "calendar tag"}
	require.NoError(t, ctx.db.Create(tag).Error)
	for i, stamp := range stamps {
		start := time.Date(2026, 3, 1+i, 23, 30, 0, 0, time.UTC)
		updated := stamp
		if i%2 == 0 {
			updated = stamp.Add(36 * time.Hour)
		}
		note := mkCalendarNote(t, ctx, fmt.Sprintf("calendar %02d", i), nil, stamp, updated, &start, metas[i%len(metas)])
		if i%3 == 0 {
			require.NoError(t, ctx.db.Model(note).Association("Tags").Append(tag))
		}
	}

	filters := map[string]query_models.NoteQuery{
		"all":             {},
		"sidebar":         {Tags: []uint{tag.ID}},
		"mrql":            {MRQL: `name ~ "calendar 1*"`},
		"sidebar or mrql": {Tags: []uint{tag.ID}, MRQL: `name ~ "calendar 0*" OR name ~ "calendar 12"`},
	}
	for _, source := range []string{"created", "updated", "startDate", "endDate", "meta.due", "meta.due.at"} {
		for name, filter := range filters {
			t.Run(source+"/"+name, func(t *testing.T) {
				month, err := ctx.GetNoteCalendar(&filter, calendarDate(t, "notes", source), march2026())
				require.NoError(t, err)
				require.Len(t, month.Days, 31)
				var total int64
				for _, day := range month.Days {
					total += day.Count
					list := filter
					list.CalendarDate, list.CalendarDay = source, day.Date.Format(time.DateOnly)
					count, err := ctx.GetNoteCount(&list)
					require.NoError(t, err)
					require.Equal(t, count, day.Count, list.CalendarDay)
					require.Len(t, day.Entries, int(min(count, calendarEntriesPerDay)), list.CalendarDay)
					listed, err := ctx.GetNotes(0, 100, &list)
					require.NoError(t, err)
					for _, entry := range day.Entries {
						require.True(t, slices.ContainsFunc(listed, func(n models.Note) bool { return n.ID == entry.ID }), "%s lists %q", list.CalendarDay, entry.Name)
					}
				}
				require.Equal(t, total, month.Total)
				if name == "all" && source != "endDate" {
					require.NotZero(t, total)
				}
			})
		}
	}

	// A busy day shows its first entries by the time of day, not by id.
	month, err := ctx.GetNoteCalendar(&query_models.NoteQuery{}, calendarDate(t, "notes", "created"), march2026())
	require.NoError(t, err)
	busy := month.Days[14]
	require.EqualValues(t, 5, busy.Count)
	require.Equal(t, []string{"calendar 14", "calendar 13", "calendar 11"},
		[]string{busy.Entries[0].Name, busy.Entries[1].Name, busy.Entries[2].Name})
	require.Zero(t, month.Earlier)
	require.Zero(t, month.Later)
}

func runCalendarOfEveryEntity(t *testing.T, ctx *MahresourcesContext) {
	t.Helper()
	category := &models.Category{Name: "Calendar people"}
	require.NoError(t, ctx.db.Create(category).Error)
	rc := &models.ResourceCategory{Name: "Calendar scans"}
	require.NoError(t, ctx.db.Create(rc).Error)
	group := &models.Group{Name: "Born", CategoryId: &category.ID, Meta: types.JSON(`{"born":"2026-03-09"}`)}
	require.NoError(t, ctx.db.Create(group).Error)
	resource := &models.Resource{Name: "Scan", ResourceCategoryId: rc.ID, OwnerId: &group.ID, Meta: types.JSON(`{"taken":{"on":"2026-03-10"}}`)}
	require.NoError(t, ctx.db.Create(resource).Error)

	groups, err := ctx.GetGroupCalendar(&query_models.GroupQuery{}, calendarDate(t, "groups", "meta.born"), march2026())
	require.NoError(t, err)
	require.Len(t, groups.Days[8].Entries, 1)
	// The entry carries what the template of its category reads.
	require.Equal(t, category.Name, groups.Days[8].Entries[0].Category.Name)

	resources, err := ctx.GetResourceCalendar(&query_models.ResourceSearchQuery{}, calendarDate(t, "resources", "meta.taken.on"), march2026())
	require.NoError(t, err)
	require.Len(t, resources.Days[9].Entries, 1)
	require.Equal(t, rc.Name, resources.Days[9].Entries[0].ResourceCategory.Name)
	require.Equal(t, category.Name, resources.Days[9].Entries[0].Owner.Category.Name)
}

// runCalendarScope puts the only rows of some months outside the caller's
// subtree: neither a count, nor an entry, nor a link to a month may show them.
func runCalendarScope(t *testing.T, ctx *MahresourcesContext) {
	t.Helper()
	inside := &models.Group{Name: "Inside"}
	outside := &models.Group{Name: "Outside"}
	require.NoError(t, ctx.db.Create(inside).Error)
	require.NoError(t, ctx.db.Create(outside).Error)
	noon := func(month time.Month, day int) time.Time { return time.Date(2026, month, day, 12, 0, 0, 0, time.UTC) }
	mkCalendarNote(t, ctx, "mine", &inside.ID, noon(3, 4), noon(3, 4), nil, `{"due":"2026-03-04"}`)
	mkCalendarNote(t, ctx, "theirs, same day", &outside.ID, noon(3, 4), noon(3, 4), nil, `{"due":"2026-03-04"}`)
	mkCalendarNote(t, ctx, "theirs, before", &outside.ID, noon(1, 4), noon(1, 4), nil, `{"due":"2026-01-04"}`)
	mkCalendarNote(t, ctx, "theirs, after", &outside.ID, noon(5, 4), noon(5, 4), nil, `{"due":"2026-05-04"}`)

	scoped := ctx.WithPrincipal(&auth.Principal{UserID: 9, Role: models.RoleGuest, ScopeGroupID: &inside.ID})
	for _, source := range []string{"created", "meta.due"} {
		date := calendarDate(t, "notes", source)
		month, err := scoped.GetNoteCalendar(&query_models.NoteQuery{}, date, march2026())
		require.NoError(t, err)
		require.EqualValues(t, 1, month.Total, source)
		require.EqualValues(t, 1, month.Days[3].Count, source)
		require.Equal(t, "mine", month.Days[3].Entries[0].Name)

		// April is empty for both, and only the caller's own month is near it.
		month, err = scoped.GetNoteCalendar(&query_models.NoteQuery{}, date, noon(4, 1))
		require.NoError(t, err)
		require.Zero(t, month.Total)
		require.Equal(t, time.March, month.Earlier.Month(), source)
		require.Zero(t, month.Later, source)
		month, err = ctx.GetNoteCalendar(&query_models.NoteQuery{}, date, noon(4, 1))
		require.NoError(t, err)
		require.Equal(t, time.May, month.Later.Month(), source)
	}

	// A subtree that could not be read shows an error, not every row.
	broken := *ctx
	failure := &scopeFilter{err: scopeUnavailable(errors.New("simulated subtree failure"))}
	broken.db = ctx.db.WithContext(context.WithValue(context.Background(), scopeCtxKey{}, failure))
	_, err := broken.GetNoteCalendar(&query_models.NoteQuery{}, calendarDate(t, "notes", "created"), march2026())
	require.ErrorIs(t, err, failure.err)
}

// runCalendarFilterErrors: a filter that cannot be applied must never read as
// an unfiltered or an empty month.
func runCalendarFilterErrors(t *testing.T, ctx *MahresourcesContext) {
	t.Helper()
	now := time.Date(2026, 3, 4, 12, 0, 0, 0, time.UTC)
	mkCalendarNote(t, ctx, "listed", nil, now, now, nil, `{}`)
	date := calendarDate(t, "notes", "created")
	_, err := ctx.GetNoteCalendar(&query_models.NoteQuery{MRQL: `name ~`}, date, march2026())
	require.Error(t, err)
	_, err = ctx.GetNoteCalendar(&query_models.NoteQuery{CreatedAfter: "last week"}, date, march2026())
	require.ErrorIs(t, err, database_scopes.ErrInvalidDateFilter)
}

// runCalendarImpossibleDates: text that looks like a date and is none is on no
// day, and no month link leads to it.
func runCalendarImpossibleDates(t *testing.T, ctx *MahresourcesContext) {
	t.Helper()
	read := func(year int, month time.Month) *CalendarMonth[models.Note] {
		t.Helper()
		result, err := ctx.GetNoteCalendar(&query_models.NoteQuery{}, calendarDate(t, "notes", "meta.due"), time.Date(year, month, 1, 0, 0, 0, 0, time.UTC))
		require.NoError(t, err)
		return result
	}
	now := time.Now()
	for _, due := range []string{"2026-02-30", "2026-04-31", "2026-06-31T10:00", "2026-09-31", "2026-11-31", "2026-02-31", "2026-12-32",
		"2026-13-01", "2026-00-10", "2026-03-00", "2025-02-29", "1900-02-29", "2100-02-29", "2026-3-4", "20260304", "2026-03-04x", "now"} {
		mkCalendarNote(t, ctx, due, nil, now, now, nil, `{"due":"`+due+`"}`)
	}
	for _, month := range []time.Month{time.January, time.February, time.March, time.April, time.December} {
		result := read(2026, month)
		require.Zero(t, result.Total, month)
		require.Zero(t, result.Earlier, month)
		require.Zero(t, result.Later, month)
	}
	for _, due := range []string{"2000-02-29", "2024-02-29T08:00", "2028-02-29 09:00", "2026-04-30"} {
		mkCalendarNote(t, ctx, due, nil, now, now, nil, `{"due":"`+due+`"}`)
	}
	for _, year := range []int{2000, 2024, 2028} {
		require.EqualValues(t, 1, read(year, time.February).Days[28].Count, year)
	}
	require.EqualValues(t, 1, read(2026, time.April).Days[29].Count)
	february := read(2026, time.February)
	require.Equal(t, "2024-02-29", february.Earlier.Format(time.DateOnly))
	require.Equal(t, "2026-04-30", february.Later.Format(time.DateOnly))
}

func TestCalendarCountsMatchDayLists(t *testing.T) {
	useLocalZone(t, "Europe/Berlin")
	runCalendarCountsMatchDayLists(t, createTestContext(t))
}

func TestCalendarOfEveryEntity(t *testing.T) { runCalendarOfEveryEntity(t, createTestContext(t)) }

func TestCalendarScope(t *testing.T) { runCalendarScope(t, createTestContext(t)) }

func TestCalendarImpossibleDates(t *testing.T) {
	runCalendarImpossibleDates(t, createTestContext(t))
}

func TestCalendarFilterErrors(t *testing.T) { runCalendarFilterErrors(t, createTestContext(t)) }

func TestSchemaDateKeys(t *testing.T) {
	require.Equal(t, []SchemaDateKey{{"due", "Due date"}, {"event.at", ""}, {"venue.opened", ""}}, SchemaDateKeys(`{
		"type": "object",
		"properties": {
			"name": {"type": "string"},
			"due": {"type": "string", "format": "date", "title": "Due date"},
			"opens": {"type": "string", "format": "time"},
			"v1.0": {"type": "string", "format": "date"},
			"event": {"type": "object", "properties": {"at": {"type": "string", "format": "date-time"}, "room": {"type": "string"}}},
			"venue": {"$ref": "#/$defs/venue"}
		},
		"$defs": {"venue": {"type": "object", "properties": {"opened": {"type": "string", "format": "date"}}}}
	}`))
	require.Empty(t, SchemaDateKeys(""))
	require.Empty(t, SchemaDateKeys("[1]"))
	require.Empty(t, SchemaDateKeys("{"))
}
