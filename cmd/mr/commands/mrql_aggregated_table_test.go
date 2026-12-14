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

// The CLI decodes every JSON number as a float64, and %v prints one at or above
// a million with an exponent (3.5841e+06), on every database. A whole number
// below 1e15 is exactly representable, so it prints in full.
func TestAggregatedToTablePrintsWholeNumbersInFull(t *testing.T) {
	rows := []map[string]any{{"sum_fileSize": float64(3584100), "avg_width": 1.5, "big": float64(1e15), "count": float64(0), "neg": float64(-2500000)}}
	_, cells := aggregatedToTable([]string{"sum_fileSize", "avg_width", "big", "count", "neg"}, rows)
	want := []string{"3584100", "1.5", "1e+15", "0", "-2500000"}
	if len(cells) != 1 || !equalSlices(cells[0], want) {
		t.Errorf("cells = %v, want %v", cells, want)
	}
}
