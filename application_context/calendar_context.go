package application_context

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"
	"mahresources/models"
	"mahresources/models/database_scopes"
	"mahresources/models/query_models"
	"mahresources/mrql"
)

// calendarEntriesPerDay is how many entities a day of the calendar view shows.
// The rest are behind the link to the day's list.
const calendarEntriesPerDay = 3

// CalendarMonth is a list's entities placed on the days of one month.
type CalendarMonth[T any] struct {
	// Days are the days of the month, the first of them first.
	Days  []CalendarDay[T]
	Total int64
	// Earlier and Later are days in the closest months that have an entity. They
	// are looked up only for a month without any, and zero when there is none.
	Earlier, Later time.Time
}

// CalendarDay is one day: how many entities fall on it, and the first few by
// the time their date carries.
type CalendarDay[T any] struct {
	Date    time.Time
	Count   int64
	Entries []T
}

// GetResourceCalendar places the resources of a list on the days of month by date.
func (ctx *MahresourcesContext) GetResourceCalendar(query *query_models.ResourceSearchQuery, date database_scopes.CalendarDate, month time.Time) (*CalendarMonth[models.Resource], error) {
	return readCalendarMonth(ctx, mrql.EntityResource, query.MRQL, date, month,
		func(ctx *MahresourcesContext, db *gorm.DB) *gorm.DB {
			return database_scopes.ResourceQuery(query, true, ctx.db, ctx.listVisibility())(db.Model(&models.Resource{}))
		},
		func(ctx *MahresourcesContext, ids []uint) ([]models.Resource, error) {
			return ctx.GetResources(0, len(ids), &query_models.ResourceSearchQuery{Ids: ids})
		},
		func(resource models.Resource) uint { return resource.ID })
}

// GetNoteCalendar places the notes of a list on the days of month by date.
func (ctx *MahresourcesContext) GetNoteCalendar(query *query_models.NoteQuery, date database_scopes.CalendarDate, month time.Time) (*CalendarMonth[models.Note], error) {
	return readCalendarMonth(ctx, mrql.EntityNote, query.MRQL, date, month,
		func(ctx *MahresourcesContext, db *gorm.DB) *gorm.DB {
			return database_scopes.NoteQuery(query, true, ctx.db, ctx.listVisibility())(db.Model(&models.Note{}))
		},
		func(ctx *MahresourcesContext, ids []uint) ([]models.Note, error) {
			return ctx.GetNotes(0, len(ids), &query_models.NoteQuery{Ids: ids})
		},
		func(note models.Note) uint { return note.ID })
}

// GetGroupCalendar places the groups of a list on the days of month by date.
func (ctx *MahresourcesContext) GetGroupCalendar(query *query_models.GroupQuery, date database_scopes.CalendarDate, month time.Time) (*CalendarMonth[models.Group], error) {
	return readCalendarMonth(ctx, mrql.EntityGroup, query.MRQL, date, month,
		func(ctx *MahresourcesContext, db *gorm.DB) *gorm.DB {
			return database_scopes.GroupQuery(query, true, ctx.db, ctx.listVisibility())(db.Model(&models.Group{}))
		},
		func(ctx *MahresourcesContext, ids []uint) ([]models.Group, error) {
			return ctx.GetGroups(0, len(ids), &query_models.GroupQuery{Ids: ids})
		},
		func(group models.Group) uint { return group.ID })
}

