//go:build postgres

package api_tests

import (
	"mahresources/models"
	"testing"

	"github.com/stretchr/testify/require"
)

// The resource_tags index is built CONCURRENTLY on PostgreSQL, and an index left
// under its name on other columns is rebuilt rather than trusted.
func TestResourceTagIndexesOnPostgres(t *testing.T) {
	tc := SetupPostgresTestEnv(t)

	indexDef := func() (bool, string) {
		t.Helper()
		var found []struct {
			Valid bool
			Def   string
		}
		require.NoError(t, tc.DB.Raw(`SELECT i.indisvalid AS valid, pg_get_indexdef(i.indexrelid) AS def
			FROM pg_class c JOIN pg_index i ON i.indexrelid = c.oid
			WHERE c.relname = 'idx_resource_tags_resource_tag'`).Scan(&found).Error)
		require.Len(t, found, 1, "idx_resource_tags_resource_tag must exist")
		return found[0].Valid, found[0].Def
	}

	require.NoError(t, models.EnsureResourceTagIndexes(tc.DB))
	valid, def := indexDef()
	require.True(t, valid)
	require.Contains(t, def, "resource_tags USING btree (resource_id, tag_id)")

	require.NoError(t, tc.DB.Exec("DROP INDEX idx_resource_tags_resource_tag").Error)
	require.NoError(t, tc.DB.Exec("CREATE INDEX idx_resource_tags_resource_tag ON resource_tags (tag_id)").Error)
	require.NoError(t, models.EnsureResourceTagIndexes(tc.DB))
	valid, def = indexDef()
	require.True(t, valid)
	require.Contains(t, def, "resource_tags USING btree (resource_id, tag_id)")
}
