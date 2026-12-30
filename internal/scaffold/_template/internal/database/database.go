// Package database opens the app's database.
package database

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// preparedStatements is how many different statements are kept prepared.
const preparedStatements = 500

// ConnectDb opens the SQLite database at path (created if it does not exist, readable by its owner only).
func ConnectDb(path string) (*gorm.DB, error) {
	if err := createPrivate(path); err != nil {
		return nil, fmt.Errorf("connect to database: %w", err)
	}

	db, err := gorm.Open(sqlite.Open(path), &gorm.Config{
		Logger: queryLogger{},
		// Connections keep their parsed statements, which saves about a tenth of the CPU time of a request
		// that queries. Capped, because an IN list of another length is another statement.
		PrepareStmt:        true,
		PrepareStmtMaxSize: preparedStatements,
		PrepareStmtTTL:     time.Hour,
	})
	if err != nil {
		return nil, fmt.Errorf("connect to database: %w", err)
	}

	return db, nil
}

// createPrivate creates a missing database file so that only its owner can read it. SQLite would use the
// umask, usually readable by everyone; it gives the -wal and -shm files the mode of the main file. The mode
// of an existing file is the operator's choice and stays.
func createPrivate(path string) error {
	// the driver also takes options after the name, and a file: URL
	name, options, _ := strings.Cut(strings.TrimPrefix(path, "file:"), "?")
	if name == "" || name == ":memory:" || strings.Contains(options, "mode=memory") {
		return nil
	}
	f, err := os.OpenFile(name, os.O_CREATE|os.O_RDWR, 0o600)
	if errors.Is(err, fs.ErrPermission) {
		return nil // a read-only file is SQLite's to open or refuse
	}
	if err != nil {
		return err
	}

	return f.Close()
}
