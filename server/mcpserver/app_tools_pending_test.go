package mcpserver

import "testing"

// get_app calls a grant that needs approval when it is not enabled, or is enabled
// but approved only for older published code. The propose steps must name the same
// set, or an enabled grant that waits on new code is left out of the approval.
func TestPendingPairsMatchGetApp(t *testing.T) {
	grants := []any{
		map[string]any{"id": float64(1), "version": float64(3), "name": "live", "state": "enabled", "approvedForPublished": true},
		map[string]any{"id": float64(2), "version": float64(4), "name": "stale", "state": "enabled", "approvedForPublished": false},
		map[string]any{"id": float64(3), "version": float64(5), "name": "new", "state": "pending", "approvedForPublished": false},
	}
	got := names(pendingPairs(pairsOf(grants)))
	if want := "stale, new"; got != want {
		t.Fatalf("pending grants = %q, want %q", got, want)
	}
}
