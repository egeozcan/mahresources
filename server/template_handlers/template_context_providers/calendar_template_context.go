package template_context_providers

import (
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/flosch/pongo2/v8"
	"mahresources/application_context"
	"mahresources/models"
	"mahresources/models/database_scopes"
	"mahresources/models/query_models"
)

const (
	calendarMonthFormat     = "2006-01"
	calendarMonthNameFormat = "January 2006"
)

type queryParam struct{ Name, Value string }

// calendarParams reads the calendar's three parameters: the month it shows, the
// date it goes by, and the day a list was opened from. rest is the address
// without them and without a page number. Keys are matched in any case, as the
// schema decoder matches them.
func calendarParams(request *http.Request) (month, date, day string, rest url.Values) {
	rest = url.Values{}
	for key, values := range request.URL.Query() {
		last := values[len(values)-1]
		switch strings.ToLower(key) {
		case "calendarmonth":
			month = last
		case "calendardate":
			date = last
		case "calendarday":
			day = last
		case "page":
		default:
			rest[key] = values
		}
	}
	return month, date, day, rest
}

func calendarInputs(month, date, day string) []queryParam {
	var out []queryParam
	for _, p := range []queryParam{{"calendarMonth", month}, {"calendarDate", date}, {"calendarDay", day}} {
		if p.Value != "" {
			out = append(out, p)
		}
	}
	return out
}

// calendarURL is a list view's address: rest with the calendar's parameters,
// empty ones left out.
func calendarURL(path string, rest url.Values, month, date, day string) *url.URL {
	query := url.Values{}
	for key, values := range rest {
		query[key] = values
	}
	for _, p := range calendarInputs(month, date, day) {
		query.Set(p.Name, p.Value)
	}
	return &url.URL{Path: path, RawQuery: query.Encode()}
}

// calendarSidebarParams are the calendar's parameters that submitting the
// sidebar form keeps (partials/form/calendarInputs.tpl): on the calendar its
// month and date, on a list opened from a day that day too.
func calendarSidebarParams(request *http.Request) []queryParam {
	month, date, day, _ := calendarParams(request)
	if strings.HasSuffix(request.URL.Path, "/calendar") {
		return calendarInputs(month, date, "")
	}
	if day == "" || strings.HasSuffix(request.URL.Path, "/timeline") {
		return nil
	}
	return calendarInputs(month, date, day)
}

// calendarDayNotice says which day of the calendar a list was opened from, and
// links to the list without it. It is nil where no day narrows the list, and in
// a fragment, as timelineBucketNotice is.
func calendarDayNotice(request *http.Request) pongo2.Context {
	month, date, day, rest := calendarParams(request)
	if day == "" {
		return nil
	}
	for _, suffix := range []string{".body", "/timeline", "/calendar"} {
		if strings.HasSuffix(request.URL.Path, suffix) {
			return nil
		}
	}
	return pongo2.Context{
		"day":      day,
		"date":     date,
		"key":      strings.TrimPrefix(date, "meta."),
		"clearUrl": calendarURL(request.URL.Path, rest, month, date, "").String(),
	}
}

// calendarView is what partials/calendar.tpl draws.
type calendarView struct {
	Month, MonthName string // 2026-03, March 2026
	Date, DateName   string // the date in use, as the address and a reader spell it
	Dates            []calendarOption
	MetaDates        []calendarOption
	Error            string
	Offset           int // the grid column of the first day, Monday being 1
	Days             []calendarDay
	Total            int64
	Previous, Next   *calendarLink
	TodayURL         string
	// Earlier and Later are the closest months with an item, for an empty one.
	Earlier, Later *calendarLink
	// Params are the rest of the address, for the form that picks date and month.
	Params []queryParam
}

type calendarOption struct{ Value, Name string }

type calendarLink struct{ URL, Name string }

type calendarDay struct {
	Date    string
	Number  int
	Name    string // Wednesday, 4 March
	Today   bool
	Count   int64
	More    int64 // how many of them Entries leaves out
	URL     string
	Entries any
}

var calendarDateNames = []calendarOption{
	{"created", "Created"}, {"updated", "Updated"}, {"startDate", "Start date"}, {"endDate", "End date"},
}

