package application_context

import (
	"context"
	"errors"
	"testing"

	"github.com/spf13/afero"

	"mahresources/auth"
	"mahresources/models"
)

// failureCoded is the shape download_queue.CodedFailure reads off a run's error.
type failureCoded interface{ FailureCode() string }

func runRefusedApplyForTest(t *testing.T, ctx *MahresourcesContext, handle string) error {
	t.Helper()
	fs := ctx.GetDefaultFs()
	consumed := importConsumedPlanPathFor(handle, "recheck")
	if err := fs.MkdirAll("_imports", 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := afero.WriteFile(fs, consumed, []byte("{}"), 0o644); err != nil {
		t.Fatalf("write consumed plan: %v", err)
	}
	runFn := ctx.buildImportApplyRunFn(handle, consumed, &ImportDecisions{
		MappingActions:  map[string]MappingAction{},
		DanglingActions: map[string]DanglingAction{},
	}, "")
	err := runFn(context.Background(), nil, facadeSink{})
	if err == nil {
		t.Fatal("the apply ran although its account could not be confirmed")
	}
	if exists, _ := afero.Exists(fs, importPlanPathFor(handle)); !exists {
		t.Error("the plan was not restored after the pre-run refusal")
	}
	if exists, _ := afero.Exists(fs, consumed); exists {
		t.Error("the consumed plan was left behind after the pre-run refusal")
	}
	return err
}

// R2-10: a read error at run start fails the run closed but is not a policy
// decision about the account; a deleted account is.
func TestImportRunStartDistinguishesALookupFailureFromARefusal(t *testing.T) {
	// No users table: the lookup fails with an error that is not "not found".
	broken := importTestContext(t, "import_recheck_lookup_failure")
	broken.principal = &auth.Principal{UserID: 7, Role: models.RoleUser}
	err := runRefusedApplyForTest(t, broken, "recheck-lookup")
	var coded failureCoded
	if !errors.As(err, &coded) || coded.FailureCode() != importAccountCheckUnavailableCode {
		t.Fatalf("a failed account read reported %v (%T), want code %q", err, err, importAccountCheckUnavailableCode)
	}
	if failure := importAccountFailureOf(coded.FailureCode()); failure == nil || failure.Class == "policy" {
		t.Fatalf("a failed account read maps to %+v, want a non-policy failure", failure)
	}

	// The users table exists and the account does not: a confirmed refusal.
	refused := importTestContext(t, "import_recheck_deleted")
	if err := refused.db.AutoMigrate(&models.User{}); err != nil {
		t.Fatalf("migrate users: %v", err)
	}
	refused.principal = &auth.Principal{UserID: 7, Role: models.RoleUser}
	err = runRefusedApplyForTest(t, refused, "recheck-deleted")
	if !errors.As(err, &coded) || coded.FailureCode() != importAccountRefusedCode {
		t.Fatalf("a deleted account reported %v (%T), want code %q", err, err, importAccountRefusedCode)
	}
}
