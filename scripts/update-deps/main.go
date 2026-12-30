// Command update-deps refreshes what generated projects pin: internal/scaffold/pins.go (Tailwind,
// GitHub Actions and images for the Dockerfile and CI), and internal/scaffold/_deps (for each set of
// choices that changes the dependencies, it generates a project, runs `go get` for the driver and
// `go mod tidy`, and saves the go.mod and go.sum). Run it with `make update-deps` from the
// repository root.
package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"golang.org/x/mod/modfile"

	"github.com/owenwexler/create-gotth-plus-app/internal/options"
	"github.com/owenwexler/create-gotth-plus-app/internal/scaffold"
)

// modules are updated to their latest version for each database choice (the DepsKey of the
// database alone: no auth, no cache, E2E tests). Everything else stays at the template's versions.
var modules = map[string][]string{
	"sqlite-cgo":    nil,
	"sqlite-purego": {"github.com/glebarez/sqlite@latest", "github.com/glebarez/go-sqlite@latest", "modernc.org/sqlite@latest"},
	"postgres":      {"gorm.io/driver/postgres@latest", "github.com/jackc/pgx/v5@latest"},
	"mysql":         {"gorm.io/driver/mysql@latest", "github.com/go-sql-driver/mysql@latest"},
}

// Modules updated to their latest version for the sign-in methods and caches.
var (
	passwordModules = []string{"github.com/alexedwards/scs/v2@latest", "golang.org/x/crypto@latest"}
	oauthModules    = []string{"github.com/alexedwards/scs/v2@latest", "golang.org/x/oauth2@latest", "github.com/coreos/go-oidc/v3@latest"}
	cacheModules    = map[options.Cache][]string{
		options.Redis:     {"github.com/redis/go-redis/v9@latest", "github.com/alicebob/miniredis/v2@latest"},
		options.Memcached: {"github.com/bradfitz/gomemcache@latest"},
	}
)

// dbKey is the database part of o's DepsKey ("sqlite-purego-auth-oauth-redis-noe2e" -> "sqlite-purego").
func dbKey(o options.Options) string {
	o.Auth, o.Cache, o.E2E = options.NoAuth, options.NoCache, true
	return scaffold.DepsKey(o)
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "update-deps:", err)
		os.Exit(1)
	}
}

func run() error {
	out := filepath.Join("internal", "scaffold", "_deps")
	if _, err := os.Stat(out); err != nil {
		return fmt.Errorf("run from the repository root: %w", err)
	}

	tmpl := scaffold.Template()
	templateModule, err := templateModulePath(tmpl)
	if err != nil {
		return err
	}

	goVersion, _, err := scaffold.Requirements(tmpl)
	if err != nil {
		return err
	}
	if err := updatePins(goVersion); err != nil {
		return err
	}

	// each set is built in a directory of its own, so several can run at once
	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		errs  []error
		slots = make(chan struct{}, max(1, runtime.NumCPU()/2))
	)
	for _, o := range scaffold.DepsChoices() {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()

			log, err := updateSet(tmpl, templateModule, out, o)
			mu.Lock()
			defer mu.Unlock()
			fmt.Printf("== %s\n%s", scaffold.DepsKey(o), log)
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", scaffold.DepsKey(o), err))
			}
		})
	}
	wg.Wait()

	return errors.Join(errs...)
}

// updateSet writes the go.mod and go.sum of one set of choices, and returns what the go commands printed.
func updateSet(tmpl fs.FS, templateModule, out string, o options.Options) (log string, err error) {
	var printed strings.Builder
	goCmd := func(dir string, args ...string) error {
		fmt.Fprintf(&printed, "   go %s\n", strings.Join(args, " "))
		cmd := exec.Command("go", args...)
		cmd.Dir = dir
		cmd.Stdout = &printed
		cmd.Stderr = &printed
		return cmd.Run()
	}

	key := scaffold.DepsKey(o)
	dir, err := os.MkdirTemp("", "update-deps-"+key+"-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)

	o.Name = "app"
	// keep the template's module path, so the saved go.mod needs no renaming
	o.ModulePath = templateModule
	p, err := scaffold.BuildWithoutDeps(tmpl, o, dir)
	if err != nil {
		return "", err
	}
	if err := p.Write(dir); err != nil {
		return "", err
	}

	db, ok := modules[dbKey(o)]
	if !ok {
		return "", fmt.Errorf("no modules entry for database %q", dbKey(o))
	}
	if db != nil {
		// The template pins the C library of its own driver. go mod tidy would keep that line as long as any
		// module mentions the library, although nothing here is built with it.
		if err := goCmd(dir, "mod", "edit", "-droprequire=gorm.io/driver/sqlite", "-droprequire=github.com/mattn/go-sqlite3"); err != nil {
			return printed.String(), err
		}
	}
	mods := append([]string{}, db...)
	mods = append(mods, cacheModules[o.Cache]...)
	if o.HasMethod(options.Password) {
		mods = append(mods, passwordModules...)
	}
	if o.HasOAuth() {
		mods = append(mods, oauthModules...)
	}
	if o.Auth == options.SupabaseAuth {
		mods = append(mods, "github.com/alexedwards/scs/v2@latest")
	}
	if len(mods) > 0 {
		if err := goCmd(dir, append([]string{"get"}, mods...)...); err != nil {
			return printed.String(), err
		}
	}
	if err := goCmd(dir, "mod", "tidy"); err != nil {
		return printed.String(), err
	}

	dest := filepath.Join(out, key)
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return printed.String(), err
	}
	// go.mod is saved as go.mod.tmpl: go:embed skips directories that contain a go.mod
	for f, stored := range map[string]string{"go.mod": "go.mod.tmpl", "go.sum": "go.sum"} {
		b, err := os.ReadFile(filepath.Join(dir, f))
		if err != nil {
			return printed.String(), err
		}
		if err := os.WriteFile(filepath.Join(dest, stored), b, 0o644); err != nil {
			return printed.String(), err
		}
	}
	fmt.Fprintf(&printed, "   wrote %s\n", dest)

	return printed.String(), nil
}

// templateModulePath is the module path in the template's go.mod.
func templateModulePath(tmpl fs.FS) (string, error) {
	b, err := fs.ReadFile(tmpl, "go.mod.tmpl")
	if err != nil {
		return "", err
	}
	path := modfile.ModulePath(b)
	if path == "" {
		return "", fmt.Errorf("template go.mod has no module line")
	}
	return path, nil
}