// calendarPage turns the page that the entity's timeline provider built, with
// its filters, sidebar and list header, into the calendar. defaultDate is the
// date to go by when the address names none, and metaSchema lends the date
// picker its metadata keys.
func calendarPage[T any](
	request *http.Request,
	page pongo2.Context,
	title, table, defaultDate, metaSchema string,
	read func(date database_scopes.CalendarDate, month time.Time) (*application_context.CalendarMonth[T], error),
) pongo2.Context {
	rawMonth, rawDate, _, rest := calendarParams(request)
	path := "/" + table
	now := time.Now()
	view := &calendarView{}

	month := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	if rawMonth != "" {
		asked, err := time.Parse(calendarMonthFormat, rawMonth)
		if err != nil || asked.Before(database_scopes.CalendarFirstDay) {
			view.Error = fmt.Sprintf("“%s” is not a month from 1000-01 to 9999-12. Showing the current month.", rawMonth)
		} else {
			month = asked
		}
	}
	source, ok := database_scopes.ParseCalendarDate(table, defaultDate)
	if !ok {
		source, _ = database_scopes.ParseCalendarDate(table, "created")
	}
	if rawDate != "" {
		if asked, ok := database_scopes.ParseCalendarDate(table, rawDate); ok {
			source = asked
		} else {
			view.Error = fmt.Sprintf("The calendar cannot go by “%s”. Showing “%s” instead.", strings.TrimPrefix(rawDate, "meta."), strings.TrimPrefix(source.Name, "meta."))
		}
	}

	view.Month, view.MonthName = month.Format(calendarMonthFormat), month.Format(calendarMonthNameFormat)
	view.Date = source.Name
	view.Offset = (int(month.Weekday())+6)%7 + 1
	for _, option := range calendarDateNames {
		if _, ok := database_scopes.ParseCalendarDate(table, option.Value); ok {
			view.Dates = append(view.Dates, option)
		}
	}
	for _, key := range application_context.SchemaDateKeys(metaSchema) {
		if date, ok := database_scopes.ParseCalendarDate(table, "meta."+key.Path); ok {
			name := key.Title
			if name == "" {
				name = key.Path
			}
			view.MetaDates = append(view.MetaDates, calendarOption{date.Name, name})
		}
	}
	for _, option := range append(view.Dates, view.MetaDates...) {
		if option.Value == source.Name {
			view.DateName = option.Name
		}
	}
	if view.DateName == "" {
		view.DateName = strings.TrimPrefix(source.Name, "meta.")
		view.MetaDates = append(view.MetaDates, calendarOption{source.Name, view.DateName})
	}
	for _, key := range slices.Sorted(maps.Keys(rest)) {
		for _, value := range rest[key] {
			view.Params = append(view.Params, queryParam{key, value})
		}
	}

	result := &application_context.CalendarMonth[T]{}
	if page["mrqlError"] == "" {
		var err error
		if result, err = read(source, month); err != nil {
			text := mrqlFilterErrorText(err)
			if text == "" {
				return addErrContext(err, page)
			}
			page["mrqlError"] = text
			page["popularTags"] = []application_context.PopularTag{}
			result = &application_context.CalendarMonth[T]{}
		}
	}

	link := func(month time.Time) *calendarLink {
		if month.Before(database_scopes.CalendarFirstDay) || month.After(database_scopes.CalendarLastDay) {
			return nil
		}
		return &calendarLink{
			URL:  calendarURL(path+"/calendar", rest, month.Format(calendarMonthFormat), rawDate, "").String(),
			Name: month.Format(calendarMonthNameFormat),
		}
	}
	view.Previous, view.Next = link(month.AddDate(0, -1, 0)), link(month.AddDate(0, 1, 0))
	view.Earlier, view.Later = link(result.Earlier), link(result.Later)
	view.TodayURL = calendarURL(path+"/calendar", rest, "", rawDate, "").String()
	view.Total = result.Total
	for at := month; at.Month() == month.Month(); at = at.AddDate(0, 0, 1) {
		date := at.Format(time.DateOnly)
		day := calendarDay{
			Date:   date,
			Number: at.Day(),
			Name:   at.Format("Monday, 2 January"),
			Today:  date == now.Format(time.DateOnly),
			URL:    calendarURL(path, rest, view.Month, source.Name, date).String(),
		}
		if at.Day() <= len(result.Days) {
			placed := result.Days[at.Day()-1]
			day.Count, day.Entries = placed.Count, placed.Entries
			day.More = placed.Count - int64(len(placed.Entries))
		}
		view.Days = append(view.Days, day)
	}

	page["pageTitle"] = title
	page["calendar"] = view
	return page
}

