package shortcodes

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"mahresources/models"
)

// fakeRelated answers the relations of note rows: note n is owned by group
// 1000+n, whose category is "Client" and whose own owner is group 1. Notes with
// an id over 900 have no owner. It counts reads per relation.
type fakeRelated struct {
	mu    sync.Mutex
	reads map[string]int
	rows  map[string]int
	err   error
}

func (f *fakeRelated) read(_ context.Context, relation string, rows []RelationRow) (map[RelationKey]any, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.reads == nil {
		f.reads, f.rows = map[string]int{}, map[string]int{}
	}
	f.reads[relation]++
	f.rows[relation] += len(rows)
	if f.err != nil {
		return nil, f.err
	}
	out := map[RelationKey]any{}
	for _, row := range rows {
		switch relation {
		case "Tags":
			if row.EntityID > 900 {
				out[row.RelationKey] = []*models.Tag{}
			} else {
				out[row.RelationKey] = []*models.Tag{{Name: fmt.Sprintf("tag-%d", row.EntityID)}, {Name: "shared"}}
			}
		case "Category":
			out[row.RelationKey] = &models.Category{Name: "Client"}
		case "Owner":
			switch {
			case row.EntityType == "note" && row.EntityID <= 900:
				out[row.RelationKey] = &models.Group{ID: 1000 + row.EntityID, Name: fmt.Sprintf("owner-%d", row.EntityID)}
			case row.EntityType == "group" && row.EntityID > 1000:
				out[row.RelationKey] = &models.Group{ID: 1, Name: "root"}
			}
		}
	}
	return out, nil
}

func noteResult(ids ...uint) *QueryResult {
	r := &QueryResult{EntityType: "note", Mode: "flat"}
	for _, id := range ids {
		r.Items = append(r.Items, QueryResultItem{EntityType: "note", EntityID: id, Entity: &models.Note{ID: id, Name: fmt.Sprintf("note-%d", id)}})
	}
	return r
}

func relatedNotesExecutor(f *fakeRelated, ids ...uint) QueryExecutor {
	return func(context.Context, string, QueryOptions) (*QueryResult, error) {
		r := noteResult(ids...)
		AttachRelations(r, f.read)
		return r, nil
	}
}

func idRange(n uint) []uint {
	ids := make([]uint, n)
	for i := range ids {
		ids[i] = uint(i) + 1
	}
	return ids
}

func TestResultRowsLoadEachRelationOnce(t *testing.T) {
	f := &fakeRelated{}
	body := `<li>[property path="Name"]|[property path="Owner.Name"]|[property path="Owner.Category.Name"]|[property path="Owner.Owner.Name"]|[property path="Tags" format="list"]|[property path="Tags.0.Name"]</li>`
	out := Process(context.Background(), `[mrql query="type=note"]`+body+`[/mrql]`, MetaShortcodeContext{}, nil, relatedNotesExecutor(f, idRange(50)...))

	for _, id := range idRange(50) {
		assert.Contains(t, out, fmt.Sprintf("<li>note-%d|owner-%d|Client|root|tag-%d, shared|tag-%d</li>", id, id, id, id))
	}
	// Owner is read twice: once for the notes, once for the notes' owners.
	assert.Equal(t, map[string]int{"Owner": 2, "Category": 1, "Tags": 1}, f.reads)
	assert.Equal(t, 100, f.rows["Owner"])
}

func TestResultRowsLoadNothingUnasked(t *testing.T) {
	f := &fakeRelated{}
	out := Process(context.Background(), `[mrql query="type=note"][property path="Name"] [property path="OwnerId"][/mrql]`, MetaShortcodeContext{}, nil, relatedNotesExecutor(f, 1, 2))
	assert.Contains(t, out, "note-2")
	assert.Empty(t, f.reads)
}

