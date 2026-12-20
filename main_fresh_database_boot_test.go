package main

import (
	"bytes"
	"flag"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"mahresources/application_context"
	"mahresources/constants"
	"mahresources/models"
)

const (
	bootHelperEnv     = "MAHRESOURCES_BOOT_HELPER"
	bootHelperArgsEnv = "MAHRESOURCES_BOOT_HELPER_ARGS"
)

// TestBootHelperProcess is the re-executed child of bootServer: it runs main()
// with the arguments its parent chose.
func TestBootHelperProcess(t *testing.T) {
	if os.Getenv(bootHelperEnv) != "1" {
		t.Skip("runs only as the child of a boot test")
	}
	flag.CommandLine = flag.NewFlagSet("mahresources", flag.ExitOnError)
	os.Args = append([]string{"mahresources"}, strings.Split(os.Getenv(bootHelperArgsEnv), "\x1f")...)
	main()
}

// bootOutcome is what one server start did: whether it served HTTP, and what
// it logged.
type bootOutcome struct {
	served bool
	output string
}

// bootServer starts main() in a child process with args plus a free bind
// address, waits until it answers HTTP or exits, then stops it. env adds
// variables to the child's environment.
func bootServer(t *testing.T, args []string, env ...string) bootOutcome {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	_ = listener.Close()

	args = append(append([]string{}, args...), "-bind-address="+address, "-skip-fts", "-plugin-command-path="+t.TempDir())
	cmd := exec.Command(os.Args[0], "-test.run=^TestBootHelperProcess$", "-test.v")
	// Set, not just removed: main loads ./.env, which never overrides a
	// variable that is already set, so a developer's .env cannot leak in.
	scrubbed := []string{"JOB_MIGRATION_WRITERS_DRAINED", "JOB_REPLAY_KEY", "DB_TYPE", "DB_DSN", "DB_READONLY_DSN",
		"FILE_SAVE_PATH", "EPHEMERAL", "MEMORY_DB", "MEMORY_FS", "SEED_DB", "BIND_ADDRESS", "SHARE_PORT", "AUTH_ENABLED"}
	cmd.Env = environmentWithout(append([]string{bootHelperEnv, bootHelperArgsEnv}, scrubbed...)...)
	for _, key := range scrubbed {
		cmd.Env = append(cmd.Env, key+"=")
	}
	// exec keeps the last value of a repeated key, so env overrides the above.
	cmd.Env = append(cmd.Env, append([]string{bootHelperEnv + "=1", bootHelperArgsEnv + "=" + strings.Join(args, "\x1f")}, env...)...)
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()

	client := &http.Client{Timeout: time.Second}
	deadline := time.After(3 * time.Minute)
	for {
		select {
		case <-exited:
			return bootOutcome{served: false, output: output.String()}
		case <-deadline:
			_ = cmd.Process.Kill()
			<-exited
			t.Fatalf("the server neither served nor exited in time:\n%s", output.String())
		case <-time.After(200 * time.Millisecond):
		}
		response, err := client.Get("http://" + address + "/v1/admin/jobs/migration-readiness")
		if err != nil {
			continue
		}
		_ = response.Body.Close()
		_ = cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-exited:
		case <-time.After(30 * time.Second):
			_ = cmd.Process.Kill()
			<-exited
		}
		return bootOutcome{served: true, output: output.String()}
	}
}

// assertJobMigrationComplete reads the barrier a start left behind.
func assertJobMigrationComplete(t *testing.T, db *gorm.DB) {
	t.Helper()
	epoch, err := models.JobWriterEpochMinimum(db)
	if err != nil {
		t.Fatal(err)
	}
	var checkpoint models.JobMigrationCheckpoint
	if err := db.Where("id = ?", models.JobMigrationCheckpointRowID).First(&checkpoint).Error; err != nil {
		t.Fatal(err)
	}
	if epoch != models.JobWriterEpochRetiredPlaintext || checkpoint.Phase != models.JobMigrationPhaseComplete {
		t.Fatalf("writer epoch %d, phase %s; want epoch %d, phase %s", epoch, checkpoint.Phase,
			models.JobWriterEpochRetiredPlaintext, models.JobMigrationPhaseComplete)
	}
}

func openSQLiteFile(t *testing.T, path string) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(path), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	return db
}

