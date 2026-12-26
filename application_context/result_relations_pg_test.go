//go:build postgres && json1 && fts5

package application_context

import (
	"strings"
	"testing"
)

func TestResultTagsPostgres(t *testing.T) { runResultTags(t, newMassEditPGContext(t)) }

func TestResultOwnersAreConfinedPostgres(t *testing.T) {
	runResultOwnersAreConfined(t, newMassEditPGContext(t))
}

func TestResultSeriesPostgres(t *testing.T) { runResultSeries(t, newMassEditPGContext(t)) }

func TestResultListsPostgres(t *testing.T) { runResultLists(t, newMassEditPGContext(t)) }

func TestTagNameExistsPostgres(t *testing.T) { runTagNameExists(t, newMassEditPGContext(t)) }

// PostgreSQL weighs both lists itself, so its scope condition stays plain.
func TestConfinedResultRelationsScopeIsPlainPostgres(t *testing.T) {
	for _, read := range confinedReads(t, newMassEditPGContext(t)) {
		if strings.Contains(read.sql, " +") {
			t.Errorf("%s takes the scope away from the planner: %s", read.name, read.sql)
		}
	}
}
