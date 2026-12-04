//go:build postgres

package api_tests

import "testing"

func TestImportMergeAndReplaceKeepNoteTagsPostgres(t *testing.T) {
	for _, policy := range []string{"replace", "merge"} {
		t.Run(policy, func(t *testing.T) { importTaggedNote(t, SetupPostgresTestEnv(t), policy) })
	}
}
