//go:build postgres

package api_tests

import (
	"testing"

	"github.com/stretchr/testify/require"

	"mahresources/models/query_models"
)

// The confinement predicates are raw SQL with a recursive CTE inside a
// correlated EXISTS, so they run on Postgres too.
func TestListFiltersDoNotReadOutsideTheSubtreePostgres(t *testing.T) {
	runListFiltersDoNotReadOutsideTheSubtree(t, SetupPostgresTestEnv(t))
}

func TestRelationTypeGroupFiltersHideInvisibleGroupsPostgres(t *testing.T) {
	runRelationTypeGroupFiltersHideInvisibleGroups(t, SetupPostgresTestEnv(t))
}

// Each inside row is owned by the root and related to OUTSIDE. Exercise the
// grouped note filter and both reverse lookups with Postgres's planner.
func TestMembershipFiltersPostgres(t *testing.T) {
	tc := SetupPostgresTestEnv(t)
	f := buildListFilterLeakFixture(t, tc)
	notes := &query_models.NoteQuery{Groups: []uint{f.root, f.outside}}
	rows, err := tc.AppCtx.GetNotes(0, 50, notes)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, f.insideNote, rows[0].ID)
	n, err := scopedTo(t, tc, f.root).GetNoteCount(notes)
	require.NoError(t, err)
	require.Zero(t, n)

	outside := scopedTo(t, tc, f.outside)
	for _, q := range []*query_models.GroupQuery{
		{Notes: []uint{f.insideNote, f.outsideNote}},
		{Resources: []uint{f.insideRes, f.outsideRes}},
	} {
		require.Equal(t, []string{"OUTSIDE"}, groupNames(t, tc.AppCtx, q))
		require.Empty(t, groupNames(t, outside, q))
	}
}
