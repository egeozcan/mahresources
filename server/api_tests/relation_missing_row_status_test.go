package api_tests

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"mahresources/models"
)

// POST /v1/relation both creates and edits. Only an edit answers a missing row
// with 404 (the relation was deleted under it); a create whose group or
// relation type does not exist keeps its 400, because those IDs are the
// caller's input.
func TestRelationMissingRowStatus(t *testing.T) {
	setup := func(t *testing.T) (*TestContext, *models.Group, *models.Group, *models.GroupRelationType) {
		tc := SetupTestEnv(t)
		catA := &models.Category{Name: "Missing Row From"}
		catB := &models.Category{Name: "Missing Row To"}
		require.NoError(t, tc.DB.Create(catA).Error)
		require.NoError(t, tc.DB.Create(catB).Error)
		relType := &models.GroupRelationType{Name: "Missing Row Type", FromCategoryId: &catA.ID, ToCategoryId: &catB.ID}
		require.NoError(t, tc.DB.Create(relType).Error)
		groupA := &models.Group{Name: "Missing Row A", CategoryId: &catA.ID}
		groupB := &models.Group{Name: "Missing Row B", CategoryId: &catB.ID}
		require.NoError(t, tc.DB.Create(groupA).Error)
		require.NoError(t, tc.DB.Create(groupB).Error)
		return tc, groupA, groupB, relType
	}

	t.Run("create with a missing group is 400", func(t *testing.T) {
		tc, groupA, _, relType := setup(t)
		rr := tc.MakeRequest(http.MethodPost, "/v1/relation", map[string]any{
			"FromGroupId": groupA.ID, "ToGroupId": 999999, "GroupRelationTypeId": relType.ID,
		})
		assert.Equal(t, http.StatusBadRequest, rr.Code, "body=%s", rr.Body.String())
	})

	t.Run("create with a missing relation type is 400", func(t *testing.T) {
		tc, groupA, groupB, _ := setup(t)
		rr := tc.MakeRequest(http.MethodPost, "/v1/relation", map[string]any{
			"FromGroupId": groupA.ID, "ToGroupId": groupB.ID, "GroupRelationTypeId": 999999,
		})
		assert.Equal(t, http.StatusBadRequest, rr.Code, "body=%s", rr.Body.String())
	})

	t.Run("edit of a relation deleted before the write is 404", func(t *testing.T) {
		tc, groupA, groupB, relType := setup(t)
		relation := &models.GroupRelation{FromGroupId: &groupA.ID, ToGroupId: &groupB.ID, RelationTypeId: &relType.ID, Name: "before"}
		require.NoError(t, tc.DB.Create(relation).Error)

		fired := false
		name := "test:delete-relation-before-edit"
		require.NoError(t, tc.DB.Callback().Update().Before("gorm:update").Register(name, func(db *gorm.DB) {
			if fired || db.Statement.Table != "group_relations" {
				return
			}
			fired = true
			if err := tc.DB.Session(&gorm.Session{NewDB: true}).Exec("DELETE FROM group_relations WHERE id = ?", relation.ID).Error; err != nil {
				t.Errorf("delete relation %d: %v", relation.ID, err)
			}
		}))
		t.Cleanup(func() { _ = tc.DB.Callback().Update().Remove(name) })

		rr := tc.MakeRequest(http.MethodPost, "/v1/relation", map[string]any{"Id": relation.ID, "Name": "after"})

		require.True(t, fired, "the relation was never deleted between the read and the write")
		assert.Equal(t, http.StatusNotFound, rr.Code, "body=%s", rr.Body.String())
		var count int64
		require.NoError(t, tc.DB.Model(&models.GroupRelation{}).Where("id = ?", relation.ID).Count(&count).Error)
		assert.Zero(t, count, "the deleted relation must not be written back")
	})
}
