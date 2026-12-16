package shortcodes_test

import (
	"testing"

	"mahresources/shortcodes"
)

func TestChartBuiltinExamplesLintClean(t *testing.T) {
	for _, d := range shortcodes.BuiltinDocs() {
		if d.Name != "chart" {
			continue
		}
		if len(d.Examples) < 3 {
			t.Fatal("missing chart recipes")
		}
		for _, env := range pivotStaticEnvs {
			for _, ex := range d.Examples {
				if issues, n := lintPivotStatic(ex.Code, env); len(issues) > 0 || n != 1 {
					t.Errorf("%s (postgres=%t): %v, %d checks", ex.Code, env.Postgres, issues, n)
				}
			}
		}
		return
	}
	t.Fatal("[chart] missing from editor help")
}