func TestResultRowWithoutARelationUsesTheDefault(t *testing.T) {
	f := &fakeRelated{}
	out := Process(context.Background(), `[mrql query="type=note"]<li>[property path="Owner.Name" default="Unassigned"]/[property path="Owner.Category.Name" default="none"]/[property path="Tags" format="list" default="untagged"]</li>[/mrql]`,
		MetaShortcodeContext{}, nil, relatedNotesExecutor(f, 1, 901))
	assert.Contains(t, out, "<li>owner-1/Client/tag-1, shared</li>")
	assert.Contains(t, out, "<li>Unassigned/none/untagged</li>")
	assert.Equal(t, 1, f.rows["Category"], "the category is read for the one owner there is")
}

func TestARelationThatFailedIsAVisibleErrorOnEveryRow(t *testing.T) {
	f := &fakeRelated{err: errors.New("disk <gone>")}
	out := Process(context.Background(), `[mrql query="type=note"]<li>[property path="Owner.Name" default="Unassigned"] [property path="Owner.Category.Name" default="none"][calc expr="property.Owner.ID" default="0"]</li>[/mrql]`,
		MetaShortcodeContext{}, nil, relatedNotesExecutor(f, 1, 2, 3))
	assert.Equal(t, 9, strings.Count(out, `<span class="mrql-error`))
	assert.Contains(t, out, "disk &lt;gone&gt;")
	assert.NotContains(t, out, "Unassigned")
	assert.NotContains(t, out, "none")
	assert.Equal(t, 1, f.reads["Owner"], "a failure is not repeated for each row")
}

func TestARelationOnASurfaceWithoutQueriesIsAComment(t *testing.T) {
	f := &fakeRelated{err: ErrQueryUnavailable}
	out := Process(context.Background(), `[mrql query="type=note"][property path="Owner.Name" default="Unassigned"][/mrql]`, MetaShortcodeContext{}, nil, relatedNotesExecutor(f, 1))
	assert.Contains(t, out, "<!--")
	assert.NotContains(t, out, "mrql-error")
	assert.NotContains(t, out, "Unassigned")
}

func TestResultRelationsKeepWhatTheRowCarries(t *testing.T) {
	f := &fakeRelated{}
	preloaded := &models.Group{ID: 7, Name: "preloaded"}
	exec := func(context.Context, string, QueryOptions) (*QueryResult, error) {
		r := noteResult(1)
		n := r.Items[0].Entity.(*models.Note)
		n.Owner, n.Tags = preloaded, []*models.Tag{}
		AttachRelations(r, f.read)
		return r, nil
	}
	out := Process(context.Background(), `[mrql query="type=note"]([property path="Owner.Name"])([property path="Tags" default="untagged"])[/mrql]`, MetaShortcodeContext{}, nil, exec)
	assert.Contains(t, out, "(preloaded)(untagged)")
	assert.Empty(t, f.reads)
}

func TestLoadingARelationLeavesTheCachedRowsAlone(t *testing.T) {
	f := &fakeRelated{}
	cached := noteResult(1, 2)
	AttachRelations(cached, f.read)
	exec := func(context.Context, string, QueryOptions) (*QueryResult, error) {
		return cloneQueryResult(cached), nil
	}
	Process(context.Background(), `[mrql query="type=note"][property path="Owner.Category.Name"][property path="Tags"][/mrql]`, MetaShortcodeContext{}, nil, exec)
	for _, it := range cached.Items {
		n := it.Entity.(*models.Note)
		assert.Nil(t, n.Owner)
		assert.Nil(t, n.Tags)
	}
}

