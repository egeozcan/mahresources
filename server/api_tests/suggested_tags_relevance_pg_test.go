//go:build postgres

package api_tests

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"mahresources/models"
)

func TestSuggestedTags_Postgres_Relevance(t *testing.T) {
	assertSuggestedTagRelevance(t, SetupPostgresTestEnv(t))
}

// A real SQL error aborts a Postgres transaction. Failing the library count must
// cost only the group signal, which needs library rates; local co-occurrence is
// measured against the owner group and still has to arrive.
func TestSuggestedTags_Postgres_FailedStatementKeepsOtherSources(t *testing.T) {
	tc := SetupPostgresTestEnv(t)
	owner := &models.Group{Name: "pg-failure"}
	require.NoError(t, tc.DB.Create(owner).Error)
	seed := &models.Tag{Name: "pg-seed"}
	paired := &models.Tag{Name: "pg-paired"}
	require.NoError(t, tc.DB.Create(seed).Error)
	require.NoError(t, tc.DB.Create(paired).Error)
	target := &models.Resource{Name: "target", OwnerId: &owner.ID, Meta: []byte("{}"), OwnMeta: []byte("{}")}
	require.NoError(t, tc.DB.Create(target).Error)
	require.NoError(t, tc.DB.Model(target).Association("Tags").Append(seed))
	for i := 0; i < 5; i++ {
		peer := &models.Resource{Name: fmt.Sprint("peer", i), OwnerId: &owner.ID, Meta: []byte("{}"), OwnMeta: []byte("{}")}
		require.NoError(t, tc.DB.Create(peer).Error)
		require.NoError(t, tc.DB.Model(peer).Association("Tags").Append(seed, paired))
	}
	var failures int
	require.NoError(t, tc.DB.Callback().Query().Before("gorm:query").Register("test:pg-library-error", func(db *gorm.DB) {
		where := fmt.Sprint(db.Statement.Clauses["WHERE"])
		if !strings.Contains(where, "EXISTS (SELECT 1 FROM resource_tags WHERE resource_tags.resource_id = resources.id)") || strings.Contains(where, "resources.owner_id =") {
			return
		}
		failures++
		// Fail on the transaction's own connection, as a timeout would.
		_, err := db.Statement.ConnPool.ExecContext(db.Statement.Context, "SELECT 1/0")
		require.Error(t, err)
		db.AddError(err)
	}))
	rr := tc.MakeRequest(http.MethodGet, "/v1/resource/suggestedTags?id="+itoa(int(target.ID)), nil)
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Equal(t, 1, failures)
	got := decodeSuggestions(t, rr.Body.String())
	require.Len(t, got.Suggestions, 1)
	require.Equal(t, paired.ID, got.Suggestions[0].ID)
	require.Equal(t, []string{"cooccurrence"}, got.Suggestions[0].Sources)
}
