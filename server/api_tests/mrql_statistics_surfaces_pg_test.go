//go:build postgres

package api_tests

import "testing"

func TestMRQLStatisticsSurfacesPostgres(t *testing.T) {
	runMRQLStatisticsSurfaces(t, SetupPostgresTestEnv(t))
}

func TestMCPMRQLStatisticsRowsPostgres(t *testing.T) {
	env := newMCPEnvPG(t, false)
	seedStatisticsSurfaces(t, env.tc)
	cs := env.connect(t, clientOpts{})
	for _, q := range statisticsSurfaceQueries {
		res := callTool(t, cs, "mrql_query", map[string]any{"query": q.query})
		if res.IsError {
			t.Fatalf("%s: %s", q.name, resultText(res))
		}
		columns, _, rows, _ := decodeGrouped(t, []byte(resultText(res)))
		if got := sortedCells(surfaceRows(columns, rows)); !equalStrings(got, sortedCells(q.rows)) {
			t.Errorf("%s:\n got  %v\n want %v", q.name, got, sortedCells(q.rows))
		}
	}
}

func TestMRQLStatisticsPropertyPostgres(t *testing.T) {
	runMRQLStatisticsProperty(t, SetupPostgresTestEnv)
}
