package template_filters

import (
	"context"
	"reflect"
	"slices"
	"strings"

	"mahresources/models"
	"mahresources/shortcodes"
)

// Cards are the entities one page renders. A detail page loads the cards it
// embeds without their tags, and most of them without their owner. The first
// template that asks for such a relation loads it for every card of the page in
// one statement, as for the rows of a query result, and a page whose templates
// ask for none pays nothing. A page renders on one goroutine.
type Cards struct {
	rows      func() []shortcodes.RelationRow
	relations *shortcodes.ResultRelations
}

type cardsKey struct{}

// WithPageCards binds the cards of a page to its request context. page is the
// data of the page's template; it is searched for entities only when a template
// asks for a relation one of them did not load.
func WithPageCards(ctx context.Context, page map[string]any) context.Context {
	return context.WithValue(ctx, cardsKey{}, &Cards{rows: func() []shortcodes.RelationRow { return pageCardRows(page) }})
}

// WithCards binds cards whose list the caller announces with Show.
func WithCards(ctx context.Context) (context.Context, *Cards) {
	cards := &Cards{}
	return context.WithValue(ctx, cardsKey{}, cards), cards
}

// Show replaces the cards with entities, a slice of groups, notes or resources.
func (c *Cards) Show(entities any) {
	*c = Cards{rows: func() []shortcodes.RelationRow {
		var found cardRows
		found.add(reflect.ValueOf(entities), 0, false)
		return found.rows
	}}
}

// CardRelations returns the shared relations of a list a handler renders itself.
// Each of entities is a group, a note or a resource.
func CardRelations(appCtx ResultRelationsContext, entities []any) *shortcodes.ResultRelations {
	return shortcodes.NewLazyRelations(func() []shortcodes.RelationRow {
		rows := make([]shortcodes.RelationRow, 0, len(entities))
		for _, entity := range entities {
			if row, ok := cardRow(reflect.ValueOf(entity)); ok {
				rows = append(rows, row)
			}
		}
		return rows
	}, BuildRelationReader(appCtx))
}

// attachCardRelations lets metaCtx load the relations its entity lacks,
// together with those of the other cards of the page.
func attachCardRelations(reqCtx context.Context, appCtx ResultRelationsContext, metaCtx *shortcodes.MetaShortcodeContext) {
	cards, _ := reqCtx.Value(cardsKey{}).(*Cards)
	if cards == nil || cards.rows == nil {
		metaCtx.Relations = EntityRelations(appCtx, metaCtx)
		return
	}
	if _, isCard := relationRowOf(metaCtx); !isCard {
		return
	}
	if cards.relations == nil {
		cards.relations = shortcodes.NewLazyRelations(cards.rows, BuildRelationReader(appCtx))
	}
	metaCtx.Relations = cards.relations
}

// EntityRelations returns the relations of the one entity metaCtx renders; nil
// for a category or a type, which has none.
func EntityRelations(appCtx ResultRelationsContext, metaCtx *shortcodes.MetaShortcodeContext) *shortcodes.ResultRelations {
	return entityRelations(metaCtx, BuildRelationReader(appCtx))
}

// ModelPreviewRelations is EntityRelations for a preview a model asked for,
// which writes no log rows.
func ModelPreviewRelations(appCtx ResultRelationsContext, metaCtx *shortcodes.MetaShortcodeContext) *shortcodes.ResultRelations {
	return entityRelations(metaCtx, relationReader(appCtx, false))
}

func entityRelations(metaCtx *shortcodes.MetaShortcodeContext, read shortcodes.RelationReader) *shortcodes.ResultRelations {
	row, ok := relationRowOf(metaCtx)
	if !ok {
		return nil
	}
	return shortcodes.NewResultRelations([]shortcodes.RelationRow{row}, read)
}

func relationRowOf(metaCtx *shortcodes.MetaShortcodeContext) (shortcodes.RelationRow, bool) {
	return cardRow(reflect.ValueOf(metaCtx.Entity))
}

var modelsPackage = reflect.TypeOf(models.Group{}).PkgPath()

// maxCardDepth is how many models lie between a page's own entity and a card:
// a group's relation and the group at its far end are the longest way.
const maxCardDepth = 3

// pageCardRows lists the entities a page can render as cards: those in the
// template's data, and the ones linked to the entity the page is about.
func pageCardRows(page map[string]any) []shortcodes.RelationRow {
	names := make([]string, 0, len(page))
	for name := range page {
		if !strings.HasPrefix(name, "_") {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	var found cardRows
	for _, name := range names {
		found.add(reflect.ValueOf(page[name]), 0, true)
	}
	return found.rows
}

type cardRows struct {
	rows []shortcodes.RelationRow
	seen map[uintptr]bool // the models added, true when followed
}

// add collects the entities of v: an entity, another model that links to some,
// or a list of either. follow is whether an entity's own links are cards too;
// they are for the entity a page is about, not for a card.
func (f *cardRows) add(v reflect.Value, depth int, follow bool) {
	switch v.Kind() {
	case reflect.Interface:
		f.add(v.Elem(), depth, follow)
	case reflect.Slice:
		if modelType(v.Type().Elem()) {
			for i := 0; i < v.Len(); i++ {
				f.add(v.Index(i), depth, false)
			}
		}
	case reflect.Ptr:
		if v.IsNil() || !modelType(v.Type()) {
			return
		}
		if followed, known := f.seen[v.Pointer()]; known && (followed || !follow) {
			return
		}
		if f.seen == nil {
			f.seen = map[uintptr]bool{}
		}
		f.seen[v.Pointer()] = follow
		f.add(v.Elem(), depth, follow)
	case reflect.Struct:
		if !modelType(v.Type()) {
			return
		}
		row, isEntity := cardRow(v)
		if isEntity {
			f.rows = append(f.rows, row)
		}
		if isEntity && !follow || depth == maxCardDepth {
			return
		}
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() {
				f.add(v.Field(i), depth+1, false)
			}
		}
	}
}

// modelType reports whether t is a model or a pointer to one.
func modelType(t reflect.Type) bool {
	if t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	return t.Kind() == reflect.Struct && t.PkgPath() == modelsPackage
}

// cardRow is v, a group, a note or a resource or a pointer to one, as a row.
func cardRow(v reflect.Value) (shortcodes.RelationRow, bool) {
	if !v.IsValid() {
		return shortcodes.RelationRow{}, false
	}
	if v.Kind() == reflect.Struct {
		if !v.CanAddr() {
			copied := reflect.New(v.Type())
			copied.Elem().Set(v)
			v = copied.Elem()
		}
		v = v.Addr()
	}
	row := shortcodes.RelationRow{Entity: v.Interface()}
	switch e := row.Entity.(type) {
	case *models.Group:
		if e == nil {
			return row, false
		}
		row.RelationKey = shortcodes.RelationKey{EntityType: "group", EntityID: e.ID}
	case *models.Note:
		if e == nil {
			return row, false
		}
		row.RelationKey = shortcodes.RelationKey{EntityType: "note", EntityID: e.ID}
	case *models.Resource:
		if e == nil {
			return row, false
		}
		row.RelationKey = shortcodes.RelationKey{EntityType: "resource", EntityID: e.ID}
	default:
		return row, false
	}
	return row, true
}
