package api_tests

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"mahresources/application_context"
	"mahresources/models"
	"mahresources/models/types"
	"mahresources/mrql"
)

func TestMixedOrder(t *testing.T) { runMixedOrder(t, SetupTestEnv(t)) }

func mixedRows(t *testing.T, tc *TestContext, query string) []application_context.MRQLEntityIdentity {
	t.Helper()
	result, err := tc.AppCtx.ExecuteMRQL(context.Background(), query, 0, 0, nil)
	if err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	if len(result.Warnings) > 0 {
		t.Fatalf("%s: %v", query, result.Warnings)
	}
	if len(result.Order) == 0 { // a query of one type
		for _, n := range result.Notes {
			result.Order = append(result.Order, application_context.MRQLEntityIdentity{EntityType: "note", ID: n.ID})
		}
		for _, g := range result.Groups {
			result.Order = append(result.Order, application_context.MRQLEntityIdentity{EntityType: "group", ID: g.ID})
		}
	}
	return result.Order
}

// Rows of several types come in one order: any LIMIT and OFFSET, and any page
// size, cut the same list, with every row once.
func runMixedOrder(t *testing.T, tc *TestContext) {
	at := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	root := &models.Group{Name: "mixed root"}
	mkSim(t, tc, root)
	// Names the two databases, and Go, fold and sort differently.
	names := []string{"Budget", "Zebra", "apples", "Cars", "Dogs", "Äpfel", "äpfel", "Zoë", "zoe", "Émile", "emil", "_x", "a b", "a-b", "ab", "İx", "ß", "日本"}
	for i, name := range names {
		meta := types.JSON(fmt.Sprintf(`{"mx":true,"rank":%d,"label":%q}`, i%4, name))
		if i%5 == 0 {
			meta = types.JSON(`{"mx":true}`)
		}
		created := at.Add(time.Duration(i%3) * time.Millisecond)
		// Every other name is in two types, so ties have to be broken too.
		if i%2 == 0 || i%3 == 0 {
			mkSim(t, tc, &models.Note{Name: name, Description: name, Meta: meta, CreatedAt: created})
		}
		if i%2 == 1 || i%3 == 0 {
			mkSim(t, tc, &models.Group{Name: name, Description: name, Meta: meta, CreatedAt: created})
		}
		if i%4 == 1 {
			mkSim(t, tc, &models.Resource{Name: name, Description: name, Meta: meta, CreatedAt: created, Hash: fmt.Sprint("mx", i)})
		}
	}

	for _, order := range []string{
		"name", "name DESC", "description", "id", "id DESC", "created", "created DESC, name", "updated", "guid",
		"meta.rank", "meta.rank DESC, name DESC", "meta.label", "",
	} {
		query := `meta.mx = true`
		if order != "" {
			query += " ORDER BY " + order
		}
		all := mixedRows(t, tc, query+" LIMIT 200")
		if len(all) != 29 {
			t.Fatalf("%s: only %d rows", order, len(all))
		}
		for _, size := range []int{1, 2, 7} {
			var walked []application_context.MRQLEntityIdentity
			for offset := 0; offset < len(all); offset += size {
				walked = append(walked, mixedRows(t, tc, fmt.Sprintf("%s LIMIT %d OFFSET %d", query, size, offset))...)
			}
			if !slices.Equal(walked, all) {
				t.Errorf("ORDER BY %s, %d at a time:\ngot  %v\nwant %v", order, size, walked, all)
			}
		}
		// The database sorts one table by the same key the same way.
		for _, entity := range []string{"note", "group"} {
			var got []application_context.MRQLEntityIdentity
			want := mixedRows(t, tc, "type = "+entity+" AND "+query+" LIMIT 200")
			for _, row := range all {
				if row.EntityType == entity {
					got = append(got, row)
				}
			}
			if !slices.Equal(got, want) {
				t.Errorf("ORDER BY %s: the %ss are out of order:\ngot  %v\nwant %v", order, entity, got, want)
			}
		}
	}

	// A pager shows the same list, each page in its order.
	const markup = `[mrql scope="global" query='meta.mx = true ORDER BY name' limit="%d" pager="true"]<i>[property path="Name"] [property path="ID"]</i>[/mrql]`
	one, _ := walkPager(t, tc, "", root.ID, fmt.Sprintf(markup, 100))
	few, _ := walkPager(t, tc, "", root.ID, fmt.Sprintf(markup, 3))
	if len(one) != 29 || !slices.Equal(one, few) {
		t.Errorf("paged by 3:\n%v\nall at once:\n%v", few, one)
	}
}

// The case a reader meets: two notes and two groups on pages of two.
func TestMixedOrderByNameOnPages(t *testing.T) {
	tc := SetupTestEnv(t)
	root := &models.Group{Name: "~root"}
	mkSim(t, tc, root)
	for _, name := range []string{"Budget", "Zebra", "apples"} {
		mkSim(t, tc, &models.Note{Name: name, Description: "few"})
	}
	for _, name := range []string{"Cars", "Dogs"} {
		mkSim(t, tc, &models.Group{Name: name, Description: "few"})
	}
	rows, _ := walkPager(t, tc, "", root.ID, `[mrql scope="global" query='description = "few" ORDER BY name' limit="2" pager="true"]<i>[property path="Name"]</i>[/mrql]`)
	slices.Sort(rows)
	if got := strings.Join(rows, " "); got != "Budget Cars Dogs Zebra apples" {
		t.Errorf("each row belongs on one page, got: %s", got)
	}
	parsed, err := mrql.Parse(`description = "few" ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	explain, err := tc.AppCtx.ExplainMRQL(context.Background(), parsed)
	if err != nil {
		t.Fatal(err)
	}
	if explain.ExecutionShape.MaximumStatements != 4 {
		t.Errorf("explain does not count the merge: %+v", explain.ExecutionShape)
	}
}
