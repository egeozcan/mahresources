package application_context

import (
	"context"
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"mahresources/constants"
	"mahresources/models"
	"mahresources/mrql"
)

// newLargeSubtree builds a scope root with more groups below it than a name
// lookup reads, beside hidden groups with names like theirs.
func newLargeSubtree(t *testing.T, ctx *MahresourcesContext) (root uint) {
	t.Helper()
	giveNameLookupsTime(t)
	group := func(name string, owner *uint) *uint {
		g := &models.Group{Name: name, OwnerId: owner}
		require.NoError(t, ctx.db.Create(g).Error)
		return &g.ID
	}
	outside := group("Outside World", nil)
	top := group("Album Root", outside)
	branch := group("Branch", top)

	var groups []models.Group
	for i := 0; i < maxSmallSubtree+50; i++ {
		owner := top
		if i%2 == 1 {
			owner = branch
		}
		groups = append(groups, models.Group{Name: fmt.Sprintf("Album %04d", i), OwnerId: owner})
	}
	// These come before every visible name, and fill the first names read.
	for i := 0; i < mrqlGroupCandidates+10; i++ {
		groups = append(groups, models.Group{Name: fmt.Sprintf("Aardvark %04d", i), OwnerId: outside})
	}
	groups = append(groups,
		models.Group{Name: "Zebra Crossing", OwnerId: branch},
		models.Group{Name: "Zebra Hidden", OwnerId: outside},
		models.Group{Name: "Zebra Crossinx", OwnerId: outside},
		models.Group{Name: "Twin", OwnerId: branch},
		models.Group{Name: "twin", OwnerId: outside},
	)
	require.NoError(t, ctx.db.CreateInBatches(groups, 200).Error)
	return *top
}

func TestMRQLGroupNamesInLargeSubtree(t *testing.T) {
	checkMRQLGroupNamesInLargeSubtree(t, createTestContext(t))
}

func checkMRQLGroupNamesInLargeSubtree(t *testing.T, ctx *MahresourcesContext) {
	root := newLargeSubtree(t, ctx)
	c := &mrqlCompleter{db: ctx.db, postgres: ctx.Config.DbType == constants.DbTypePosgres, root: root}
	const limit = 60
	for prefix, wantComplete := range map[string]bool{
		"album":      true, // the list is full
		"Album 000":  true, // there are no more names
		"zeb":        true,
		"album root": true, // its parent lies outside
		"tw":         true,
		"nothing":    true,
		"":           false, // hidden names used up the candidates
		"a":          false,
	} {
		sql, args := c.groupQuery(prefix, limit)
		var want []mrqlGroupName
		require.NoError(t, ctx.db.Raw(sql, args...).Scan(&want).Error)

		tested, complete, err := c.testedGroupNames(ctx.db, prefix, limit)
		require.NoError(t, err)
		require.Equal(t, wantComplete, complete, prefix)
		if complete {
			require.Equal(t, want, tested, prefix)
		} else {
			require.Empty(t, tested, prefix)
		}
		got, err := c.groupNames(ctx.db, prefix, limit)
		require.NoError(t, err)
		require.Equal(t, want, got, prefix)
	}

	ended, cancel := context.WithCancel(context.Background())
	cancel()
	got, err := c.groupNames(ctx.db.WithContext(ended), "album", limit)
	require.Error(t, err)
	require.Empty(t, got)
}

func TestMRQLNameHintsInLargeSubtree(t *testing.T) {
	checkMRQLNameHintsInLargeSubtree(t, createTestContext(t))
}

func checkMRQLNameHintsInLargeSubtree(t *testing.T, ctx *MahresourcesContext) {
	root := newLargeSubtree(t, ctx)
	confined := scopedMRQLContext(ctx, &root)
	for name, want := range map[string][]string{
		"album 0007":     nil,
		"twin":           nil,
		"Zebra Crossing": nil,
		"Zebra Crosing":  {`No group named "Zebra Crosing". Did you mean "Zebra Crossing"?`},
		// One edit from a hidden name, two from a visible one.
		"Zebra Crossinxx": {`No group named "Zebra Crossinxx". Did you mean "Zebra Crossing"?`},
		// The first letter is wrong.
		"Webra Crossing": {`No group named "Webra Crossing". Did you mean "Zebra Crossing"?`},
		// Hidden and missing names read the same.
		"Zebra Hidden":  {`No group named "Zebra Hidden".`},
		"Zebra Hiden":   {`No group named "Zebra Hiden".`},
		"Aardvark 0001": {`No group named "Aardvark 0001".`},
		"Outside World": {`No group named "Outside World".`},
	} {
		require.Equal(t, want, hintMessages(t, confined, `type = resource AND owner = "`+name+`"`), name)
	}

	ended, cancel := context.WithCancel(context.Background())
	cancel()
	require.Empty(t, confined.closestMRQLName(ended, mrql.NameGroup, "Zebra Crosing"))
}

