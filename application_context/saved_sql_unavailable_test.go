package application_context

import "testing"

func TestSavedSQLUnavailableReason_NoReadOnlyDB(t *testing.T) {
	ctx := createCoverageTestContext(t, "saved_sql_no_readonly")
	if !ctx.CanRunSavedSQL() || ctx.SavedSQLUnavailableReason() != "" {
		t.Fatalf("with a read-only handle: CanRunSavedSQL = %v, reason %q; want true and \"\"",
			ctx.CanRunSavedSQL(), ctx.SavedSQLUnavailableReason())
	}
	ctx.readOnlyDB = nil
	if ctx.CanRunSavedSQL() {
		t.Fatal("CanRunSavedSQL = true with no read-only handle; the runner would panic or refuse")
	}
	if got := ctx.SavedSQLUnavailableReason(); got != "no read-only connection is configured" {
		t.Fatalf("reason = %q", got)
	}
}
