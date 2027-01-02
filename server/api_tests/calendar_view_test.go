package api_tests

import (
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"mahresources/application_context"
	"mahresources/models"
	"mahresources/models/types"
)

func calendarPage(t *testing.T, tc *TestContext, target string, want int) string {
	t.Helper()
	rr := doReq(tc, http.MethodGet, target, map[string]string{"Accept": "text/html"}, nil, nil)
	require.Equal(t, want, rr.Code, target)
	return rr.Body.String()
}

// dayBlock is the markup of one day.
func dayBlock(t *testing.T, page, day string) string {
	t.Helper()
	_, rest, ok := strings.Cut(page, `data-calendar-day="`+day+`"`)
	require.True(t, ok, "no day %s", day)
	block, _, _ := strings.Cut(rest, `data-calendar-day="`)
	return block
}

var hrefPattern = regexp.MustCompile(`href="([^"]+)"`)

func hrefOf(t *testing.T, block, class string) string {
	t.Helper()
	for _, tag := range regexp.MustCompile(`<a [^>]*>`).FindAllString(block, -1) {
		if strings.Contains(tag, `class="`+class+`"`) {
			return html.UnescapeString(hrefPattern.FindStringSubmatch(tag)[1])
		}
	}
	require.Fail(t, "no link", "%s in %s", class, block)
	return ""
}

func createDated(t *testing.T, tc *TestContext, entity, name, meta string) {
	t.Helper()
	var err error
	switch entity {
	case "note":
		err = tc.DB.Create(&models.Note{Name: name, Meta: types.JSON(meta)}).Error
	case "group":
		err = tc.DB.Create(&models.Group{Name: name, Meta: types.JSON(meta)}).Error
	case "resource":
		err = tc.DB.Create(&models.Resource{Name: name, Meta: types.JSON(meta)}).Error
	}
	require.NoError(t, err)
}

func TestCalendarViewOfEachList(t *testing.T) {
	for _, entity := range []string{"note", "group", "resource"} {
		t.Run(entity, func(t *testing.T) {
			tc := SetupTestEnv(t)
			// A list without items says so as the other views of it do.
			empty := calendarPage(t, tc, "/"+entity+"s/calendar", 200)
			require.Contains(t, empty, "No "+entity+"s yet. <a href=\"/"+entity+"/new\"")

			for i := range 5 {
				createDated(t, tc, entity, fmt.Sprintf("Busy <%d>", i), fmt.Sprintf(`{"due":"2026-03-04T0%d:00"}`, 9-i))
			}
			createDated(t, tc, entity, "Alone", `{"due":"2026-03-05"}`)
			createDated(t, tc, entity, "Elsewhere", `{"due":"2026-06-01"}`)
			base := "/" + entity + "s/calendar?calendarMonth=2026-03&calendarDate=meta.due"

			page := calendarPage(t, tc, base, 200)
			require.Contains(t, page, "March 2026</h2>")
			require.Contains(t, page, "6 "+entity+"s by “due”")
			require.Equal(t, 31, strings.Count(page, "data-calendar-day="))
			// 1 March 2026 is a Sunday.
			require.Contains(t, page, "--calendar-first-column: 7")
			busy := dayBlock(t, page, "2026-03-04")
			require.Contains(t, busy, "5 "+entity+"s<span")
			require.Contains(t, busy, "+2 more")
			require.Contains(t, busy, "Busy &lt;4&gt;")
			require.NotContains(t, busy, "Busy &lt;1&gt;") // the fourth by time
			require.Contains(t, dayBlock(t, page, "2026-03-05"), "1 "+entity+"<span")
			require.Contains(t, dayBlock(t, page, "2026-03-06"), "no "+entity+"s")

			// The day opens the list of exactly its rows, which says so.
			for _, class := range []string{"calendar-view-count", "calendar-view-more"} {
				list := calendarPage(t, tc, hrefOf(t, busy, class), 200)
				for i := range 5 {
					require.Contains(t, list, fmt.Sprintf("Busy &lt;%d&gt;", i), class)
				}
				require.NotContains(t, list, "Alone")
				require.Contains(t, list, "data-calendar-day-notice")
				require.Contains(t, list, "whose “due” is")
				require.Contains(t, list, `name="calendarDay" value="2026-03-04"`)
				// Back on the calendar the month is the same and the day is gone.
				require.Contains(t, list, `href="/`+entity+`s/calendar?calendarDate=meta.due&amp;calendarMonth=2026-03"`)
			}

			// An empty month points to its neighbours, and a key nothing has to none.
			page = calendarPage(t, tc, "/"+entity+"s/calendar?calendarMonth=2026-04&calendarDate=meta.due", 200)
			require.Contains(t, page, "Earlier: March 2026")
			require.Contains(t, page, "Later: June 2026")
			page = calendarPage(t, tc, "/"+entity+"s/calendar?calendarMonth=2026-04&calendarDate=meta.nothing", 200)
			require.Contains(t, page, "No "+entity+" in this list has that date.")

			// Filters narrow the month and travel with every link.
			page = calendarPage(t, tc, base+"&Name=Alone&page=3&calendarDay=2026-03-04", 200)
			require.Contains(t, page, "1 "+entity+" by “due”")
			require.NotContains(t, page, "data-calendar-day-notice")
			require.Contains(t, hrefOf(t, dayBlock(t, page, "2026-03-05"), "calendar-view-count"), "Name=Alone")
			require.Contains(t, page, `href="/`+entity+`s/calendar?Name=Alone&amp;calendarDate=meta.due&amp;calendarMonth=2026-02#calendar"`)
			require.NotContains(t, page, "page=3")
			require.Contains(t, page, `<input type="hidden" name="Name" value="Alone">`)
			require.Contains(t, page, `<input type="hidden" name="calendarMonth" value="2026-03">`) // the sidebar form
		})
	}
}

