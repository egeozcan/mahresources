package application_context

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"mahresources/auth"
	"mahresources/models"
	"mahresources/mrql"
)

// giveNameLookupsTime keeps a loaded test machine from cutting lookups off.
func giveNameLookupsTime(t *testing.T) {
	t.Helper()
	before := MRQLNameLookupTimeout
	MRQLNameLookupTimeout = time.Minute
	t.Cleanup(func() { MRQLNameLookupTimeout = before })
}

func hintMessages(t *testing.T, ctx *MahresourcesContext, query string) []string {
	t.Helper()
	parsed, err := mrql.Parse(query)
	require.NoError(t, err, query)
	require.NoError(t, mrql.Validate(parsed), query)
	return ctx.MRQLHintMessages(context.Background(), parsed)
}

func TestMRQLNameHints(t *testing.T) {
	checkMRQLNameHints(t, createTestContext(t))
}

func TestMRQLNameHintsWithinScope(t *testing.T) {
	checkMRQLNameHintsWithinScope(t, createTestContext(t))
}

func checkMRQLNameHints(t *testing.T, ctx *MahresourcesContext) {
	giveNameLookupsTime(t)
	require.NoError(t, ctx.db.Create(&[]models.Tag{{Name: "vacation"}, {Name: "vacate"}, {Name: "cat"}, {Name: "Say \"hi\""}}).Error)
	require.NoError(t, ctx.db.Create(&models.Group{Name: "Acme Corp"}).Error)
	require.NoError(t, ctx.db.Create(&models.Category{Name: "Person"}).Error)
	require.NoError(t, ctx.db.Create(&models.ResourceCategory{Name: "Photos"}).Error)
	require.NoError(t, ctx.db.Create(&models.NoteType{Name: "Minutes"}).Error)

	for _, c := range []struct {
		query string
		want  []string
	}{
		{`tags = "VACATION"`, nil},
		{`tags = "vacaton"`, []string{`No tag named "vacaton". Did you mean "vacation"?`}},
		{`tags != "vactaion"`, []string{`No tag named "vactaion". Did you mean "vacation"?`}},
		// The first letter may be the wrong one.
		{`tags = "wacation"`, []string{`No tag named "wacation". Did you mean "vacation"?`}},
		{`tags = "holiday"`, []string{`No tag named "holiday".`}},
		// One edit for a short name, not two.
		{`tags = "car"`, []string{`No tag named "car". Did you mean "cat"?`}},
		{`tags = "cor"`, []string{`No tag named "cor".`}},
		{`tags IN ("vacation", "vacaton", "Vacaton")`, []string{`No tag named "vacaton". Did you mean "vacation"?`}},
		{`tags ~ "vacaton"`, nil},
		{`name = "vacaton"`, nil},
		{`type = resource AND owner = "Acme Crop"`, []string{`No group named "Acme Crop". Did you mean "Acme Corp"?`}},
		{`type = group AND parent.name = "acme corp"`, nil},
		{`type = group AND category = "Persons"`, []string{`No category named "Persons". Did you mean "Person"?`}},
		{`type = resource AND category = "Photo"`, []string{`No resource category named "Photo". Did you mean "Photos"?`}},
		{`type = note AND noteType = "Minute"`, []string{`No note type named "Minute". Did you mean "Minutes"?`}},
		{`tags = "a1" OR tags = "b2" OR tags = "c3" OR tags = "d4" OR tags = "e5" OR tags = "f6" OR tags = "g7"`,
			[]string{`No tag named "a1".`, `No tag named "b2".`, `No tag named "c3".`, `No tag named "d4".`, `No tag named "e5".`, `And 2 more unknown names.`}},
	} {
		require.Equal(t, c.want, hintMessages(t, ctx, c.query), c.query)
	}
}

