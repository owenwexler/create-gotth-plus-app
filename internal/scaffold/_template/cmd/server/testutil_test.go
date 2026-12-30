package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/owenwexler/gotth-plus/internal/app"
	"github.com/owenwexler/gotth-plus/internal/background"
	"github.com/owenwexler/gotth-plus/internal/cache"
	"github.com/owenwexler/gotth-plus/internal/config"
	"github.com/owenwexler/gotth-plus/internal/database"
	"github.com/owenwexler/gotth-plus/internal/model"
)

// TestMain moves to the project root, because the server reads static/ and seedData.json relative
// to its working directory.
func TestMain(m *testing.M) {
	if err := os.Chdir(filepath.Join("..", "..")); err != nil {
		fmt.Fprintln(os.Stderr, "chdir to project root:", err)
		os.Exit(1)
	}
	for _, check := range beforeTests {
		if err := check(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	code := m.Run()
	for _, cleanup := range afterTests {
		cleanup()
	}
	os.Exit(code)
}

// beforeTests run once, before the first test; an error stops the run (the e2e build checks E2E_BROWSERS).
var beforeTests []func() error

// afterTests run once, after every test in the package (the e2e build adds the browsers' shutdown).
var afterTests []func()

// newTestApp builds the real handler (every route behind every middleware) on a throwaway database.
func newTestApp(t *testing.T, env config.Env) (http.Handler, *gorm.DB) {
	t.Helper()

	db, err := database.ConnectDb(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeDB(db) })

	// only the seed handler migrates in the app, so a fresh test database needs every model migrated here.
	// Add new models to this list.
	if err := db.AutoMigrate(&model.Example{}); err != nil {
		t.Fatalf("migrate test db: %v", err)
	}

	return newHandler(t, env, db), db
}

// newHandler is app.NewHandler with no cache and a background group that has stopped before the database
// closes (cleanups run last in, first out).
func newHandler(t testing.TB, env config.Env, db *gorm.DB) http.Handler {
	t.Helper()
	tasks := background.New()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := tasks.Shutdown(ctx); err != nil {
			t.Error(err)
		}
	})

	handler, err := app.NewHandler(env, app.Deps{DB: db, Cache: cache.Disabled(), Background: tasks})
	if err != nil {
		t.Fatal(err)
	}

	return handler
}

var devEnv = config.Env{GoEnv: "development", Port: "0"}