func TestCalendarViewRefusesWhatItCannotRead(t *testing.T) {
	tc := SetupTestEnv(t)
	createDated(t, tc, "note", "Kept apart", `{"due":"2026-03-04"}`)

	page := calendarPage(t, tc, "/notes/calendar?calendarMonth=banana", 200)
	require.Contains(t, page, "“banana” is not a month")
	require.Contains(t, page, time.Now().Format("January 2006")+"</h2>")
	page = calendarPage(t, tc, "/notes/calendar?calendarMonth=0999-12", 200)
	require.Contains(t, page, "is not a month")
	page = calendarPage(t, tc, "/notes/calendar?calendarDate=meta."+url.QueryEscape(`<b>"`), 200)
	require.Contains(t, page, "The calendar cannot go by “&lt;b&gt;&quot;”")
	page = calendarPage(t, tc, "/groups/calendar?calendarDate=startDate", 200)
	require.Contains(t, page, "The calendar cannot go by “startDate”")
	// The ends of the calendar have no month beyond them.
	require.NotContains(t, calendarPage(t, tc, "/notes/calendar?calendarMonth=1000-01", 200), "Previous month")
	require.NotContains(t, calendarPage(t, tc, "/notes/calendar?calendarMonth=9999-12", 200), "Next month")

	// A filter that does not apply shows its error over an empty month.
	page = calendarPage(t, tc, "/notes/calendar?calendarMonth=2026-03&calendarDate=meta.due&mrql="+url.QueryEscape("name ~"), 200)
	require.NotContains(t, page, "Kept apart")
	require.NotContains(t, page, "in this list has that date")
	require.Equal(t, 31, strings.Count(page, "data-calendar-day="))

	// A day without a date to read it by lists nothing, rather than everything.
	for _, query := range []string{"calendarDay=2026-03-04", "calendarDay=2026-03-04&calendarDate=nope", "calendarDay=2026-02-30&calendarDate=created"} {
		for _, entity := range []string{"note", "group", "resource"} {
			require.NotContains(t, calendarPage(t, tc, "/"+entity+"s?"+query, 400), "Kept apart")
			rr := doReq(tc, http.MethodGet, "/v1/"+entity+"s?"+query, map[string]string{"Accept": "application/json"}, nil, nil)
			require.Equal(t, 400, rr.Code, rr.Body.String())
		}
	}
}

func TestCalendarViewOffersTheSchemasDates(t *testing.T) {
	tc := SetupTestEnv(t)
	category := &models.Category{Name: "People", MetaSchema: `{"type":"object","properties":{
		"born":{"type":"string","format":"date","title":"Date of birth"},"name":{"type":"string"}}}`}
	require.NoError(t, tc.DB.Create(category).Error)
	picker := func(page string) string {
		_, rest, _ := strings.Cut(page, `<select id="calendar-date"`)
		options, _, _ := strings.Cut(rest, "</select>")
		return options
	}
	options := picker(calendarPage(t, tc, fmt.Sprintf("/groups/calendar?categories=%d", category.ID), 200))
	require.Contains(t, options, `<option value="meta.born">Date of birth</option>`)
	require.Contains(t, options, `<option value="created" selected>Created</option>`)
	require.NotContains(t, options, "meta.name")
	require.NotContains(t, options, "startDate")
	// Without the one category there is no schema to offer, but the key in use stays.
	options = picker(calendarPage(t, tc, "/groups/calendar?calendarDate=meta.born", 200))
	require.Contains(t, options, `<option value="meta.born" selected>born</option>`)
	require.Contains(t, picker(calendarPage(t, tc, "/notes/calendar", 200)), `<option value="startDate">Start date</option>`)
}

