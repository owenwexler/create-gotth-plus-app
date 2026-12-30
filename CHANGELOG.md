# Changelog

What changes in the projects `create-gotth-plus-app` creates. A project that exists already is not touched: to
bring changes over, follow the [GOTTH+ changelog](https://github.com/owenwexler/gotth-plus/blob/main/CHANGELOG.md),
which lists the breaking changes and what to do about each.

## 1.1.1 (2026-12-30)

- Fixed a test in projects with sign-in of any kind: `TestKeyLimiterIsCapped` failed about once in a hundred runs,
  by chance. The limiter itself was right and has not changed. If you created such a project with 1.1.0, copy the
  test from `internal/auth/auth_test.go` of a new one.

## 1.1 (2026-12-30)

New projects are GOTTH+ 1.1.

### Different from before

- **Go 1.27.5** is required.
- **`AllowedHosts` is required in production**: the hostnames the app is served on. Any other host gets a 421.
- **The app listens on `127.0.0.1`** unless `ListenHost` says otherwise. The generated Dockerfile sets `0.0.0.0`.
- The browser tests run in **Chromium and Firefox**, or what `E2E_BROWSERS` picks (also `blood`, a running Blood
  Browser). The generated CI workflow runs Chromium, Firefox and WebKit, always.
- `optimistic.OptimisticFlip` is now `optimistic.Flip`. The old name is deprecated: it still works, and will be removed
  in a future version.
- CSRF protection is per route: wrap each route that serves a page or changes something in `web(...)`. With
  sign-in, `web(...)` also loads the session and the user.
- `app.NewHandler` takes `app.Deps` and returns an error too.

### New in the projects

- Static files are compressed once, and sent with an ETag and cache headers.
- A panic in a handler becomes the error page or a toast, not a dropped connection.
- Building blocks: `internal/background`, `internal/flight`, `internal/apperr`, `internal/logsafe`, and
  `cache.CheckCacheBytes`.
- The cache, Redis and Memcached, has a circuit breaker.
- The query log (SQLite, Postgres and MySQL) goes through `slog` without parameter values.
- MySQL connections keep prepared statements, as SQLite's do. Postgres's driver already did.
- Both the rate limiter and the per-account limits of built-in sign-in are capped, so a flood of
  addresses or emails cannot use up memory.
- `.env` is written readable by its owner only, and so are new SQLite files.
- `js-checksums.txt`: the download of a known version of a JavaScript library is refused when its hash differs.

### The CLI itself

- `--version` prints the GOTTH+ release as well as the commit.
- `make update-deps` works in parallel.