// calendarFilters is the request the page's filters are read from. The month
// shows every day, so a day left in the address must not narrow it.
func calendarFilters(request *http.Request) *http.Request {
	month, date, day, rest := calendarParams(request)
	if day == "" {
		return request
	}
	clone := request.Clone(request.Context())
	clone.URL = calendarURL(request.URL.Path, rest, month, date, "")
	return clone
}

func ResourceCalendarContextProvider(context ResourcePageContext) func(request *http.Request) pongo2.Context {
	timeline := ResourceTimelineContextProvider(context)
	return func(request *http.Request) pongo2.Context {
		page := timeline(calendarFilters(request))
		query, ok := page["parsedQuery"].(query_models.ResourceSearchQuery)
		if !ok {
			return page // an error page
		}
		defaultDate, metaSchema := "", ""
		if carrier, _ := page["listHeaderCarrier"].(*models.ResourceCategory); carrier != nil {
			defaultDate, metaSchema = models.ResolveResourceSectionConfig(&carrier.SectionConfig).CalendarDate, carrier.MetaSchema
		}
		return calendarPage(request, page, "Resources - Calendar", "resources", defaultDate, metaSchema,
			func(date database_scopes.CalendarDate, month time.Time) (*application_context.CalendarMonth[models.Resource], error) {
				return context.GetResourceCalendar(&query, date, month)
			})
	}
}

func NoteCalendarContextProvider(context NotePageContext) func(request *http.Request) pongo2.Context {
	timeline := NoteTimelineContextProvider(context)
	return func(request *http.Request) pongo2.Context {
		page := timeline(calendarFilters(request))
		query, ok := page["parsedQuery"].(query_models.NoteQuery)
		if !ok {
			return page // an error page
		}
		defaultDate, metaSchema := "", ""
		if carrier, _ := page["listHeaderCarrier"].(*models.NoteType); carrier != nil {
			defaultDate, metaSchema = models.ResolveNoteSectionConfig(&carrier.SectionConfig).CalendarDate, carrier.MetaSchema
		}
		return calendarPage(request, page, "Notes - Calendar", "notes", defaultDate, metaSchema,
			func(date database_scopes.CalendarDate, month time.Time) (*application_context.CalendarMonth[models.Note], error) {
				result, err := context.GetNoteCalendar(&query, date, month)
				if err != nil {
					return nil, err
				}
				// Cards carry no token and no blocks (see NoteListContextProvider).
				for _, day := range result.Days {
					for i := range day.Entries {
						day.Entries[i].ShareToken, day.Entries[i].Blocks = nil, nil
					}
				}
				return result, nil
			})
	}
}

func GroupCalendarContextProvider(context GroupPageContext) func(request *http.Request) pongo2.Context {
	timeline := GroupTimelineContextProvider(context)
	return func(request *http.Request) pongo2.Context {
		page := timeline(calendarFilters(request))
		query, ok := page["parsedQuery"].(query_models.GroupQuery)
		if !ok {
			return page // an error page
		}
		defaultDate, metaSchema := "", ""
		if carrier, _ := page["listHeaderCarrier"].(*models.Category); carrier != nil {
			defaultDate, metaSchema = models.ResolveGroupSectionConfig(&carrier.SectionConfig).CalendarDate, carrier.MetaSchema
		}
		return calendarPage(request, page, "Groups - Calendar", "groups", defaultDate, metaSchema,
			func(date database_scopes.CalendarDate, month time.Time) (*application_context.CalendarMonth[models.Group], error) {
				return context.GetGroupCalendar(&query, date, month)
			})
	}
}
