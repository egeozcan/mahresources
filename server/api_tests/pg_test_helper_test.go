//go:build postgres

package api_tests

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/spf13/afero"

	"mahresources/application_context"
	"mahresources/constants"
	"mahresources/internal/testpgutil"
	"mahresources/models"
	"mahresources/models/seed"
	"mahresources/server"
)

var pgContainer *testpgutil.Container

func TestMain(m *testing.M) {
	// -test.list only prints names; do not start a container for it.
	if testpgutil.ListingOnly() {
		os.Exit(m.Run())
	}
	// A plugin command fixture re-executes this binary as its child process
	// (TestPluginCommandFixtureProcess), and the runner gives every child a
	// MAHR_COMMAND_RUN_ID. The child needs no database, and a container started
	// per child costs seconds, enough under a busy Docker to outlive the command
	// deadlines of the tests that spawned it.
	if os.Getenv("MAHR_COMMAND_RUN_ID") != "" {
		os.Exit(m.Run())
	}
	ctx := context.Background()

	var err error
	pgContainer, err = testpgutil.StartContainer(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to start postgres container: %v\n", err)
		os.Exit(1)
	}

	code := m.Run()

	pgContainer.Stop(ctx)
	os.Exit(code)
}

// SetupPostgresTestEnv creates a fresh Postgres database and application context.
func SetupPostgresTestEnv(t *testing.T) *TestContext {
	return setupPostgresTestEnvWith(t, nil, nil)
}

