package application_context

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/spf13/afero"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"mahresources/constants"
	"mahresources/models"
	"mahresources/models/query_models"
)

// createTestContext creates a self-sufficient test context with in-memory database
// and filesystem, without requiring any .env files
func createTestContext(t *testing.T) *MahresourcesContext {
	t.Helper()

	db, err := gorm.Open(sqlite.Open(testSQLiteMemoryDSN("resource_context")), &gorm.Config{})
	if err != nil {
		t.Fatalf("Failed to open test database: %v", err)
	}
	return createTestContextOn(t, db)
}

// createTestContextOn is createTestContext on a database the caller opened.
func createTestContextOn(t *testing.T, db *gorm.DB) *MahresourcesContext {
	t.Helper()

	// Run migrations
	err := db.AutoMigrate(
		&models.Query{},
		&models.Resource{},
		&models.Note{},
		&models.Tag{},
		&models.Group{},
		&models.Category{},
		&models.NoteType{}, &models.TemplateRevision{},
		&models.Preview{},
		&models.GroupRelation{},
		&models.GroupRelationType{},
		&models.ImageHash{},
		&models.ResourceSimilarity{},
		&models.ResourceReduction{}, &models.ReductionClusterRow{}, &models.ReductionMemberRow{}, &models.ReductionDeletedID{}, &models.ResourceCleanupManifest{}, &models.ReductionMigration{},
		&models.Job{}, &models.JobResourceReceipt{},
		&models.LogEntry{},
		&models.ResourceCategory{},
		&models.Series{},
		&models.NoteBlock{},
		&models.PluginKV{},
		&models.SavedMRQLQuery{},
	)
	if err != nil {
		t.Fatalf("Failed to migrate database: %v", err)
	}

	// Try to find ffmpeg in PATH
	ffmpegPath, _ := exec.LookPath("ffmpeg")

	config := &MahresourcesConfig{
		DbType:     constants.DbTypeSqlite,
		FfmpegPath: ffmpegPath,
	}

	fs := afero.NewMemMapFs()
	sqlDB, _ := db.DB()
	readOnlyDB := sqlx.NewDb(sqlDB, "sqlite3")

	ctx := NewMahresourcesContext(fs, db, readOnlyDB, config)
	cleanupMahresourcesTestContext(t, ctx)

	// Ensure default resource category exists
	defaultRC := &models.ResourceCategory{Name: "Default", Description: "Default resource category."}
	defaultRC.ID = 1
	db.FirstOrCreate(defaultRC, 1)

	return ctx
}

func TestTestContextHelpersUseIndependentDatabases(t *testing.T) {
	testCases := []struct {
		name    string
		context func(*testing.T) *MahresourcesContext
	}{
		{
			name:    "resource context",
			context: createTestContext,
		},
		{
			name:    "block context",
			context: createBlockTestContext,
		},
		{
			name: "admin context",
			context: func(t *testing.T) *MahresourcesContext {
				return createAdminTestContext(t, "reused_admin_context_fixture")
			},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			first := testCase.context(t)
			second := testCase.context(t)

			if _, err := first.CreateTag(&query_models.TagCreator{Name: "first-context-only"}); err != nil {
				t.Fatalf("create tag in first context: %v", err)
			}
			if _, err := second.GetTagByName("first-context-only"); !errors.Is(err, gorm.ErrRecordNotFound) {
				t.Fatalf("second context lookup error = %v, want record not found", err)
			}
		})
	}
}

func getMeTheFileOrPanic(path string) io.ReadSeeker {
	file, err := os.Open(path)

	if err != nil {
		// no file... panic!!!
		panic(err)
	}

	// got the file!!! DO NOT PANIC.
	return file
}

func TestMahresourcesContext_createThumbFromVideo(t *testing.T) {
	ctx := createTestContext(t)

	if ctx.Config.FfmpegPath == "" {
		t.Skip("ffmpeg not found in PATH, skipping video thumbnail test")
	}

	// Create a mock resource with the file location for temp file fallback
	mockResource := &models.Resource{
		ID:       1,
		Location: "../e2e/test-assets/sample-video.mp4",
	}
	if err := ctx.createThumbFromVideo(context.TODO(), getMeTheFileOrPanic("../e2e/test-assets/sample-video.mp4"), bytes.NewBuffer(make([]byte, 0)), mockResource); err != nil {
		t.Errorf("createThumbFromVideo() error = %v", err)
	}
}

// bytesFile wraps a bytes.Reader to implement contracts.File (io.Reader + io.Closer)
type bytesFile struct {
	*bytes.Reader
}

func (b *bytesFile) Close() error {
	return nil
}

func newBytesFile(data []byte) *bytesFile {
	return &bytesFile{Reader: bytes.NewReader(data)}
}