// A note's share token is a credential; the cards of the list never print it.
func TestCalendarViewKeepsShareTokensOut(t *testing.T) {
	tc := SetupTestEnv(t)
	token := "calendar-share-token-must-not-leak"
	require.NoError(t, tc.DB.Create(&models.Note{Name: "Shared", ShareToken: &token, Meta: types.JSON(`{"due":"2026-03-04"}`)}).Error)
	for _, suffix := range []string{"", ".json", ".body"} {
		target := "/notes/calendar" + suffix + "?calendarMonth=2026-03&calendarDate=meta.due"
		rr := doReq(tc, http.MethodGet, target, nil, nil, nil)
		require.Equal(t, 200, rr.Code, target)
		require.Contains(t, rr.Body.String(), "Shared", target)
		require.NotContains(t, rr.Body.String(), token, target)
	}
}

// The switcher offers the calendar from every view, and neither drill-down
// follows a reader into a view that shows every bar or every day.
func TestCalendarViewInTheSwitcher(t *testing.T) {
	tc := SetupTestEnv(t)
	for _, path := range []string{
		"/notes", "/notes/timeline", "/groups", "/groups/text", "/groups/timeline",
		"/resources", "/resources/details", "/resources/simple", "/resources/timeline",
	} {
		entity, _, _ := strings.Cut(path[1:], "/")
		page := calendarPage(t, tc, path+"?Name=x&calendarDate=created&calendarDay=2026-03-04&TimelineBucket=created&TimelineBucketStart=2026-03-01T00:00:00Z&TimelineBucketEnd=2026-04-01T00:00:00Z", 200)
		require.Contains(t, page, `href="/`+entity+`/calendar?Name=x&amp;calendarDate=created"`, path)
		require.Contains(t, page, `href="/`+entity+`/timeline?Name=x&amp;calendarDate=created"`, path)
	}
	page := calendarPage(t, tc, "/notes/calendar", 200)
	require.Regexp(t, `href="/notes/calendar"\s+aria-current="true"`, page)
	// What the calendar shows is not a filter.
	require.Contains(t, calendarPage(t, tc, "/notes?calendarDate=created&calendarMonth=2026-03", 200), "No notes yet")
	page = calendarPage(t, tc, "/notes/calendar?Name=zzz&calendarDate=created&calendarMonth=2026-03", 200)
	require.Contains(t, page, `<a href="/notes/calendar?calendarDate=created&amp;calendarMonth=2026-03" class="text-amber-700 hover:text-amber-900 underline">Clear filters</a>`)
}

// "Mass edit all" on a day's list reaches that day's rows and no others.
func TestCalendarViewDayBoundsMassEdit(t *testing.T) {
	tc := SetupTestEnv(t)
	createDated(t, tc, "note", "On the day", `{"due":"2026-03-04"}`)
	createDated(t, tc, "note", "Another day", `{"due":"2026-03-05"}`)
	rr := tc.MakeRequest(http.MethodPost, "/v1/notes/massEdit", map[string]any{
		"Target": "filter", "Filter": "calendarMonth=2026-03&calendarDate=meta.due&calendarDay=2026-03-04",
		"ExpectedCount": 1, "MetaOp": "merge", "Meta": `{"seen":true}`,
	})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	var seen []string
	require.NoError(t, tc.DB.Model(&models.Note{}).Where("json_extract(meta, '$.seen')").Pluck("name", &seen).Error)
	require.Equal(t, []string{"On the day"}, seen)
}