// setupPostgresTestEnvWith is SetupPostgresTestEnv with an optional config
// change and an optional readOnlyDSN, which is handed the migrated database's
// DSN (its owner, a superuser) and returns the DSN the read-only handle opens.
func setupPostgresTestEnvWith(t *testing.T, mutate func(*application_context.MahresourcesConfig), readOnlyDSN func(testDSN string) string) *TestContext {
	db, testDSN := pgContainer.CreateTestDBWithDSN(t)

	err := db.AutoMigrate(
		&models.Query{},
		&models.Series{},
		&models.Tag{},
		&models.Category{},
		&models.ResourceCategory{},
		&models.NoteType{},
		&models.LogEntry{},
		&models.PluginState{},
		&models.PluginKV{},
		&models.SavedMRQLQuery{},
		&models.TemplatePartial{},
		&models.TemplateRevision{},
		&models.Group{},
		&models.GroupRelationType{},
		&models.Resource{},
		&models.Note{},
		&models.ResourceVersion{},
		&models.NoteBlock{},
		&models.Preview{},
		&models.GroupRelation{},
		&models.ImageHash{},
		&models.ResourceSimilarity{},
		&models.ResourceReduction{}, &models.ReductionClusterRow{}, &models.ReductionMemberRow{}, &models.ReductionDeletedID{}, &models.ResourceCleanupManifest{}, &models.ReductionMigration{},
		&models.ReductionExtentResource{}, &models.ReductionExtentGroup{}, &models.ReductionExtentRow{}, &models.ReductionSeed{}, &models.ReductionMigrationRow{},
		&models.User{},
		&models.SavedSearch{}, &models.AssistantChat{}, &models.AssistantMessage{}, &models.AssistantAccess{}, &models.AssistantFile{}, &models.AssistantRequest{}, &models.UserSetting{},
		&models.Session{},
		&models.ApiToken{},
		&models.DownloadHistoryEntry{},
		&models.ScheduledDownload{},
		&models.ResourceReduction{},
		&models.PluginSchedule{},
		&models.PluginCommandRun{}, &models.PluginCommandRunOutput{},
		&models.PluginCommandImport{}, &models.PluginCommandImportMap{},
		// The durable job core. Deleting a user nulls a Job's owner and actor and
		// removes the viewer-keyed preferences beside it, so these tables exist
		// wherever the suite exercises user deletion.
		&models.Job{}, &models.JobResourceReceipt{}, &models.JobEvent{}, &models.JobEventSequence{}, &models.JobLink{},
		&models.JobPreference{}, &models.JobLegacyHandle{}, &models.JobPinGuard{}, &models.JobImportCommandFact{},
		&models.JobSourceMapping{}, &models.PluginCommandImportCommandFact{}, &models.PluginCommandImportCommandFactGroup{},
		&models.JobOutput{}, &models.JobReplayEnvelope{}, &models.JobClaim{},
		// Note apps: none readable by saved SQL.
		&models.NoteAppGrant{}, &models.NoteAppPublished{}, &models.NoteAppControl{}, &models.NoteAppHealth{}, &models.NoteAppCheck{}, &models.AppEntry{},
		&models.JobCapacityLease{}, &models.JobCommandRequest{}, &models.JobWriterEpoch{}, &models.JobRuntimeFence{},
	)
	if err != nil {
		t.Fatalf("Failed to migrate database: %v", err)
	}
	if err := models.EnsureNoteAppIndexes(db); err != nil {
		t.Fatalf("Failed to create note app indexes: %v", err)
	}
	if err := models.EnsureJobWriterEpoch(db); err != nil {
		t.Fatalf("Failed to initialize Job writer epoch: %v", err)
	}

	if err := models.EnsureSupplementalIndexes(db); err != nil {
		t.Fatalf("Failed to create supplemental indexes: %v", err)
	}
	if err := models.EnsureSimilarityDistanceIndexes(db); err != nil {
		t.Fatalf("Failed to create similarity distance indexes: %v", err)
	}
	seed.AddInitialData(db)

	config := &application_context.MahresourcesConfig{
		DbType:      constants.DbTypePosgres,
		BindAddress: ":0",
		// What the runtime settings the review decisions read are built from.
		MRQLDefaultLimit:        500,
		MRQLQueryTimeoutBoot:    10 * time.Second,
		HashSimilarityThreshold: 10,
		HashAHashThreshold:      5,
	}
	if mutate != nil {
		mutate(config)
	}

	fs := afero.NewMemMapFs()
	altFsPaths := make(map[string]string)

	// Open the read-only handle the way production does — through
	// models.CreateReadOnlyDatabaseConnection, i.e. lib/pq — rather than wrapping
	// GORM's pgx handle. Saved queries are the only thing that runs on this
	// connection, and the two drivers return different Go types for the same
	// column: with the pgx handle a numeric, uuid or array column arrives as a
	// string and with lib/pq it arrives as []byte. Reusing the GORM handle made
	// every value-encoding defect in POST /v1/query/run invisible to this suite.
	roDSN := testDSN
	if readOnlyDSN != nil {
		roDSN = readOnlyDSN(testDSN)
	}
	readOnlyDB, err := models.CreateReadOnlyDatabaseConnection("postgres", roDSN)
	if err != nil {
		t.Fatalf("Failed to open the read-only connection: %v", err)
	}
	t.Cleanup(func() { readOnlyDB.Close() })

	appCtx := application_context.NewMahresourcesContext(fs, db, readOnlyDB, config)
	// The review decisions read the similarity thresholds from the runtime settings.
	settings := application_context.NewRuntimeSettings(db, application_context.NewStdlibSettingsLogger(),
		application_context.BuildSpecsExported(), application_context.BuildDefaultsFromConfig(config))
	_ = settings.Load()
	appCtx.SetSettings(settings)

	// Ensure default resource category exists
	defaultRC := &models.ResourceCategory{Name: "Default", Description: "Default resource category."}
	defaultRC.ID = 1
	db.FirstOrCreate(defaultRC, 1)
	appCtx.DefaultResourceCategoryID = defaultRC.ID

	serverInstance := server.CreateServer(appCtx, fs, altFsPaths)

	return &TestContext{
		AppCtx: appCtx,
		Router: serverInstance.Handler,
		DB:     db,
		Fs:     fs,
	}
}
