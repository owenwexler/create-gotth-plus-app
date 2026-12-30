# Changelog

GOTTH+ is a template: your app is a copy of it, so upgrading means bringing changes over by hand. Each release
lists the breaking changes first, with what to do about each. Versions are git tags (`v1.1.0`).

## 1.1 (2026-12-30)

A point release with the results of a security audit, a performance review and an architecture review of an app
built on GOTTH+, and end-to-end tests in more than one browser.

### Breaking changes

| Change | What to do |
|---|---|
| **Go 1.27.5** is required. | Update Go, `go.mod`, and the Go image in your Dockerfile and CI. |
| **`AllowedHosts` is required in production.** The server does not start without it, and answers 421 to any other host. | Set it to your hostnames, e.g. `AllowedHosts=example.com,www.example.com`. `/healthz` is exempt. |
| **The server listens on `127.0.0.1`** instead of every interface. | Behind a proxy on the same machine, nothing. In a container, or where another machine connects, set `ListenHost=0.0.0.0`. |
| `app.NewHandler(env, db, c)` is `app.NewHandler(env, app.Deps{DB: db, Cache: c, Background: tasks})` and returns an error too. | Update `main.go` and your tests; see `newHandler` in `cmd/server/testutil_test.go`. |
| CSRF protection is per route. | Wrap each route that serves a page or changes something: `mux.Handle("POST /tasks", web(handler))`. **A route you forget has no CSRF token check** (the cross-origin check still covers all routes). |
| `repository.ConstantPageSize` (a variable) is the constant `DefaultPageSize`. | Rename. |
| `service.NewGreetingService` returns `*GreetingService`; the `GreetingService` interface is gone from `service`. | Declare the interface where you use it, as `internal/factory/example.go` does. |
| `middleware.Compress` uses level 1 and leaves bodies under 1 KiB alone. | Nothing, unless a test expects a small body to be compressed. `CompressLevel` picks another level. |
| `MaxHeaderBytes` is 32 KiB, down from 1 MiB. | Raise it in `main.go` if your URLs or cookies are longer. |
| Static files are cached for an hour in production. | Purge your CDN after a deploy, or change `staticMaxAge`. |
| `static/input.css` and dotfiles under `static/` answer 404. | Nothing, unless you served one on purpose. |
| The end-to-end harness takes a browser: `newPage(t, b)`, `newE2EApp(t, b)`. | Wrap each browser test in `inEachBrowser(t, func(t *testing.T, b engine) { ... })`. |
| The end-to-end tests run in Chromium **and Firefox** by default. | Run `make e2e-install` again, or set `E2E_BROWSERS=chromium`. In CI all three engines always run. |

### Deprecated

- `optimistic.OptimisticFlip` is now `optimistic.Flip`. The old name still works in 1.1, but it **will be removed in a
  future version**: rename the calls. The arguments and the result are the same.

### Added

- **Browsers for the end-to-end tests** (`E2E_BROWSERS`): `chromium`, `firefox`, `webkit`, `chromium+firefox` (the
  default), `chromium+firefox+webkit` or `all`, and `blood` for a running Blood Browser (`make e2e-blood`). CI
  always runs Chromium, Firefox and WebKit. Leaving the variable out is never an error.
- `internal/assets`: static files are compressed once and kept, with an ETag, `Cache-Control` and 304 answers.
- `internal/background`: work that outlives a request is cancelled and waited for at shutdown, and a panic in
  it is logged instead of stopping the server.
- `internal/flight`: concurrent requests for the same thing share one call.
- `internal/apperr`: the expected errors and one mapping from them to HTTP statuses (`apperr.Status`). The
  repository errors are, or wrap, these.
- `internal/logsafe`: shortens text from a request before it is logged.
- `internal/compress`: content negotiation and pooled Brotli and gzip writers, used by the middleware and assets.
- `middleware.Recover`: a panic becomes the error page or toast with a 500, and is logged with its stack.
- `middleware.AllowedHosts`, and the settings `AllowedHosts` and `ListenHost`.
- `cache.CheckCacheBytes` returns the cached JSON without decoding it, and a circuit breaker skips a cache server
  that keeps failing.
- `js-checksums.txt`: the reviewed versions of the JS libraries. `download-js.sh` refuses a file whose hash differs.
- `make e2e-blood`, and `WITH_DEPS=1` for `make e2e-install`.

### Security

- Rate limiting: the table of clients is capped, so a flood of addresses cannot use up memory; IPv6 clients are
  counted per /64; static files have a limit of their own instead of none.
- Pages send `Cache-Control: no-store`, so a shared cache cannot hand one visitor's CSRF token to another. Static
  files and `/healthz` no longer set the cookie.
- A preloaded page (htmx's `preload` extension) may be kept by the visitor's own browser for five seconds, so the
  click that follows needs no second request.
- A request for a hostname that is not yours is refused, and the server stays off the network unless told otherwise.
- The database log goes through `slog` and never holds parameter values.
- A new SQLite file, and the `.env` that `make setup` creates, are readable by their owner only.
- An error about a malformed `.env` no longer repeats the line, which may hold a secret.
- `github.com/mattn/go-sqlite3` 1.14.55 and `github.com/andybalholm/brotli` 1.3.0.

### Performance

- Compression costs about a quarter of the CPU time per response, for responses about a fifth larger.
- Static files are compressed once instead of on every request.
- GORM keeps prepared statements (up to 500, for an hour), which saves about a tenth of the CPU time of a request that queries.
- With the cache server down, requests go straight to the database instead of waiting out a timeout per call.

### Changed

- `main` is split into `main` and `run`, which closes what it opened in reverse order whichever way it ends.
- Configuration errors are reported all at once. `Port` must be a number.
- `air.toml` runs `templ generate` before it builds and reloads the browser on port 7331, and `make air` now uses it
  (air ignored the file before, because it only reads `.air.toml` by itself).
- The `Paginate` test no longer depends on the example model, so it stays when you remove the example app.
- Every exported name has a doc comment, and the README lists the packages that are building blocks for your app.

## 1.0

The first version: Go, Templ, Tailwind CSS v4 and htmx with Alpine.js (CSP build), CSRF protection, security headers,
rate limiting, compression, a layered SQLite and GORM layout, an optional Redis cache, htmx's preload extension,
`hx-optimistic`, and unit, integration and end-to-end tests.
