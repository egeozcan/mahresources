package models

import (
	"database/sql"
	"errors"
	"github.com/jmoiron/sqlx"
	sqlite3 "github.com/mattn/go-sqlite3"
	"gorm.io/driver/postgres"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"io"
	"log"
	"mahresources/constants"
	"mahresources/models/sqlitestats"
	"os"
	"strings"
	"sync"
	"time"
)

var registerOnce sync.Once

// registerSQLiteDriver registers SQLiteDriverName: go-sqlite3 applying PRAGMAs
// (journal_mode, synchronous, foreign_keys, busy_timeout) on every new connection
// via ConnectHook, so ALL connections in Go's connection pool have the correct
// settings, not just the first one, and beginning transactions as sqliteDriver
// describes.
func registerSQLiteDriver() {
	registerOnce.Do(func() {
		sql.Register(SQLiteDriverName, &sqliteDriver{sqlite3.SQLiteDriver{
			ConnectHook: func(conn *sqlite3.SQLiteConn) error {
				// WAL mode allows concurrent readers while writing, preventing
				// the locking contention that occurs with the default DELETE journal mode.
				if _, err := conn.Exec("PRAGMA journal_mode = WAL", nil); err != nil {
					return err
				}
				// synchronous=NORMAL is safe with WAL and avoids a full fsync on every commit.
				if _, err := conn.Exec("PRAGMA synchronous = NORMAL", nil); err != nil {
					return err
				}
				if _, err := conn.Exec("PRAGMA foreign_keys = ON", nil); err != nil {
					return err
				}
				if _, err := conn.Exec("PRAGMA busy_timeout = 10000", nil); err != nil {
					return err
				}
				// MRQL's MEDIAN, PERCENTILE, STDDEV and VARIANCE compile to these.
				return sqlitestats.Register(conn)
			},
		}})
	})
}

// dbLoggerConfig returns the GORM logger config for the given log destination
// and slow-query threshold. With no destination and no threshold, logging is
// disabled entirely (zero-value config, discard writer).
func dbLoggerConfig(logType string, slowThreshold time.Duration) logger.Config {
	if logType == "" {
		if slowThreshold <= 0 {
			return logger.Config{}
		}
		// Slow-query-only mode: no full SQL log was requested, so only
		// warn-level output (slow queries and errors) goes to stdout.
		return logger.Config{SlowThreshold: slowThreshold, LogLevel: logger.Warn, Colorful: true}
	}
	// An explicit log destination gets full Info logging; with a threshold
	// set, GORM additionally tags matching queries with "SLOW SQL >=".
	return logger.Config{SlowThreshold: slowThreshold, LogLevel: logger.Info, Colorful: true}
}

// CreateDatabaseConnection opens the main GORM connection. When slowThreshold
// is positive, the returned *SlowQueryLogger exposes SetSink so slow queries
// can additionally be forwarded to the application log; it is nil otherwise.
func CreateDatabaseConnection(dbType, dsn, logType string, slowThreshold time.Duration) (*gorm.DB, *SlowQueryLogger, error) {
	var dbLogger logger.Interface
	var db *gorm.DB

	config := dbLoggerConfig(logType, slowThreshold)

	switch logType {
	case "STDOUT":
		logWriter := log.New(os.Stdout, "\r\n", log.LstdFlags)
		logWriter.Println("Logging to STDOUT")
		dbLogger = logger.New(
			logWriter,
			config,
		)
	case "":
		if slowThreshold > 0 {
			logWriter := log.New(os.Stdout, "\r\n", log.LstdFlags)
			logWriter.Printf("Logging slow queries (>= %v) to STDOUT", slowThreshold)
			dbLogger = logger.New(logWriter, config)
		} else {
			dbLogger = logger.New(
				log.New(io.Discard, "", 0),
				config,
			)
		}
	default:
		open, err := os.OpenFile(logType, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0644)

		if err != nil {
			return nil, nil, err
		}

		dbLogger = logger.New(
			log.New(open, "\r\n", log.LstdFlags), // io writer
			config,
		)
	}

	var slowLogger *SlowQueryLogger
	if slowThreshold > 0 {
		slowLogger = newSlowQueryLogger(dbLogger, slowThreshold)
		dbLogger = slowLogger
	}

	switch dbType {
	case constants.DbTypePosgres:
		// DisableForeignKeyConstraintWhenMigrating is required because models
		// have circular FK references (Group ↔ Resource via many2many + Owner).
		// GORM can't determine a valid migration order for circular deps.
		// FK constraints should be added via a proper migration tool for production.
		if pgDb, err := gorm.Open(postgres.Open(dsn), &gorm.Config{
			Logger:                                   dbLogger,
			DisableForeignKeyConstraintWhenMigrating: true,
		}); err != nil {
			return nil, nil, err
		} else {
			db = pgDb
		}
	case constants.DbTypeSqlite:
		registerSQLiteDriver()

		if sqliteDb, err := gorm.Open(&sqlite.Dialector{
			DriverName: SQLiteDriverName,
			DSN:        dsn,
		}, &gorm.Config{
			Logger: dbLogger,
		}); err != nil {
			return nil, nil, err
		} else {
			db = sqliteDb
		}
	default:
		return nil, nil, errors.New("please set the DB_TYPE env var to SQLITE or POSTGRES")
	}

	return db, slowLogger, nil
}

// CreateReadOnlyDatabaseConnection opens the handle saved SQL queries run on. On
// SQLite it uses ReadOnlySQLiteDriverName, which refuses writes, ATTACH and reads
// of sensitive tables on every connection whatever the DSN says; with an empty
// DSN that is a private, empty temporary database. On Postgres the caller runs
// each query in a read-only transaction (RunReadOnlyQuery).
func CreateReadOnlyDatabaseConnection(dbType, dsn string) (*sqlx.DB, error) {
	if dbType == strings.ToLower(constants.DbTypeSqlite) {
		registerReadOnlySQLiteDriver()
		dbType = ReadOnlySQLiteDriverName
	}

	return sqlx.Open(dbType, dsn)
}