// readCalendarMonth reads a month in one statement that returns at most
// calendarEntriesPerDay rows for each day, however many entities there are, and
// then loads those entities as the list does.
func readCalendarMonth[T any](
	ctx *MahresourcesContext,
	entity mrql.EntityType,
	expr string,
	date database_scopes.CalendarDate,
	month time.Time,
	filter func(*MahresourcesContext, *gorm.DB) *gorm.DB,
	load func(*MahresourcesContext, []uint) ([]T, error),
	id func(T) uint,
) (*CalendarMonth[T], error) {
	return withMRQLFilterBound(ctx, entity, expr, func(ctx *MahresourcesContext) (*CalendarMonth[T], error) {
		// The list becomes a subquery below, where an error that a callback or a
		// scope leaves on it is lost. So a subtree that could not be read is
		// refused here, and the filters run now rather than through Scopes.
		if sf := ctx.groupScopeFilter(); sf != nil && sf.err != nil {
			return nil, sf.err
		}
		list := func() (*gorm.DB, error) {
			db := filter(ctx, ctx.db)
			if db.Error != nil {
				return nil, db.Error
			}
			return ctx.applyMRQLFilter(db, entity, expr)
		}

		first := time.Date(month.Year(), month.Month(), 1, 0, 0, 0, 0, time.UTC)
		last := first.AddDate(0, 1, -1)
		result := &CalendarMonth[T]{Days: make([]CalendarDay[T], last.Day())}
		for i := range result.Days {
			result.Days[i].Date = first.AddDate(0, 0, i)
		}

		placed, err := list()
		if err != nil {
			return nil, err
		}
		placed = date.Between(first, last)(placed).
			Select(date.ID()+" AS id, ? AS day, ? AS moment", date.Day(ctx.db, first, last), date.Order(ctx.db))
		ranked := ctx.db.Table("(?) AS placed", placed).
			Select("id, day, COUNT(*) OVER (PARTITION BY day) AS total, ROW_NUMBER() OVER (PARTITION BY day ORDER BY moment, id) AS pos")
		var rows []struct {
			ID    uint
			Day   string
			Total int64
		}
		if err := ctx.db.Table("(?) AS ranked", ranked).Where("pos <= ?", calendarEntriesPerDay).
			Order("day, pos").Find(&rows).Error; err != nil {
			return nil, err
		}

		if len(rows) == 0 {
			for _, side := range []struct {
				from  time.Time
				after bool
				found *time.Time
			}{{first, false, &result.Earlier}, {last, true, &result.Later}} {
				db, err := list()
				if err != nil {
					return nil, err
				}
				if *side.found, _, err = date.Nearest(db, side.from, side.after); err != nil {
					return nil, err
				}
			}
			return result, nil
		}

		ids := make([]uint, len(rows))
		for i, row := range rows {
			ids[i] = row.ID
		}
		entities, err := load(ctx, ids)
		if err != nil {
			return nil, err
		}
		byID := make(map[uint]T, len(entities))
		for _, entity := range entities {
			byID[id(entity)] = entity
		}
		for _, row := range rows {
			at, err := time.Parse(time.DateOnly, row.Day)
			if err != nil {
				return nil, err
			}
			day := &result.Days[at.Day()-1]
			if day.Count == 0 {
				day.Count = row.Total
				result.Total += row.Total
			}
			// Deleted since the first statement: the count says it was there.
			if entity, ok := byID[row.ID]; ok {
				day.Entries = append(day.Entries, entity)
			}
		}
		return result, nil
	})
}

// SchemaDateKey is a date that a MetaSchema declares, as the calendar's date
// picker offers it.
type SchemaDateKey struct {
	Path, Title string
}

// SchemaDateKeys lists the date and date-time properties of a MetaSchema, by
// path. A name that holds a dot is left out: as a path it would mean a nested key.
func SchemaDateKeys(schema string) []SchemaDateKey {
	var root map[string]any
	if json.Unmarshal([]byte(schema), &root) != nil {
		return nil
	}
	var out []SchemaDateKey
	var walk func(nodes []map[string]any, prefix string, depth int)
	walk = func(nodes []map[string]any, prefix string, depth int) {
		names := map[string]bool{}
		for _, node := range nodes {
			properties, _ := node["properties"].(map[string]any)
			for name := range properties {
				names[name] = true
			}
		}
		for _, name := range slices.Sorted(maps.Keys(names)) {
			if strings.Contains(name, ".") {
				continue
			}
			children := schemaChildNodes(root, nodes, name)
			key := SchemaDateKey{Path: prefix + name}
			date, object := false, false
			for _, child := range children {
				date = date || child["format"] == "date" || child["format"] == "date-time"
				if _, ok := child["properties"]; ok {
					object = true
				}
				if title, ok := child["title"].(string); ok && key.Title == "" {
					key.Title = title
				}
			}
			if date {
				out = append(out, key)
			}
			if object && depth < mrqlMetaMaxDepth {
				walk(children, key.Path+".", depth+1)
			}
		}
	}
	walk(expandSchemaNode(root, root), "", 1)
	return out
}
