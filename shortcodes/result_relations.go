package shortcodes

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
)

// loadableRelations are the paths a query result loads on demand. Each is one
// record or a short list per row. Lists that can be long (Groups, Notes,
// Resources) are not here: [relations] lists those with a bound.
var loadableRelations = map[string]bool{
	"Owner":                true,
	"Owner.Category":       true,
	"Owner.Owner":          true,
	"Owner.Owner.Category": true,
	"Tags":                 true,
	"Series":               true,
}

// RelationKey names one row of a query result.
type RelationKey struct {
	EntityType string
	EntityID   uint
}

// RelationRow is one row a relation is read for. Entity carries its foreign
// keys and is never written to.
type RelationRow struct {
	RelationKey
	Entity any
}

// RelatedList is a relation as a table cell shows it: the first few names, by
// id, and how many entities the viewer can see in all.
type RelatedList struct {
	Names []string
	Total int64
}

// RelatedListNames is how many names a RelatedList holds.
const RelatedListNames = 5

// RelationReader reads one relation for every row in one statement: "Owner",
// "Category", "Tags" or "Series", or for a table column an MRQL relation field
// ("groups") or its count ("groups.count"). A row without the relation, or whose
// related record the viewer may not see, is absent from the answer. Tags answers
// a slice, a field or a count a *RelatedList (without names for a count), the
// others a pointer. The values are shared and read-only.
type RelationReader func(ctx context.Context, relation string, rows []RelationRow) (map[RelationKey]any, error)

// ResultRelations loads the relations of one query result's rows. The first
// template that asks for a relation of any row loads it for all of them, so a
// list of fifty rows costs one statement per relation, and a result whose
// templates ask for none costs nothing. A cached result shares its
// ResultRelations with every copy, and the slots of one page may use it
// concurrently. Loaded values are kept here, never written to the rows'
// entities, which those copies share too.
type ResultRelations struct {
	*relationLoads
	// see and fail rewrite what the templates get (Filtered); nil means as is.
	see  func(ctx context.Context, value any) (any, error)
	fail func(error) error
}

type relationLoads struct {
	// rows is the list the relations load for. It is asked for on the first
	// load, so finding the rows may cost something too.
	rows func() []RelationRow
	has  func() map[RelationKey]bool // the keys of rows
	read RelationReader

	mu    sync.Mutex
	calls map[string]*relationCall
	// others are the loads of rows that are not in the list, each on its own.
	others map[RelationKey]*relationLoads
}

// relationCall is one relation of one result: done closes when values and err
// are set, and neither changes afterwards.
type relationCall struct {
	done   chan struct{}
	values map[RelationKey]any
	err    error
	retry  bool // the asking render was stopped: err says nothing about the relation
}

// NewResultRelations returns the relations of rows. A row listed twice (an
// entity in two buckets) is read once.
func NewResultRelations(rows []RelationRow, read RelationReader) *ResultRelations {
	return NewLazyRelations(func() []RelationRow { return rows }, read)
}

// NewLazyRelations is NewResultRelations over rows that are only collected when
// a template asks for a relation. It serves the cards of a page as it does the
// rows of a result.
func NewLazyRelations(rows func() []RelationRow, read RelationReader) *ResultRelations {
	return &ResultRelations{relationLoads: newRelationLoads(rows, read)}
}

func newRelationLoads(rows func() []RelationRow, read RelationReader) *relationLoads {
	unique := sync.OnceValue(func() []RelationRow { return uniqueRelationRows(rows()) })
	return &relationLoads{
		rows: unique,
		has: sync.OnceValue(func() map[RelationKey]bool {
			has := make(map[RelationKey]bool, len(unique()))
			for _, row := range unique() {
				has[row.RelationKey] = true
			}
			return has
		}),
		read:  read,
		calls: map[string]*relationCall{},
	}
}