func checkMRQLNameHintsWithinScope(t *testing.T, ctx *MahresourcesContext) {
	giveNameLookupsTime(t)
	root := models.Group{Name: "Family"}
	require.NoError(t, ctx.db.Create(&root).Error)
	require.NoError(t, ctx.db.Create(&models.Group{Name: "Children", OwnerId: &root.ID}).Error)
	require.NoError(t, ctx.db.Create(&models.Group{Name: "Secret plans"}).Error)
	require.NoError(t, ctx.db.Create(&models.Tag{Name: "vacation"}).Error)

	confined := ctx.WithMRQLPrincipal(context.Background(), &auth.Principal{Role: models.RoleUser, ScopeGroupID: &root.ID})
	require.Nil(t, hintMessages(t, confined, `type = resource AND owner = "Children"`))
	require.Equal(t, []string{`No group named "Childen". Did you mean "Children"?`},
		hintMessages(t, confined, `type = resource AND owner = "Childen"`))
	// A hidden group reads as a missing one, and is never suggested.
	require.Equal(t, []string{`No group named "Secret plans".`}, hintMessages(t, confined, `type = resource AND owner = "Secret plans"`))
	require.Equal(t, []string{`No group named "Secret plan".`}, hintMessages(t, confined, `type = resource AND owner = "Secret plan"`))
	require.Equal(t, []string{`No tag named "vacaton". Did you mean "vacation"?`}, hintMessages(t, confined, `tags = "vacaton"`))

	// A principal that must be confined and has no group sees no group.
	denied := ctx.WithMRQLPrincipal(context.Background(), &auth.Principal{Role: models.RoleGuest})
	require.Equal(t, []string{`No group named "Children".`}, hintMessages(t, denied, `type = resource AND owner = "Children"`))
	require.Equal(t, []string{`No group named "Childen".`}, hintMessages(t, denied, `type = resource AND owner = "Childen"`))
}

func TestMRQLNameHintsGiveUpOutOfTime(t *testing.T) {
	ctx := createTestContext(t)
	giveNameLookupsTime(t)
	MRQLNameLookupTimeout = time.Nanosecond
	require.Empty(t, hintMessages(t, ctx, `tags = "vacaton"`))
}

func TestMRQLValidationPositionsAreInTheTextAsSent(t *testing.T) {
	ctx := createTestContext(t)
	giveNameLookupsTime(t)
	at := func(text, literal string) int { return strings.Index(text, literal) }

	full := " \n\ttype = note AND tags = \"nope\""
	got := ctx.ValidateMRQLWithHints(context.Background(), full)
	require.True(t, got.Valid)
	require.Equal(t, []mrql.Hint{{Message: `No tag named "nope".`, Pos: at(full, `"nope"`), Length: 6}}, got.Hints)

	filter := `   tags = "nope"`
	got = ctx.ValidateMRQLFilter(context.Background(), mrql.EntityNote, filter)
	require.True(t, got.Valid)
	require.Equal(t, []mrql.Hint{{Message: `No tag named "nope".`, Pos: at(filter, `"nope"`), Length: 6}}, got.Hints)

	bad := `  bogus = 1 AND tags = "nope"`
	got = ctx.ValidateMRQLFilter(context.Background(), mrql.EntityNote, bad)
	require.False(t, got.Valid)
	require.Empty(t, got.Hints)
	require.Equal(t, 2, got.Errors[0]["pos"])
	require.Equal(t, 2, ctx.ValidateMRQLWithHints(context.Background(), bad).Errors[0]["pos"])
}

func TestEditDistance(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{
		{"cat", "cat", 0}, {"cat", "car", 1}, {"cat", "cats", 1}, {"cat", "act", 1},
		{"corp", "crop", 1}, {"vacation", "vactaoin", 2}, {"kitten", "sitting", 3}, {"a", "abcd", 3},
	} {
		require.Equal(t, c.want, editDistance([]rune(c.a), []rune(c.b), 2), "%s to %s", c.a, c.b)
	}
}