// CustomCalendarEntry replaces the whole entry of its category's entities, and
// only theirs; blank text leaves the linked name.
func TestCalendarViewEntryTemplate(t *testing.T) {
	tc := SetupTestEnv(t)
	slot := `<p class="mine">entry:[property path="Name"]:[meta path="room"]</p><span x-text="entity.Name"></span>`
	category := &models.Category{Name: "Templated", CustomCalendarEntry: slot, CustomCalendarEntryCSS: ".mine{color:red}"}
	blank := &models.Category{Name: "Blank", CustomCalendarEntry: " \n "}
	require.NoError(t, tc.DB.Create(category).Error)
	require.NoError(t, tc.DB.Create(blank).Error)
	noteType := &models.NoteType{Name: "Templated", CustomCalendarEntry: slot}
	require.NoError(t, tc.DB.Create(noteType).Error)
	resourceCategory := &models.ResourceCategory{Name: "Templated", CustomCalendarEntry: slot}
	require.NoError(t, tc.DB.Create(resourceCategory).Error)

	token := "calendar-slot-token-must-not-leak"
	meta := func(day string) types.JSON { return types.JSON(`{"room":"R2","due":"` + day + `"}`) }
	for _, row := range []any{
		&models.Group{Name: "Shown", CategoryId: &category.ID, Meta: meta("2026-03-04")},
		&models.Group{Name: "Shown too", CategoryId: &category.ID, Meta: meta("2026-03-05")},
		&models.Group{Name: "Unset", CategoryId: &blank.ID, Meta: meta("2026-03-06")},
		&models.Group{Name: "Without", Meta: meta("2026-03-07")},
		&models.Note{Name: "Shown", NoteTypeId: &noteType.ID, ShareToken: &token, Meta: meta("2026-03-04")},
		&models.Note{Name: "Without", Meta: meta("2026-03-07")},
		&models.Resource{Name: "Shown", ResourceCategoryId: resourceCategory.ID, Meta: meta("2026-03-04")},
	} {
		require.NoError(t, tc.DB.Create(row).Error)
	}
	for _, entity := range []string{"group", "note", "resource"} {
		page := calendarPage(t, tc, "/"+entity+"s/calendar?calendarMonth=2026-03&calendarDate=meta.due", 200)
		day := dayBlock(t, page, "2026-03-04")
		require.Contains(t, day, "entry:Shown:", entity)
		require.Contains(t, day, "R2", entity)
		require.Contains(t, day, `class="custom-calendar-entry wrap-anywhere" x-data="{ entity: `, entity)
		require.NotContains(t, day, "calendar-view-link", entity)
		require.NotContains(t, page, token)
		if entity != "resource" {
			require.Contains(t, dayBlock(t, page, "2026-03-07"), ">Without</a>", entity)
		}
		if entity == "group" {
			require.Contains(t, dayBlock(t, page, "2026-03-06"), ">Unset</a>")
			require.NotContains(t, dayBlock(t, page, "2026-03-06"), "custom-calendar-entry")
			require.Len(t, regexp.MustCompile(`<style[^>]*>[^<]*\.mine\{color:red\}`).FindAllString(page, -1), 1, "the CSS comes once")
		}
		// The list keeps its own cards.
		require.NotContains(t, calendarPage(t, tc, "/"+entity+"s", 200), "custom-calendar-entry")
	}
}

// A category's Section Config names the date its calendar opens on. The address
// wins over it, a list of more than one category does not use it, and a name the
// calendar cannot read means created.
func TestCalendarViewDefaultDate(t *testing.T) {
	tc := SetupTestEnv(t)
	config := types.JSON(`{"calendarDate":"meta.due"}`)
	category := &models.Category{Name: "Dated", SectionConfig: config}
	unreadable := &models.Category{Name: "Unreadable", SectionConfig: types.JSON(`{"calendarDate":"startDate"}`)}
	noteType := &models.NoteType{Name: "Dated", SectionConfig: types.JSON(`{"calendarDate":"startDate"}`)}
	resourceCategory := &models.ResourceCategory{Name: "Dated", SectionConfig: config}
	for _, row := range []any{category, unreadable, noteType, resourceCategory} {
		require.NoError(t, tc.DB.Create(row).Error)
	}
	due := types.JSON(`{"due":"2026-03-04"}`)
	start := time.Date(2026, 3, 4, 9, 0, 0, 0, time.UTC)
	require.NoError(t, tc.DB.Create(&models.Group{Name: "Row", CategoryId: &category.ID, Meta: due}).Error)
	require.NoError(t, tc.DB.Create(&models.Note{Name: "Row", NoteTypeId: &noteType.ID, StartDate: &start}).Error)
	require.NoError(t, tc.DB.Create(&models.Resource{Name: "Row", ResourceCategoryId: resourceCategory.ID, Meta: due}).Error)

	for _, c := range []struct{ target, selected string }{
		{fmt.Sprintf("/groups/calendar?categories=%d", category.ID), "meta.due"},
		{fmt.Sprintf("/notes/calendar?NoteTypeId=%d", noteType.ID), "startDate"},
		{fmt.Sprintf("/resources/calendar?ResourceCategoryId=%d", resourceCategory.ID), "meta.due"},
	} {
		page := calendarPage(t, tc, c.target+"&calendarMonth=2026-03", 200)
		require.Contains(t, page, `<option value="`+c.selected+`" selected>`, c.target)
		require.Contains(t, dayBlock(t, page, "2026-03-04"), ">Row</a>", c.target)
		require.Contains(t, page, "calendarDate="+c.selected+"&amp;calendarDay=2026-03-04", "the day's list names the date it goes by")

		page = calendarPage(t, tc, c.target+"&calendarMonth=2026-03&calendarDate=created", 200)
		require.Contains(t, page, `<option value="created" selected>`, c.target)
	}
	for _, target := range []string{
		"/groups/calendar",
		fmt.Sprintf("/groups/calendar?categories=%d&categories=%d", category.ID, unreadable.ID),
		fmt.Sprintf("/groups/calendar?categories=%d", unreadable.ID), // groups have no start date
	} {
		require.Contains(t, calendarPage(t, tc, target, 200), `<option value="created" selected>`, target)
	}
}

