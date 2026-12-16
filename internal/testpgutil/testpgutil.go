//go:build postgres

package testpgutil

import (
	"context"
	"flag"
	"fmt"
	"math/rand"
	"net/url"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	pgmodule "github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"
	pgdriver "gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Container holds a running Postgres testcontainer and its admin DSN.
type Container struct {
	tc       *pgmodule.PostgresContainer
	AdminDSN string
}

// ListingOnly reports whether the test binary was started with -test.list, so a
// TestMain can skip the container: listing only prints test names and never
// touches the database. Real runs still start it and fail hard if it cannot.
func ListingOnly() bool {
	if !flag.Parsed() {
		flag.Parse()
	}
	f := flag.Lookup("test.list")
	return f != nil && f.Value.String() != ""
}

// StartContainer starts a Postgres testcontainer. Call once per test package.
func StartContainer(ctx context.Context) (*Container, error) {
	pgContainer, err := pgmodule.Run(ctx,
		"postgres:16-alpine",
		pgmodule.WithDatabase("test"),
		pgmodule.WithUsername("test"),
		pgmodule.WithPassword("test"),
		testcontainers.WithWaitStrategy(
			wait.ForLog("database system is ready to accept connections").
				WithOccurrence(2).
				WithStartupTimeout(30*time.Second),
		),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to start postgres container: %w", err)
	}

	dsn, err := pgContainer.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		pgContainer.Terminate(ctx)
		return nil, fmt.Errorf("failed to get connection string: %w", err)
	}

	return &Container{tc: pgContainer, AdminDSN: dsn}, nil
}

// Stop terminates the container.
func (c *Container) Stop(ctx context.Context) error {
	if c.tc != nil {
		return c.tc.Terminate(ctx)
	}
	return nil
}

// DSN returns the admin DSN.
func (c *Container) DSN() string {
	return c.AdminDSN
}

// CreateTestDB creates a fresh database for a single test and returns a GORM
// connection. The database is dropped in t.Cleanup.
func (c *Container) CreateTestDB(t testing.TB) *gorm.DB {
	t.Helper()
	db, _ := c.CreateTestDBWithDSN(t)
	return db
}

// CreateTestDBWithDSN is CreateTestDB plus the DSN of the database it made, for
// callers that need a second connection to the same database opened with a
// different driver. The production read-only handle is one: it is built by
// models.CreateReadOnlyDatabaseConnection, which goes through lib/pq, while the
// GORM handle above is pgx. The two drivers disagree about the Go type of a
// Postgres value — lib/pq returns numeric, uuid and array columns as []byte and
// pgx returns them as strings — so a test harness that reuses the GORM handle for
// the read-only connection cannot see anything a saved query does on a real
// deployment.
func (c *Container) CreateTestDBWithDSN(t testing.TB) (*gorm.DB, string) {
	t.Helper()

	dbName := fmt.Sprintf("test_%d_%d", time.Now().UnixNano(), rand.Intn(100000))

	adminDB, err := gorm.Open(pgdriver.Open(c.AdminDSN), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("failed to connect to admin DB: %v", err)
	}
	if err := adminDB.Exec("CREATE DATABASE " + dbName).Error; err != nil {
		t.Fatalf("failed to create test database %s: %v", dbName, err)
	}
	sqlAdmin, _ := adminDB.DB()
	sqlAdmin.Close()

	testDSN := replaceDatabaseInDSN(c.AdminDSN, dbName)

	db, err := gorm.Open(pgdriver.Open(testDSN), &gorm.Config{
		Logger:                                   logger.Default.LogMode(logger.Silent),
		DisableForeignKeyConstraintWhenMigrating: true,
	})
	if err != nil {
		t.Fatalf("failed to connect to test database %s: %v", dbName, err)
	}

	t.Cleanup(func() {
		sqlDB, _ := db.DB()
		sqlDB.Close()

		cleanupDB, err := gorm.Open(pgdriver.Open(c.AdminDSN), &gorm.Config{
			Logger: logger.Default.LogMode(logger.Silent),
		})
		if err == nil {
			cleanupDB.Exec("DROP DATABASE IF EXISTS " + dbName)
			sqlCleanup, _ := cleanupDB.DB()
			sqlCleanup.Close()
		}
	})

	return db, testDSN
}

func replaceDatabaseInDSN(dsn, newDB string) string {
	u, err := url.Parse(dsn)
	if err != nil {
		return dsn
	}
	u.Path = "/" + newDB
	return u.String()
}