func TestClosestNamesStopWhenTimeIsUp(t *testing.T) {
	wanted := []rune(strings.Repeat("ab", 90) + "xy")
	candidates := make([]nameCandidate, 5000)
	for i := range candidates {
		candidates[i] = nameCandidate{Name: strings.Repeat("ab", 90) + fmt.Sprintf("%02d", i%100)}
	}
	require.Len(t, closestNames(context.Background(), wanted, candidates, 2), len(candidates))

	// The time runs out after the first look at it.
	ctx := &countdownContext{Context: context.Background(), looks: 1}
	require.Empty(t, closestNames(ctx, wanted, candidates, 2))
}

type countdownContext struct {
	context.Context
	looks int
}

func (c *countdownContext) Err() error {
	if c.looks == 0 {
		return context.DeadlineExceeded
	}
	c.looks--
	return nil
}

func TestNoSuggestionForLongNames(t *testing.T) {
	ctx := createTestContext(t)
	giveNameLookupsTime(t)
	for _, length := range []int{maxSuggestionRunes, maxSuggestionRunes + 1} {
		name := strings.Repeat("n", length-1)
		require.NoError(t, ctx.db.Create(&models.Tag{Name: name + "a"}).Error)
		found := ctx.closestMRQLName(context.Background(), mrql.NameTag, name+"b")
		require.Equal(t, length <= maxSuggestionRunes, found != "", "%d runes", length)
	}
}

// editDistance counts only a band of the table. The whole table must agree.
func TestEditDistanceAgreesWithTheWholeTable(t *testing.T) {
	whole := func(a, b []rune) int {
		d := make([][]int, len(a)+1)
		for i := range d {
			d[i] = make([]int, len(b)+1)
			d[i][0] = i
		}
		for j := range d[0] {
			d[0][j] = j
		}
		for i := 1; i <= len(a); i++ {
			for j := 1; j <= len(b); j++ {
				cost := 1
				if a[i-1] == b[j-1] {
					cost = 0
				}
				d[i][j] = min(d[i-1][j]+1, d[i][j-1]+1, d[i-1][j-1]+cost)
				if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
					d[i][j] = min(d[i][j], d[i-2][j-2]+1)
				}
			}
		}
		return d[len(a)][len(b)]
	}
	rng := rand.New(rand.NewSource(1))
	word := func() []rune {
		w := make([]rune, rng.Intn(8))
		for i := range w {
			w[i] = rune('a' + rng.Intn(3))
		}
		return w
	}
	for i := 0; i < 50000; i++ {
		a, b := word(), word()
		for limit := 1; limit <= 3; limit++ {
			if want, got := min(whole(a, b), limit+1), editDistance(a, b, limit); got != want {
				t.Fatalf("%s to %s, limit %d: %d, want %d", string(a), string(b), limit, got, want)
			}
		}
	}
}

func TestSubtreeIsLarge(t *testing.T) {
	ctx := createTestContext(t)
	add := func(owner *uint, n int) []models.Group {
		groups := make([]models.Group, n)
		for i := range groups {
			groups[i] = models.Group{Name: "g", OwnerId: owner}
		}
		require.NoError(t, ctx.db.CreateInBatches(&groups, 200).Error)
		return groups
	}
	large := func(root uint) bool {
		got, err := subtreeIsLarge(ctx.db, root)
		require.NoError(t, err)
		return got
	}
	wide := add(nil, 1)[0].ID
	children := add(&wide, maxSmallSubtree-1)
	require.False(t, large(wide), "the root and its children just fit")
	below := add(&children[7].ID, 1)
	require.True(t, large(wide))
	require.False(t, large(below[0].ID))

	chain := add(nil, maxSmallSubtreeDepth+1)
	for i := 1; i < len(chain); i++ {
		require.NoError(t, ctx.db.Model(&chain[i]).Update("owner_id", chain[i-1].ID).Error)
	}
	require.True(t, large(chain[0].ID), "too deep")
	require.False(t, large(chain[1].ID))

	// A cycle, which only a direct edit of the database makes.
	require.NoError(t, ctx.db.Exec("UPDATE groups SET owner_id = ? WHERE id = ?", chain[3].ID, chain[1].ID).Error)
	require.False(t, large(chain[1].ID))
}
