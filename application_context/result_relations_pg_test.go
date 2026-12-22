//go:build postgres && json1 && fts5

package application_context

import "testing"

func TestResultTagsPostgres(t *testing.T) { runResultTags(t, newMassEditPGContext(t)) }

func TestResultOwnersAreConfinedPostgres(t *testing.T) {
	runResultOwnersAreConfined(t, newMassEditPGContext(t))
}

func TestResultSeriesPostgres(t *testing.T) { runResultSeries(t, newMassEditPGContext(t)) }

func TestResultListsPostgres(t *testing.T) { runResultLists(t, newMassEditPGContext(t)) }

func TestTagNameExistsPostgres(t *testing.T) { runTagNameExists(t, newMassEditPGContext(t)) }
