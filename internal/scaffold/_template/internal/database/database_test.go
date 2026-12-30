package database

import (
	"os"
	"path/filepath"
	"testing"

	"gorm.io/gorm"
)

func connect(t *testing.T, path string) *gorm.DB {
	t.Helper()
	db, err := ConnectDb(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})

	return db
}

// A new database is for the app's user only, whatever the umask; an existing file keeps its mode.
func TestNewDatabaseIsPrivate(t *testing.T) {
	dir := t.TempDir()
	existing := filepath.Join(dir, "existing.db")
	if err := os.WriteFile(existing, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(existing, 0o640); err != nil { // WriteFile's mode goes through the umask
		t.Fatal(err)
	}

	for _, tt := range []struct {
		dsn, file string
		want      os.FileMode
	}{
		{filepath.Join(dir, "new.db"), "new.db", 0o600},
		{"file:" + filepath.Join(dir, "url.db") + "?cache=private", "url.db", 0o600},
		{existing, "existing.db", 0o640},
	} {
		if err := connect(t, tt.dsn).Exec("CREATE TABLE t (id INTEGER)").Error; err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(filepath.Join(dir, tt.file))
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != tt.want {
			t.Errorf("%s: mode %o, want %o", tt.file, got, tt.want)
		}
	}
}

func TestInMemoryDatabaseMakesNoFile(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, dsn := range []string{":memory:", "file::memory:?cache=shared", "file:test?mode=memory"} {
		if err := connect(t, dsn).Exec("SELECT 1").Error; err != nil {
			t.Fatal(err)
		}
	}
	if files, err := os.ReadDir("."); err != nil || len(files) != 0 {
		t.Errorf("files %v, %v; want none", files, err)
	}
}