// loadsOf returns the loads that cover row: the shared ones, or for a row the
// list does not have, ones of its own.
func (l *relationLoads) loadsOf(row RelationRow) *relationLoads {
	if l.has()[row.RelationKey] {
		return l
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.others[row.RelationKey] == nil {
		if l.others == nil {
			l.others = map[RelationKey]*relationLoads{}
		}
		l.others[row.RelationKey] = newRelationLoads(func() []RelationRow { return []RelationRow{row} }, l.read)
	}
	return l.others[row.RelationKey]
}

// AttachRelations gives every row of result one shared ResultRelations.
func AttachRelations(result *QueryResult, read RelationReader) {
	var rows []RelationRow
	each := func(visit func(*QueryResultItem)) {
		for i := range result.Items {
			visit(&result.Items[i])
		}
		for g := range result.Groups {
			for i := range result.Groups[g].Items {
				visit(&result.Groups[g].Items[i])
			}
		}
	}
	each(func(it *QueryResultItem) {
		rows = append(rows, RelationRow{RelationKey{it.EntityType, it.EntityID}, it.Entity})
	})
	if len(rows) == 0 {
		return
	}
	relations := NewResultRelations(rows, read)
	each(func(it *QueryResultItem) { it.Relations = relations })
}

func uniqueRelationRows(rows []RelationRow) []RelationRow {
	seen := make(map[RelationKey]bool, len(rows))
	out := make([]RelationRow, 0, len(rows))
	for _, row := range rows {
		if !seen[row.RelationKey] {
			seen[row.RelationKey] = true
			out = append(out, row)
		}
	}
	return out
}

// Filtered returns relations that share r's loads and pass every value through
// see and every failure through fail.
func (r *ResultRelations) Filtered(see func(ctx context.Context, value any) (any, error), fail func(error) error) *ResultRelations {
	if r == nil {
		return nil
	}
	return &ResultRelations{relationLoads: r.relationLoads, see: see, fail: fail}
}

// resolve walks the leading part of path that names loadable relations of row.
// What row's entity already carries is used as it is. It returns the last
// related value and the rest of the path. handled is false when path does not
// start with one. A nil value with handled set is a relation the row does not
// have, or one the viewer may not see.
func (r *ResultRelations) resolve(ctx context.Context, row RelationRow, path string) (value any, rest string, handled bool, err error) {
	relation, rest := splitLoadableRelation(path)
	if r == nil || relation == "" || relation == "Series" && row.EntityType != "resource" {
		return nil, path, false, nil
	}
	if value, ok := carriedRelation(row.Entity, relation); ok {
		return value, rest, true, nil
	}
	covering := &ResultRelations{relationLoads: r.loadsOf(row), see: r.see, fail: r.fail}
	value, err = covering.value(ctx, row.RelationKey, relation)
	return value, rest, true, err
}

// carriedRelation follows relation over what entity already has loaded.
func carriedRelation(entity any, relation string) (any, bool) {
	for _, name := range strings.Split(relation, ".") {
		next, ok := loadedRelation(entity, name)
		if !ok {
			return nil, false
		}
		entity = next
	}
	return entity, true
}

// value is row's value of relation, as this ResultRelations' templates see it;
// nil when the row has none.
func (r *ResultRelations) value(ctx context.Context, row RelationKey, relation string) (any, error) {
	values, err := r.values(ctx, relation)
	var value any
	if err == nil {
		if value = values[row]; value != nil && r.see != nil {
			value, err = r.see(ctx, value)
		}
	}
	if err != nil {
		if r.fail != nil {
			err = r.fail(err)
		}
		return nil, err
	}
	return value, nil
}

// splitLoadableRelation splits path after its longest loadable prefix.
func splitLoadableRelation(path string) (relation, rest string) {
	for end := 0; end < len(path); {
		next := strings.IndexByte(path[end:], '.')
		stop := len(path)
		if next >= 0 {
			stop = end + next
		}
		if !loadableRelations[path[:stop]] {
			break
		}
		relation, rest = path[:stop], strings.TrimPrefix(path[stop:], ".")
		end = stop + 1
	}
	return relation, rest
}

// values returns relation for every row, loading it on the first call. A call
// already under way is waited for. A failure is kept, so the rows after the
// first neither repeat it nor spend budget on it again, except when the render
// that asked was itself stopped.
func (l *relationLoads) values(ctx context.Context, relation string) (map[RelationKey]any, error) {
	for {
		l.mu.Lock()
		call, waiting := l.calls[relation]
		if !waiting {
			call = &relationCall{done: make(chan struct{})}
			l.calls[relation] = call
		}
		l.mu.Unlock()
		if !waiting {
			l.run(ctx, relation, call)
			return call.values, call.err
		}
		select {
		case <-call.done:
			if !call.retry {
				return call.values, call.err
			}
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
}

func (l *relationLoads) run(ctx context.Context, relation string, call *relationCall) {
	// Set first, so waiters are released with an error if the reader panics.
	call.err, call.retry = errors.New("the relation was not loaded"), true
	defer func() {
		if call.retry {
			l.mu.Lock()
			delete(l.calls, relation)
			l.mu.Unlock()
		}
		close(call.done)
	}()
	values, err := l.load(ctx, relation)
	call.values, call.err = values, err
	call.retry = err != nil && ctx.Err() != nil
}

func (l *relationLoads) load(ctx context.Context, relation string) (map[RelationKey]any, error) {
	name, subjects := relation, make(map[RelationKey]RelationRow, len(l.rows()))
	if cut := strings.LastIndexByte(relation, '.'); cut >= 0 && loadableRelations[relation] {
		// A relation of a related record: its rows are the records the step
		// before loaded.
		parents, err := l.values(ctx, relation[:cut])
		if err != nil {
			return nil, err
		}
		name = relation[cut+1:]
		for key, parent := range parents {
			if id, ok := relatedGroupID(parent); ok {
				subjects[key] = RelationRow{RelationKey{"group", id}, parent}
			}
		}
	} else {
		for _, row := range l.rows() {
			subjects[row.RelationKey] = row
		}
	}

	values := make(map[RelationKey]any, len(subjects))
	var missing []RelationRow
	for _, row := range l.rows() {
		subject, ok := subjects[row.RelationKey]
		if !ok {
			continue
		}
		if value, ok := loadedRelation(subject.Entity, name); ok {
			values[row.RelationKey] = value
		} else {
			missing = append(missing, subject)
		}
	}
	missing = uniqueRelationRows(missing)
	if len(missing) == 0 {
		return values, nil
	}
	read, err := l.read(ctx, name, missing)
	if err != nil {
		return nil, err
	}
	for key, subject := range subjects {
		if _, ok := values[key]; ok {
			continue
		}
		if value, ok := read[subject.RelationKey]; ok {
			values[key] = value
		}
	}
	return values, nil
}

// loadedRelation returns the relation an entity already carries. A nil pointer
// or a nil slice is one nobody loaded; a loaded list without members is an
// empty slice.
func loadedRelation(entity any, name string) (any, bool) {
	v := reflect.Indirect(reflect.ValueOf(entity))
	if v.Kind() != reflect.Struct {
		return nil, false
	}
	f := v.FieldByName(name)
	if !f.IsValid() || (f.Kind() != reflect.Ptr && f.Kind() != reflect.Slice) || f.IsNil() {
		return nil, false
	}
	return f.Interface(), true
}

func relatedGroupID(group any) (uint, bool) {
	v := reflect.Indirect(reflect.ValueOf(group))
	if v.Kind() != reflect.Struct {
		return 0, false
	}
	id := v.FieldByName("ID")
	if !id.IsValid() || !id.CanUint() {
		return 0, false
	}
	return uint(id.Uint()), true
}

// requestContext is the context of the render ctx belongs to, for a handler
// that is not handed one.
func (ctx MetaShortcodeContext) requestContext() context.Context {
	if ctx.meter != nil && ctx.meter.ctx != nil {
		return ctx.meter.ctx
	}
	return context.Background()
}

// property resolves a [property] path on the context's entity. On a card or a row
// of a query result it loads the relations the path crosses. An error means a
// relation could not be read, which is neither "none" nor an empty value.
func (ctx MetaShortcodeContext) property(path string) (reflect.Value, bool, error) {
	value, rest, handled, err := ctx.Relations.resolve(ctx.requestContext(), RelationRow{RelationKey{ctx.EntityType, ctx.EntityID}, ctx.Entity}, path)
	if err != nil {
		return reflect.Value{}, false, fmt.Errorf("could not load the related records: %w", err)
	}
	if !handled {
		field, ok := traversePropertyPath(ctx.Entity, path, ctx.credentialsVisible)
		return field, ok, nil
	}
	if value == nil {
		return reflect.Value{}, false, nil
	}
	if rest == "" {
		return reflect.ValueOf(value), true, nil
	}
	field, ok := traversePropertyPath(value, rest, ctx.credentialsVisible)
	return field, ok, nil
}

// relationErrorHTML renders a relation that could not be read: the inert
// comment on a surface that runs no queries, the visible inline error
// otherwise. Never the default= text, which would read as "none".
func relationErrorHTML(err error) string {
	if errors.Is(err, ErrQueryUnavailable) {
		return unavailableComment(err)
	}
	return mrqlErrorHTML(err, true)
}