// TestAddResource_ConcurrentSameHash verifies that concurrent uploads of the
// same file content produce exactly one resource in the database.
func TestAddResource_ConcurrentSameHash(t *testing.T) {
	// Keep this fixture independent across repeated test counts.
	db, err := gorm.Open(sqlite.Open(testSQLiteMemoryDSN("concurrent_hash_test")), &gorm.Config{})
	if err != nil {
		t.Fatalf("Failed to open test database: %v", err)
	}

	// Run migrations
	err = db.AutoMigrate(
		&models.Query{},
		&models.Resource{},
		&models.Note{},
		&models.Tag{},
		&models.Group{},
		&models.Category{},
		&models.NoteType{}, &models.TemplateRevision{},
		&models.Preview{},
		&models.GroupRelation{},
		&models.GroupRelationType{},
		&models.ImageHash{},
		&models.ResourceSimilarity{},
		&models.ResourceReduction{}, &models.ReductionClusterRow{}, &models.ReductionMemberRow{}, &models.ReductionDeletedID{}, &models.ResourceCleanupManifest{}, &models.ReductionMigration{},
		&models.Job{}, &models.JobResourceReceipt{},
		&models.LogEntry{},
		&models.ResourceCategory{},
		&models.Series{},
		&models.NoteBlock{},
		&models.PluginKV{},
	)
	if err != nil {
		t.Fatalf("Failed to migrate database: %v", err)
	}

	// Create config and context
	config := &MahresourcesConfig{
		DbType: constants.DbTypeSqlite,
	}
	fs := afero.NewMemMapFs()
	sqlDB, _ := db.DB()
	readOnlyDB := sqlx.NewDb(sqlDB, "sqlite3")

	testCtx := NewMahresourcesContext(fs, db, readOnlyDB, config)
	if testCtx == nil {
		t.Fatal("Failed to create test context")
	}

	// Ensure default resource category exists
	defaultRC := &models.ResourceCategory{Name: "Default", Description: "Default resource category."}
	defaultRC.ID = 1
	db.FirstOrCreate(defaultRC, 1)

	// Create a group to serve as owner for the resources
	ownerGroup := &models.Group{Name: "test-owner", Description: "test owner group"}
	if err := db.Create(ownerGroup).Error; err != nil {
		t.Fatalf("Failed to create owner group: %v", err)
	}
	ownerGroupID := ownerGroup.ID

	// The file content - all goroutines will try to upload the same content
	fileContent := []byte("this is the same file content for all concurrent uploads")

	concurrency := 10
	var wg sync.WaitGroup
	wg.Add(concurrency)

	successCount := 0
	errorCount := 0
	var countMu sync.Mutex

	for i := 0; i < concurrency; i++ {
		go func(idx int) {
			defer wg.Done()

			file := newBytesFile(fileContent)
			creator := &query_models.ResourceCreator{
				ResourceQueryBase: query_models.ResourceQueryBase{
					Name:    "test-file.txt",
					OwnerId: ownerGroupID,
				},
			}

			_, err := testCtx.AddResource(file, "test-file.txt", creator)

			countMu.Lock()
			defer countMu.Unlock()

			if err == nil {
				successCount++
			} else {
				// Matched by type rather than by message: the wording is
				// user-facing (finding 103) and changing it must not silently
				// turn "duplicate detected" into "unexpected failure" here.
				var existsErr *ResourceExistsError
				if errors.As(err, &existsErr) {
					errorCount++
				} else {
					t.Errorf("Unexpected error from goroutine %d: %v", idx, err)
				}
			}
		}(i)
	}

	wg.Wait()

	// Exactly one goroutine should succeed, all others should get "existing resource" error
	if successCount != 1 {
		t.Errorf("Expected exactly 1 successful upload, got %d", successCount)
	}
	if errorCount != concurrency-1 {
		t.Errorf("Expected %d duplicate-content errors, got %d", concurrency-1, errorCount)
	}

	// Verify only one resource exists in the database
	var resourceCount int64
	if err := db.Table("resources").Count(&resourceCount).Error; err != nil {
		t.Fatalf("Failed to count resources: %v", err)
	}

	if resourceCount != 1 {
		t.Errorf("Expected exactly 1 resource in database, got %d", resourceCount)
	}
}

// slowReader is a test helper that delays between reads
type slowReader struct {
	data    []byte
	pos     int
	delay   time.Duration
	readLen int
}

func (s *slowReader) Read(p []byte) (n int, err error) {
	if s.pos >= len(s.data) {
		return 0, io.EOF
	}
	time.Sleep(s.delay)
	n = copy(p, s.data[s.pos:min(s.pos+s.readLen, len(s.data))])
	s.pos += n
	return n, nil
}

func TestTimeoutReader_NormalRead(t *testing.T) {
	data := []byte("hello world")
	reader := bytes.NewReader(data)

	tr := newTimeoutReader(reader, 5*time.Second)
	defer tr.Close()

	result, err := io.ReadAll(tr)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if string(result) != string(data) {
		t.Errorf("expected %q, got %q", data, result)
	}
}

func TestTimeoutReader_IdleTimeout(t *testing.T) {
	// Reader that blocks forever
	r, _ := io.Pipe()
	tr := newTimeoutReader(r, 200*time.Millisecond)
	defer tr.Close()

	buf := make([]byte, 10)
	_, err := tr.Read(buf)
	if err == nil || !strings.Contains(err.Error(), "idle timeout") {
		t.Errorf("expected idle timeout error, got: %v", err)
	}
}

func TestTimeoutReader_SlowButActiveRead(t *testing.T) {
	// Reader that sends data slowly but consistently (faster than timeout)
	data := []byte("abcdefghij")
	slow := &slowReader{
		data:    data,
		delay:   20 * time.Millisecond,
		readLen: 2,
	}

	// A generous idle timeout (100x the 20ms per-read pacing) so a scheduler stall under
	// -race / saturated CI can't spuriously trip the watcher; the test only asserts that
	// consistently-active-but-slow reads do not time out.
	tr := newTimeoutReader(slow, 2*time.Second)
	defer tr.Close()

	result, err := io.ReadAll(tr)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if string(result) != string(data) {
		t.Errorf("expected %q, got %q", data, result)
	}
}

func TestTimeoutReader_CloseStopsWatcher(t *testing.T) {
	reader := bytes.NewReader([]byte("test"))
	tr := newTimeoutReader(reader, time.Hour)

	// Close should not panic and should stop the goroutine
	err := tr.Close()
	if err != nil {
		t.Errorf("Close() returned error: %v", err)
	}

	// Give goroutine time to exit
	time.Sleep(10 * time.Millisecond)
}