// sqliteFileArgs keeps the file save path beside the database, so every start
// of one database reads the same replay key file.
func sqliteFileArgs(t *testing.T, path string) []string {
	return []string{"-db-type=SQLITE", "-db-dsn=" + path, "-file-save-path=" + filepath.Join(filepath.Dir(path), "files")}
}

// A new install on an empty SQLite file starts without the drain attestation:
// no earlier release has written the database, so there is no older writer to
// drain, and the start leaves the barrier complete at writer epoch 2.
func TestFreshSQLiteDatabaseStartsWithoutDrainAttestation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fresh.db")
	outcome := bootServer(t, sqliteFileArgs(t, path))
	if !outcome.served {
		t.Fatalf("a fresh SQLite database did not start:\n%s", outcome.output)
	}
	assertJobMigrationComplete(t, openSQLiteFile(t, path))

	// A later start reads the completed barrier.
	if again := bootServer(t, sqliteFileArgs(t, path)); !again.served {
		t.Fatalf("the second start of a fresh SQLite database failed:\n%s", again.output)
	}
}

// A first start that fails after it has created tables leaves a database the
// next start still migrates without the attestation: the writer epoch recorded
// when the empty database was opened says no earlier release wrote it.
func TestFreshSQLiteDatabaseStartsAfterAFailedFirstStart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fresh.db")
	files := t.TempDir()
	ctx, db, _, err := application_context.OpenContextWithConfig(&application_context.MahresourcesInputConfig{
		DbType: constants.DbTypeSqlite, DbDsn: path, FileSavePath: files,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := migrateModels(db); err != nil {
		t.Fatal(err)
	}
	if ctx.PluginManager() != nil {
		ctx.PluginManager().Close()
	}
	ctx.DownloadManager().Shutdown()
	if sqlDB, err := db.DB(); err == nil {
		_ = sqlDB.Close()
	}

	args := []string{"-db-type=SQLITE", "-db-dsn=" + path, "-file-save-path=" + files}
	if outcome := bootServer(t, args); !outcome.served {
		t.Fatalf("the start after a failed first start did not serve:\n%s", outcome.output)
	}
	assertJobMigrationComplete(t, openSQLiteFile(t, path))
}

func TestFreshInMemoryDatabaseStartsWithoutDrainAttestation(t *testing.T) {
	if outcome := bootServer(t, []string{"-ephemeral"}); !outcome.served {
		t.Fatalf("an ephemeral database did not start:\n%s", outcome.output)
	}
}

// An existing deployment that an earlier release (writer epoch 1) has written
// stays blocked until the operator attests that its older writers are drained.
func TestExistingSQLiteDatabaseStillRequiresDrainAttestation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "existing.db")
	seedEarlierReleaseDatabase(t, openSQLiteFile(t, path), "")

	blocked := bootServer(t, sqliteFileArgs(t, path))
	if blocked.served {
		t.Fatalf("an existing epoch-1 database started without the drain attestation:\n%s", blocked.output)
	}
	if !strings.Contains(blocked.output, "job center cutover blocked") || !strings.Contains(blocked.output, "JOB_MIGRATION_WRITERS_DRAINED") {
		t.Fatalf("the refusal does not say what is blocked and how to proceed:\n%s", blocked.output)
	}
	db := openSQLiteFile(t, path)
	if epoch, err := models.JobWriterEpochMinimum(db); err != nil || epoch != models.JobWriterEpochDualPublisher {
		t.Fatalf("the refused start changed the writer epoch: %d %v", epoch, err)
	}

	attested := bootServer(t, sqliteFileArgs(t, path), "JOB_MIGRATION_WRITERS_DRAINED=1")
	if !attested.served {
		t.Fatalf("the attested start failed:\n%s", attested.output)
	}
	assertJobMigrationComplete(t, db)
}

// seedEarlierReleaseDatabase writes the schema and the epoch-1 row an earlier
// release leaves behind.
func seedEarlierReleaseDatabase(t *testing.T, db *gorm.DB, postgresDSN string) {
	t.Helper()
	if err := migrateModels(db); err != nil {
		t.Fatal(err)
	}
	if err := migrateJobCore(db, postgresDSN); err != nil {
		t.Fatal(err)
	}
	if epoch, err := models.JobWriterEpochMinimum(db); err != nil || epoch != models.JobWriterEpochDualPublisher {
		t.Fatalf("seeded writer epoch %d %v, want %d", epoch, err, models.JobWriterEpochDualPublisher)
	}
}
