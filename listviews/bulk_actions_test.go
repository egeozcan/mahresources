package listviews

import "testing"

// Resources compare up to six (all images past two); groups compare exactly two.
func TestCompareBoundsPerEntity(t *testing.T) {
	want := map[string][2]int{"resource": {2, 6}, "group": {2, 2}}
	for entity, bounds := range want {
		found := 0
		for _, action := range BulkActions(entity) {
			if action.ID != "compare" {
				continue
			}
			found++
			if action.Min != bounds[0] || action.Max != bounds[1] {
				t.Errorf("%s Compare is %d..%d, want %d..%d", entity, action.Min, action.Max, bounds[0], bounds[1])
			}
		}
		if found != 1 {
			t.Errorf("%s has %d Compare declarations, want 1", entity, found)
		}
	}
}