// A user confined to one group sees no entry, count or month link that comes
// from outside it, while an admin sees both sides of the same page.
func TestCalendarViewOfAConfinedUser(t *testing.T) {
	tc := setupAuthEnv(t)
	f := buildListFilterLeakFixture(t, tc)
	guest, err := tc.AppCtx.CreateUser(&application_context.UserInput{
		Username: "cal-guest", Password: "password1", Role: models.RoleGuest, ScopeGroupId: &f.root,
	})
	require.NoError(t, err)
	raw, _, err := tc.AppCtx.CreateApiToken(guest.ID, "t", nil)
	require.NoError(t, err)
	due := func(model any, id uint, day string) {
		require.NoError(t, tc.DB.Model(model).Where("id = ?", id).Update("meta", types.JSON(`{"due":"`+day+`"}`)).Error)
	}
	outsideLater := &models.Resource{Name: "OUTSIDE-later", OwnerId: &f.outside, Hash: "cal-later", Location: "cal-later"}
	require.NoError(t, tc.DB.Create(outsideLater).Error)
	outsideLaterNote := &models.Note{Name: "OUTSIDE-later", OwnerId: &f.outside}
	require.NoError(t, tc.DB.Create(outsideLaterNote).Error)
	due(&models.Group{}, f.root, "2026-03-04")
	due(&models.Group{}, f.outside, "2026-03-04")
	due(&models.Group{}, f.ancestor, "2026-05-01")
	due(&models.Note{}, f.insideNote, "2026-03-04")
	due(&models.Note{}, f.outsideNote, "2026-03-04")
	due(&models.Note{}, outsideLaterNote.ID, "2026-05-01")
	due(&models.Resource{}, f.insideRes, "2026-03-04")
	due(&models.Resource{}, f.outsideRes, "2026-03-04")
	due(&models.Resource{}, outsideLater.ID, "2026-05-01")

	guestBearer, adminBearer := "Bearer "+raw, unscopedAdminBearer(t, tc)
	for _, entity := range []string{"group", "note", "resource"} {
		get := func(bearer, month string) string {
			path := "/" + entity + "s/calendar?calendarDate=meta.due&calendarMonth=" + month
			rr := doReq(tc, http.MethodGet, path, map[string]string{"Accept": "text/html", "Authorization": bearer}, nil, nil)
			require.Equal(t, 200, rr.Code, path)
			return rr.Body.String()
		}
		page := get(guestBearer, "2026-03")
		require.Contains(t, dayBlock(t, page, "2026-03-04"), "inside-", entity)
		require.Contains(t, dayBlock(t, page, "2026-03-04"), ">1 "+entity+"<", entity)
		require.NotContains(t, page, "OUTSIDE", entity)
		require.Contains(t, dayBlock(t, get(adminBearer, "2026-03"), "2026-03-04"), ">2 "+entity+"s<", entity)

		require.NotContains(t, get(guestBearer, "2026-04"), "Later: ", entity)
		require.Contains(t, get(guestBearer, "2026-04"), "Earlier: March 2026", entity)
		require.Contains(t, get(adminBearer, "2026-04"), "Later: May 2026", entity)
	}
}
