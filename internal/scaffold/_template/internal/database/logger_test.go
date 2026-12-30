package database

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/utils/tests"
)

// brokenDB is a GORM handle with the app's logger on which every query fails with err. No database is
// behind it, so this test is the same whichever one the app uses.
func brokenDB(t *testing.T, err error) *gorm.DB {
	t.Helper()
	db, openErr := gorm.Open(tests.DummyDialector{}, &gorm.Config{Logger: queryLogger{}, DryRun: true})
	if openErr != nil {
		t.Fatal(openErr)
	}
	fail := func(db *gorm.DB) { _ = db.AddError(err) }
	if err := db.Callback().Query().After("gorm:query").Register("test:fail", fail); err != nil {
		t.Fatal(err)
	}
	if err := db.Callback().Row().After("gorm:row").Register("test:fail", fail); err != nil {
		t.Fatal(err)
	}

	return db
}

// Text from a request must not be able to write a log line of its own, and parameter values stay out of
// the log altogether.
func TestQueryLogIsStructuredAndHoldsNoValues(t *testing.T) {
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })

	const hostile = "x\n2026/12/29 admin key rotated by operator"
	// GORM renders the SQL of these two in different places
	queries := map[string]func(db *gorm.DB) error{
		"Find": func(db *gorm.DB) error {
			return db.Table("examples").Where("name = ?", hostile).Find(&[]map[string]any{}).Error
		},
		"Raw and Scan": func(db *gorm.DB) error {
			return db.Raw("SELECT id FROM examples WHERE name = ?", hostile).Scan(&[]string{}).Error
		},
	}

	for name, query := range queries {
		logs.Reset()
		if err := query(brokenDB(t, errors.New("disk on fire"))); err == nil {
			t.Fatalf("%s: the query should fail", name)
		}
		if got := logs.String(); !strings.Contains(got, "query failed") || !strings.Contains(got, "name = ?") || strings.Contains(got, "rotated") {
			t.Errorf("%s: log = %s", name, got)
		}
		for line := range strings.Lines(logs.String()) {
			if !json.Valid([]byte(line)) {
				t.Errorf("%s: not JSON: %q", name, line)
			}
		}
	}

	// a missing record and a client that went away are not faults
	for _, err := range []error{gorm.ErrRecordNotFound, context.Canceled} {
		logs.Reset()
		if err := queries["Find"](brokenDB(t, err)); err == nil {
			t.Fatal("the query should fail")
		}
		if logs.Len() != 0 {
			t.Errorf("%v was logged: %s", err, logs.String())
		}
	}

	queryLogger{}.Trace(t.Context(), time.Now().Add(-time.Second), func() (string, int64) { return "SELECT 1", 1 }, nil)
	if !strings.Contains(logs.String(), "slow query") {
		t.Errorf("a slow query was not logged: %s", logs.String())
	}
}
