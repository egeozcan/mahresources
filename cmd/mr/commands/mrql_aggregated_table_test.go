package commands

import "testing"

// An aggregate over no values is NULL (a summary of zero rows, MEDIAN of an
// empty set, STDDEV of one value). The table printed it as Go's "<nil>", while
// the /mrql table shows a NULL cell and the CSV export an empty one.
func TestAggregatedToTablePrintsNullAsNull(t *testing.T) {
	rows := []map[string]any{{"count": float64(0), "median_fileSize": nil}}
	headers, cells := aggregatedToTable([]string{"count", "median_fileSize"}, rows)
	if !equalSlices(headers, []string{"COUNT", "MEDIAN_FILESIZE"}) {
		t.Fatalf("headers = %v", headers)
	}
	if len(cells) != 1 || !equalSlices(cells[0], []string{"0", "(null)"}) {
		t.Errorf("cells = %v, want [0 (null)]", cells)
	}
}