func TestConcurrentSlotsShareOneLoad(t *testing.T) {
	var queries atomic.Int64
	f := &fakeRelated{}
	slow := func(ctx context.Context, relation string, rows []RelationRow) (map[RelationKey]any, error) {
		time.Sleep(5 * time.Millisecond)
		return f.read(ctx, relation, rows)
	}
	exec := BudgetedExecutor(func(context.Context, string, QueryOptions) (*QueryResult, error) {
		queries.Add(1)
		r := noteResult(idRange(20)...)
		AttachRelations(r, slow)
		return r, nil
	}, nil)
	ctx := WithQueryBudget(context.Background(), 0)
	const tpl = `[mrql query="type=note"]<li>[property path="Owner.Name"] [property path="Owner.Category.Name"] [property path="Tags" format="list"]</li>[/mrql]`
	want := Process(ctx, tpl, MetaShortcodeContext{}, nil, exec)
	assert.Contains(t, want, "<li>owner-20 Client tag-20, shared</li>")

	f.reads = nil
	exec2 := WithQueryBudget(context.Background(), 0)
	// The slots start with the rows cached, so they all share one result.
	if _, err := exec(exec2, "type=note", QueryOptions{Limit: defaultMRQLShortcodeLimit, Buckets: defaultMRQLShortcodeBuckets}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			assert.Contains(t, Process(exec2, tpl, MetaShortcodeContext{}, nil, exec), "<li>owner-20 Client tag-20, shared</li>")
		}()
	}
	wg.Wait()
	assert.Equal(t, map[string]int{"Owner": 1, "Category": 1, "Tags": 1}, f.reads)
	assert.Equal(t, int64(2), queries.Load(), "one query per page")
}

func TestAStoppedRenderDoesNotFailTheOthers(t *testing.T) {
	started := make(chan struct{})
	var reads atomic.Int64
	read := func(ctx context.Context, _ string, rows []RelationRow) (map[RelationKey]any, error) {
		if reads.Add(1) == 1 {
			close(started)
			<-ctx.Done()
			return nil, ctx.Err()
		}
		return map[RelationKey]any{rows[0].RelationKey: &models.Group{ID: 5, Name: "found"}}, nil
	}
	row := RelationRow{RelationKey{"note", 1}, &models.Note{ID: 1}}
	relations := NewResultRelations([]RelationRow{row}, read)

	first, cancel := context.WithCancel(context.Background())
	firstErr := make(chan error, 1)
	go func() {
		_, _, _, err := relations.resolve(first, row, "Owner.Name")
		firstErr <- err
	}()
	<-started
	second := make(chan any, 1)
	go func() {
		value, _, _, err := relations.resolve(context.Background(), row, "Owner.Name")
		assert.NoError(t, err)
		second <- value
	}()
	cancel()
	assert.ErrorIs(t, <-firstErr, context.Canceled)
	if group, ok := (<-second).(*models.Group); !ok || group.Name != "found" {
		t.Fatalf("the waiting render got %v", group)
	}
}

func TestSplitLoadableRelation(t *testing.T) {
	for path, want := range map[string][2]string{
		"Name":                      {"", ""},
		"OwnerId":                   {"", ""},
		"Owner":                     {"Owner", ""},
		"Owner.Name":                {"Owner", "Name"},
		"Owner.CategoryId":          {"Owner", "CategoryId"},
		"Owner.Category.Name":       {"Owner.Category", "Name"},
		"Owner.Owner.Category.Name": {"Owner.Owner.Category", "Name"},
		"Owner.Owner.Owner.Name":    {"Owner.Owner", "Owner.Name"},
		"Tags.0.Name":               {"Tags", "0.Name"},
		"Groups.0.Name":             {"", ""},
	} {
		relation, rest := splitLoadableRelation(path)
		if relation != want[0] || relation != "" && rest != want[1] {
			t.Errorf("%s: got %q, %q; want %v", path, relation, rest, want)
		}
	}
}

func TestUsingLoadsTheRelationsOfItsEntity(t *testing.T) {
	f := &fakeRelated{}
	out := Process(context.Background(), `[using query="type=note"][property path="Owner.Name"][/using]`, MetaShortcodeContext{}, nil, relatedNotesExecutor(f, 3))
	assert.Contains(t, out, "owner-3")
}
