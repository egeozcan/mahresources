package mrql

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"gorm.io/gorm"
)

// countRawReads counts the statements db reads through Raw(...).Scan.
func countRawReads(t *testing.T, db *gorm.DB) *int {
	t.Helper()
	n := new(int)
	name := "test:count_raw_reads"
	if err := db.Callback().Row().Before("gorm:row").Register(name, func(*gorm.DB) { *n++ }); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Callback().Row().Remove(name) })
	return n
}

func TestGroupsWithinAgreesWithSubtree(t *testing.T) { checkGroupsWithin(t, setupTestDB(t)) }

// checkGroupsWithin compares the walk up with the walk down on random trees,
// which here may hold cycles, as a direct edit of the database can make.
func checkGroupsWithin(t *testing.T, db *gorm.DB) {
	const first, count = 100, 40
	rng := rand.New(rand.NewSource(1))
	var candidates []uint
	for i := uint(0); i < count; i++ {
		candidates = append(candidates, first+i)
		if err := db.Create(&testGroup{ID: first + i, Name: fmt.Sprint("g", i), Meta: `{}`}).Error; err != nil {
			t.Fatal(err)
		}
	}
	candidates = append(candidates, 1, 2, 9999)
	for round := 0; round < 60; round++ {
		for i := uint(0); i < count; i++ {
			var owner *uint
			if rng.Intn(6) > 0 {
				id := first + uint(rng.Intn(count))
				owner = &id
			}
			if err := db.Table("groups").Where("id = ?", first+i).Update("owner_id", owner).Error; err != nil {
				t.Fatal(err)
			}
		}
		root := first + uint(rng.Intn(count))
		if round == 0 {
			root = 9999 // no such group
		}
		var subtree []uint
		if err := db.Raw(SubtreeCTE, root).Scan(&subtree).Error; err != nil {
			t.Fatal(err)
		}
		want := map[uint]bool{}
		for _, id := range subtree {
			want[id] = true
		}
		within, err := GroupsWithin(db, root, candidates)
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range candidates {
			if within[id] != want[id] {
				t.Fatalf("round %d, root %d: group %d is within = %v, want %v", round, root, id, within[id], want[id])
			}
		}
	}
	if within, err := GroupsWithin(db, 0, candidates); err != nil || len(within) > 0 {
		t.Fatalf("root 0 holds %v, %v", within, err)
	}
}

func TestScopeLookupReadsNamesTogether(t *testing.T) { checkScopeLookup(t, setupTestDB(t)) }

func checkScopeLookup(t *testing.T, db *gorm.DB) {
	const many = 300
	work := uint(2)
	var groups []testGroup
	for i := 0; i < many; i++ {
		groups = append(groups, testGroup{ID: uint(100 + i), Name: fmt.Sprintf("Album %d", i), OwnerID: &work, Meta: `{}`})
	}
	if err := db.CreateInBatches(groups, 100).Error; err != nil {
		t.Fatal(err)
	}
	var names, ors []string
	for i := 0; i < many; i++ {
		names = append(names, fmt.Sprintf(`"album %d"`, i))
		ors = append(ors, fmt.Sprintf(`scope = "ALBUM %d"`, i))
	}
	reads := countRawReads(t, db)
	for _, c := range []struct {
		query string
		want  int
	}{
		{`type = resource AND scope IN (` + strings.Join(names, ", ") + `)`, many},
		{`type = resource AND (` + strings.Join(ors, " OR ") + `)`, 1},
		{`type = resource AND scope IN (100, 101, "Album 7", "album 7")`, 4},
	} {
		for _, root := range []uint{0, 1, 2} {
			q := parseValidated(t, c.query)
			lookup := NewScopeLookup(root)
			var conditions []*ScopeCondition
			visitScopeConditions(q, func(cond *ScopeCondition) { conditions = append(conditions, cond) })
			*reads = 0
			for i, cond := range conditions {
				ids, err := lookup.Condition(db, q, cond)
				if err != nil {
					t.Fatal(err)
				}
				if len(ids) != c.want || (len(conditions) > 1 && ids[0] != uint(100+i)) {
					t.Fatalf("%.60s: condition %d names %v", c.query, i, ids)
				}
			}
			if *reads > 4 {
				t.Errorf("%.60s within %d: %d statements, want at most 4", c.query, root, *reads)
			}
		}
	}

	// Names that differ in case only match the same groups, and are read once.
	lookup := NewScopeLookup(0)
	cond := parseValidated(t, `type = resource AND scope IN ("work", "WORK", "Work", 2)`).Where.(*BinaryExpr).Right.(*ScopeCondition)
	if ids, err := lookup.Condition(db, nil, cond); err != nil || fmt.Sprint(ids) != "[2 2 2 2]" {
		t.Errorf("got %v, %v", ids, err)
	}
}

// The first value that fails gives the error, whatever is wrong with later ones.
func TestScopeLookupReportsTheFirstError(t *testing.T) {
	db := setupTestDB(t)
	if err := db.Create(&[]testGroup{{ID: 50, Name: "Twin", Meta: `{}`}, {ID: 51, Name: "twin", Meta: `{}`}}).Error; err != nil {
		t.Fatal(err)
	}
	for query, want := range map[string]string{
		`scope IN ("Work", "Nowhere", "Twin")`: `scope group not found: "Nowhere"`,
		`scope IN ("Work", "Twin", "Nowhere")`: "ambiguous scope \"Twin\": found 2 groups:\n  - id=50\n  - id=51\nUse scope = <id> to specify which group.",
		`scope IN (777, "Nowhere")`:            `scope group not found: id 777`,
	} {
		_, err := ResolveScopeCondition(parseValidated(t, query).Where.(*ScopeCondition), db, 0)
		if err == nil || err.Error() != want {
			t.Errorf("%s: got %v, want %s", query, err, want)
		}
	}
}

// A condition missed here would be looked up by itself, in a statement of its own.
func TestVisitScopeConditions(t *testing.T) {
	for query, want := range map[string]int{
		`type = resource AND name = "a"`: 0,
		`type = resource AND (scope = "a" OR NOT (scope != "b")) AND scope IN ("c", "d")`:                       3,
		`type = resource AND scope = "a" COUNT_IF(scope = "b") AS b PERCENT_IF(name = "x" OR scope = "c") AS c`: 3,
		`type = resource GROUP BY contentType COUNT_IF(scope = "b") AS b HAVING COUNT_IF(scope = "c") > 1`:      2,
	} {
		n := 0
		visitScopeConditions(parseValidated(t, query), func(*ScopeCondition) { n++ })
		if n != want {
			t.Errorf("%s: visited %d conditions, want %d", query, n, want)
		}
	}
}
