package main

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/owenwexler/gotth-plus/internal/config"
)

// runEnv is a configuration run can start with: a database of the test's own and a free port.
func runEnv(t *testing.T) config.Env {
	t.Helper()

	return config.Env{GoEnv: "development", ListenHost: "127.0.0.1", Port: "0", DatabasePath: filepath.Join(t.TempDir(), "test.db")}
}

// run opens everything, serves, and stops cleanly when its context ends.
func TestRunStopsWithItsContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := run(ctx, runEnv(t)); err != nil {
		t.Fatal(err)
	}
}

// run returns what stopped it from starting, after closing what it had opened.
func TestRunReportsWhyItDidNotStart(t *testing.T) {
	env := runEnv(t)
	env.Port = "-1"
	if err := run(context.Background(), env); err == nil {
		t.Error("run listens on port -1")
	}
}

func TestRunRefusesABadCacheURL(t *testing.T) {
	env := runEnv(t)
	env.CacheURL = "http://not-a-cache"
	if err := run(context.Background(), env); err == nil {
		t.Error("run accepted a CacheURL that is not a cache")
	}
}
