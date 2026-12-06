package api_handlers

import (
	"fmt"
	"net/http"
	"testing"

	"mahresources/plugin_system"
)

// A fork fires before_resource_create, so a plugin veto reaches
// versionErrorStatus. It is 400 whatever the plugin wrote, as in
// statusCodeForError, not 404 or 500 depending on the wording.
func TestVersionErrorStatus_PluginAbortIsBadRequest(t *testing.T) {
	for _, reason := range []string{"protected by policy", "source not found in archive"} {
		err := fmt.Errorf("wrapped: %w", &plugin_system.PluginAbortError{Reason: reason})
		if got := versionErrorStatus(err); got != http.StatusBadRequest {
			t.Errorf("abort %q: status %d, want 400", reason, got)
		}
	}
}
