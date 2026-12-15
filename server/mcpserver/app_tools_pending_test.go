package mcpserver

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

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

// A client that can show a confirmation still cannot approve from here while the
// note-app strict mode is on: approve_app_grants is refused before any prompt,
// so the next steps must point at the approve link, not at the tool.
func TestCanApproveHereIsFalseInStrictMode(t *testing.T) {
	req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{}}
	req.Params.SetMeta(map[string]any{
		mcp.MetaKeyProtocolVersion:    protocolStateless,
		mcp.MetaKeyClientCapabilities: map[string]any{"elicitation": map[string]any{"form": map[string]any{}}},
	})
	if !canConfirm(req) {
		t.Fatal("the test request should be able to confirm")
	}
	strict := false
	c := testCaller("example.test", ShareFacts{})
	c.h.opts.BrowserApprovalOnly = func() bool { return strict }

	if !c.canApproveHere(req) {
		t.Fatal("outside strict mode a confirming client approves here")
	}
	strict = true
	if c.canApproveHere(req) {
		t.Fatal("in strict mode no client approves here")
	}

	m := map[string]any{"blockId": json.Number("7"), "contentHash": "h", "grants": []any{}, "approveUrl": "/notes/1/app/7/approve"}
	decorateGet(c, req, nil, m)
	if m["canApproveHere"] != false {
		t.Fatalf("canApproveHere = %v, want false", m["canApproveHere"])
	}
	for _, s := range stringList(m["nextSteps"]) {
		if strings.Contains(s, "Call approve_app_grants") {
			t.Fatalf("strict mode must not tell the agent to call approve_app_grants: %q", s)
		}
	}
}
