// Package config reads and validates the environment. GetEnv reports every problem at once, so a bad
// deploy is fixed in one round, and the server refuses to start rather than run half-configured.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/joho/godotenv"
)

// defaultListenHost keeps a server nobody configured off the network.
const defaultListenHost = "127.0.0.1"

// Env is the server's validated configuration, one field per variable in .env.example.
type Env struct {
	// GoEnv is "development" or "production".
	GoEnv string
	// Port is the TCP port to listen on.
	Port string
	// ListenHost is the address to listen on. The default, 127.0.0.1, is reachable from this machine
	// only; 0.0.0.0 is every interface, which a container needs.
	ListenHost string
	// AllowedHosts are the hostnames the server answers to. Required in production; empty allows any.
	AllowedHosts []string
	// DatabasePath is the SQLite file. Defaults to app.db.
	DatabasePath string
	// CacheURL is the server-side cache: a Redis or Redis-compatible server. Empty: no cache.
	CacheURL string
	// CacheKeyPrefix optionally goes in front of every cache key ("<prefix>:<key>").
	CacheKeyPrefix string
	// SeedAdminKey optionally protects POST /seed in development. Never used in production.
	SeedAdminKey string
}

// IsProduction reports whether the app runs in production mode.
func (e Env) IsProduction() bool {
	return e.GoEnv == "production"
}

// GetEnv reads .env and the process environment (which wins) and validates the result. It panics when the
// configuration is not valid.
func GetEnv() Env {
	if err := loadDotEnv(); err != nil {
		panic(err.Error())
	}
	env, err := parse(os.Getenv)
	if err != nil {
		panic(err.Error())
	}

	return env
}

// loadDotEnv puts the variables of .env that are not set yet into the environment. In production the
// platform provides the environment, so a missing file is fine; a malformed one is not. godotenv's error
// for that repeats the line, which may hold a secret, so it is not passed on.
func loadDotEnv() error {
	err := godotenv.Load()
	var pathErr *fs.PathError
	switch {
	case err == nil, errors.Is(err, fs.ErrNotExist):
		return nil
	case errors.As(err, &pathErr):
		return fmt.Errorf("reading .env: %w", pathErr)
	}

	return errors.New("reading .env: the file is malformed")
}

// parse builds an Env from a lookup function (os.Getenv in the app, a map in tests). Its errors never
// hold the value of a secret.
func parse(get func(string) string) (Env, error) {
	env := Env{
		GoEnv:        get("GoEnv"),
		Port:         get("Port"),
		ListenHost:   get("ListenHost"),
		DatabasePath: get("DatabasePath"),
		SeedAdminKey: get("SeedAdminKey"),

		CacheURL:       get("CacheURL"),
		CacheKeyPrefix: get("CacheKeyPrefix"),
	}

	var problems []string
	fail := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }

	// fail fast: an unknown mode must never silently behave like development
	if env.GoEnv != "development" && env.GoEnv != "production" {
		fail(`GoEnv must be "development" or "production", got %q`, env.GoEnv)
	}

	if env.Port == "" {
		fail("Port must be set")
	} else if _, err := strconv.ParseUint(env.Port, 10, 16); err != nil {
		fail("Port must be a number from 0 to 65535, got %q", env.Port)
	}

	if env.ListenHost == "" {
		env.ListenHost = defaultListenHost
	} else if _, err := netip.ParseAddr(env.ListenHost); err != nil && env.ListenHost != "localhost" {
		fail("ListenHost must be an IP address or localhost, got %q", env.ListenHost)
	}

	hosts, err := parseHosts(get("AllowedHosts"))
	if err != nil {
		fail("%v", err)
	} else if env.IsProduction() && len(hosts) == 0 {
		fail("AllowedHosts must be set in production: the hostnames the app is served on, e.g. example.com,www.example.com")
	}
	env.AllowedHosts = hosts

	if env.DatabasePath == "" {
		env.DatabasePath = "app.db"
	}

	if len(problems) > 0 {
		return Env{}, errors.New("invalid configuration:\n  - " + strings.Join(problems, "\n  - "))
	}

	return env, nil
}

// parseHosts parses a comma-separated list of hostnames, without scheme, port or path.
func parseHosts(raw string) ([]string, error) {
	var hosts []string
	for _, h := range strings.Split(raw, ",") {
		h = strings.TrimSpace(h)
		if h == "" {
			continue
		}
		if u, err := url.Parse("https://" + h); err != nil || u.Hostname() != h || strings.ContainsAny(h, "*:") {
			return nil, fmt.Errorf("AllowedHosts: %q is not a hostname like example.com", h)
		}
		hosts = append(hosts, h)
	}

	return hosts, nil
}
