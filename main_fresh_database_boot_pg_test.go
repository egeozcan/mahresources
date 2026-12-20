//go:build postgres

package main

import (
	"context"
	"strings"
	"testing"

	"mahresources/internal/testpgutil"
	"mahresources/models"
)

// bootTestReplayKey is a base64 32-byte key, so a Postgres start gets past the
// replay-key refusal and reaches the Job migration.
const bootTestReplayKey = "JOB_REPLAY_KEY=Ym9vdC10ZXN0LXJlcGxheS1rZXktMzItYnl0ZXMhISE="

func postgresBootArgs(files, dsn string) []string {
	return []string{"-db-type=POSTGRES", "-db-dsn=" + dsn, "-file-save-path=" + files}
}

// A new install on an empty Postgres database starts without the drain
// attestation and leaves the barrier complete at writer epoch 2.
func TestFreshPostgresDatabaseStartsWithoutDrainAttestation(t *testing.T) {
	ctx := context.Background()
	container, err := testpgutil.StartContainer(ctx)
	if err != nil {
		t.Fatalf("start postgres: %v", err)
	}
	t.Cleanup(func() { _ = container.Stop(ctx) })
	db, dsn := container.CreateTestDBWithDSN(t)
	files := t.TempDir()

	outcome := bootServer(t, postgresBootArgs(files, dsn), bootTestReplayKey)
	if !outcome.served {
		t.Fatalf("a fresh Postgres database did not start:\n%s", outcome.output)
	}
	assertJobMigrationComplete(t, db)
	if again := bootServer(t, postgresBootArgs(files, dsn), bootTestReplayKey); !again.served {
		t.Fatalf("the second start of a fresh Postgres database failed:\n%s", again.output)
	}
}

// Without JOB_REPLAY_KEY a Postgres start is refused, and the refusal says how
// to make a key.
func TestPostgresStartWithoutReplayKeySaysHowToMakeOne(t *testing.T) {
	ctx := context.Background()
	container, err := testpgutil.StartContainer(ctx)
	if err != nil {
		t.Fatalf("start postgres: %v", err)
	}
	t.Cleanup(func() { _ = container.Stop(ctx) })
	_, dsn := container.CreateTestDBWithDSN(t)
	files := t.TempDir()

	outcome := bootServer(t, postgresBootArgs(files, dsn))
	if outcome.served {
		t.Fatalf("a Postgres start without JOB_REPLAY_KEY served:\n%s", outcome.output)
	}
	if !strings.Contains(outcome.output, "set JOB_REPLAY_KEY") || !strings.Contains(outcome.output, "openssl rand -base64 32") {
		t.Fatalf("the refusal does not say how to make a key:\n%s", outcome.output)
	}
}

// An existing Postgres deployment that an earlier release has written stays
// blocked until the drain attestation.
func TestExistingPostgresDatabaseStillRequiresDrainAttestation(t *testing.T) {
	ctx := context.Background()
	container, err := testpgutil.StartContainer(ctx)
	if err != nil {
		t.Fatalf("start postgres: %v", err)
	}
	t.Cleanup(func() { _ = container.Stop(ctx) })
	db, dsn := container.CreateTestDBWithDSN(t)
	files := t.TempDir()
	seedEarlierReleaseDatabase(t, db, dsn)

	blocked := bootServer(t, postgresBootArgs(files, dsn), bootTestReplayKey)
	if blocked.served {
		t.Fatalf("an existing epoch-1 database started without the drain attestation:\n%s", blocked.output)
	}
	if !strings.Contains(blocked.output, "job center cutover blocked") || !strings.Contains(blocked.output, "JOB_MIGRATION_WRITERS_DRAINED") {
		t.Fatalf("the refusal does not say what is blocked and how to proceed:\n%s", blocked.output)
	}
	if epoch, err := models.JobWriterEpochMinimum(db); err != nil || epoch != models.JobWriterEpochDualPublisher {
		t.Fatalf("the refused start changed the writer epoch: %d %v", epoch, err)
	}
	if attested := bootServer(t, postgresBootArgs(files, dsn), bootTestReplayKey, "JOB_MIGRATION_WRITERS_DRAINED=1"); !attested.served {
		t.Fatalf("the attested start failed:\n%s", attested.output)
	}
	assertJobMigrationComplete(t, db)
}
