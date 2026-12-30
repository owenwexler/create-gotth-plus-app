# GOTTH+

An opinionated, secure, production-ready starting point for the **GOTTH** stack: **Go**, **Templ**, **Tailwind CSS** and **HTMX**, plus a little **Alpine.js** for client-only state.

No Node, no npm, no bundler. Tailwind is the standalone CLI, and the browser libraries are plain files downloaded by a shell script.

The current version is **1.1**. [`CHANGELOG.md`](CHANGELOG.md) lists what changed and how to upgrade.

## What you get

- `net/http` server with timeouts, graceful shutdown and structured logs that carry a request ID
- Security middleware: strict Content-Security-Policy (no inline scripts, no `unsafe-eval`), HSTS in production, double-submit-cookie CSRF, cross-origin protection, an allow list of hostnames, per-IP rate limiting, request body limits, panic recovery
- Brotli/gzip compression, with static files compressed once and served with an ETag and cache headers
- Layered layout (`model` → `repository` → `service` → `factory`/`handler` → `view`) on SQLite and GORM
- Toasts and a spinner as Templ components, and htmx error handling that shows a toast instead of failing silently
- `hx-optimistic` wired up, with rollback on server errors
- htmx's `preload` extension loaded, ready to fetch pages and fragments on hover (see Preloading)
- A dev-only `/seed` route and a script that runs it with a valid CSRF token
- An optional server-side cache (Redis or Redis-compatible) and `cache.CheckCache`, which reads through it to the database, behind a circuit breaker
- Unit, integration and Playwright end-to-end tests, in Chromium, Firefox and WebKit
- `AGENTS.md` / `CLAUDE.md` guidance for AI coding agents

## Getting started

### Prerequisites

- Go 1.27.5+ and a C compiler (the SQLite driver uses CGO)
- [`templ`](https://templ.guide/quick-start/installation): `go install github.com/a-h/templ/cmd/templ@latest`
- The [Tailwind CSS standalone CLI](https://tailwindcss.com/blog/standalone-cli) (v4) on your `PATH` as `tailwindcss`
- `git`, `curl` and `make`
- Optional: [`air`](https://github.com/air-verse/air)

### Setup

```bash
make setup    # creates .env, downloads Go modules and the JS libraries, generates templ + CSS
make dev      # live reload; open http://localhost:7331
```

`make run` starts the server without live reload on the port in `.env` (3000 by default). `make help` lists every target.

### The JavaScript libraries

htmx, its `preload` extension, the Alpine.js CSP build and `hx-optimistic` are **not** included in this template. `make js` (`./download-js.sh`) downloads the latest version of each into `static/js` and prints its SHA-384 hash. A version listed in `js-checksums.txt` must have the hash recorded there or the download is refused; for a newer one, compare the hash with the upstream release, review the file, and add the line. It resolves versions from each project's git tags (the preload extension, which has no release tags of its own, from jsDelivr); pin one with `HTMX_VERSION=2.0.11 ./download-js.sh` (likewise `PRELOAD_VERSION`, `ALPINE_VERSION`, `HX_OPTIMISTIC_VERSION`). htmx stays on its 2.x line unless you set `HTMX_MAJOR`.

`.gitignore` excludes `static/js/*.min.js` so the template itself stays free of them. In your own project, remove that line and commit the files, so production serves copies you have pinned and reviewed.

### Preloading

htmx's [preload extension](https://htmx.org/extensions/preload/) is loaded on every page (`hx-ext="optimistic, preload"` on `<body>`), but nothing uses it yet. Add `preload` to a link or an `hx-get` element to fetch its response on `mousedown`, or `preload="mouseover"` to fetch it after a short hover, so the click is answered from the browser's cache:

```html
<nav preload="mouseover">            <!-- applies to every link inside -->
  <a href="/projects">Projects</a>
  <a href="/settings">Settings</a>
</nav>
<button hx-get="/tabs/activity" hx-target="#panel" preload="mouseover">Activity</button>
```

Good candidates are tabs, pagination and "next page" links. Only preload GETs that are cheap and change nothing: a preload is a real request (sent with an `HX-Preloaded: true` header), whether or not the user clicks. The browser may keep the answer for five seconds; every other page is sent with `Cache-Control: no-store`, so a page opened without a preload is always fresh. A route outside `web(...)` has to set its own `Cache-Control`, or its preloads are fetched twice.

### Server-side cache

The app can cache database results in Redis, or anything that speaks its protocol (Valkey, KeyDB,
Dragonfly, a managed Redis). It is off until you set `CacheURL` in `.env`:

```bash
CacheURL=redis://localhost:6379/0      # rediss://user:password@host:6380/0 for TLS
CacheKeyPrefix=myapp                   # optional: keys become myapp:<key>
```

For a local server, install Redis or Valkey from your package manager (`redis-server` / `valkey-server`),
or run `docker run --rm -p 6379:6379 valkey/valkey`. The tests need neither: they run against an
in-memory Redis.

`cache.CheckCache` is the read-through helper. It returns the cached value for a key, or calls your
function (usually a repository query), caches the result as JSON for the given time, and returns it:

```go
cities, err := cache.CheckCache(ctx, c, "cities", 7*24*time.Hour,
	func(ctx context.Context) ([]model.City, error) { return repo.Cities(ctx) })
```

- An error from your function is returned and never cached.
- The cache failing never fails a request: a read error counts as a miss and a write error is only
  logged, so with the cache server down every call goes to the database. Short timeouts keep that
  fallback quick, and after three failures in a row a circuit breaker skips the server altogether,
  trying it again every five seconds.
- With no `CacheURL`, the cache is `cache.Disabled()` and `CheckCache` always calls your function, so
  the same code runs with or without a cache server.
- Put everything the value depends on in the key (above all the user, for per-user data), and call
  `c.Delete(ctx, key)` when the data changes, or keep the time short enough that stale data doesn't matter.

When a handler sends the cached JSON as it is, `cache.CheckCacheBytes` returns those bytes without decoding
and encoding them again.

`main.go` connects at startup (`cache.Connect`) and passes the cache to `app.NewHandler` in `app.Deps`; hand it
from `newMux` to the repositories or services that need it. A bad `CacheURL` stops the app at startup; a cache
server that doesn't answer is only a warning in the log. `/healthz` doesn't check the cache, because the
app works without it.

### Seed data

With the server running in development:

```bash
make seed     # POST /seed with a valid CSRF token; loads seedData.json
```

## Project structure

```
cmd/server/         entry point: config, database, cache, server start, graceful shutdown
internal/
  app/              routes (newMux) and middleware chain (buildHandler), shared by main and the tests
  apperr/           the expected errors, and their HTTP statuses (apperr.Status)
  assets/           serves static/: compressed once, with ETags, never a listing or a private file
  background/       work that outlives a request, stopped before the database closes
  cache/            optional server-side cache (Redis) and CheckCache
  compress/         Brotli and gzip: negotiation and pooled writers
  config/           environment loading and validation
  csrf/             double-submit-cookie CSRF protection
  database/         SQLite connection (GORM) and the query log
  dto/              validated request shapes
  escaper/          SQL LIKE wildcard escaping
  flight/           one call for many concurrent requests for the same thing
  factory/          handler constructors (closures over dependencies)
  handler/          struct-based handlers (health check)
  helper/           generic helpers (Ternary, Count)
  logsafe/          shortens text from a request before it is logged
  middleware/       security headers, rate limit, compression, body limit, admin key
  model/            domain types
  optimistic/       hx-optimistic config builders
  repository/       data access behind interfaces, sentinel errors, pagination
  requestid/        request IDs in headers and logs
  seed/             the /seed route's logic
  service/          business logic
  styles/           shared Tailwind class strings
  view/             .templ components (and generated *_templ.go)
static/
  input.css         Tailwind entry point
  js/app.js         Alpine store and components, htmx hooks
  font/  icon/      your self-hosted fonts and icons
js-checksums.txt    the reviewed versions of the JS libraries and their hashes
download-js.sh      downloads htmx, its preload extension, Alpine (CSP) and hx-optimistic
seed.sh             runs POST /seed with a CSRF token
seedData.json       sample data
```

### Building blocks

Some packages are there for the app you build, and little or nothing in the template calls them yet. Keep the
ones you will use and delete the rest; each has its own tests and none is needed to run the template:

| Package | Use it when |
|---|---|
| `internal/background` | A request starts work it does not wait for (sending an email, warming a cache). `d.Background.Go(ctx, "name", task)` instead of a bare `go`: the task is cancelled and waited for at shutdown, and a panic in it does not stop the server. `main.go` already wires it. |
| `internal/flight` | Many requests ask for the same slow thing at once. They share one call, and a caller that gives up does not fail the others. |
| `internal/apperr` | A handler answers a repository or service error: `http.Error(w, "...", apperr.Status(err))`. |
| `internal/escaper` | A search uses `LIKE`. |
| `internal/optimistic` | An htmx element updates before the server answers. |
| `internal/helper` | `Ternary` and `Count` in templates. |
| `repository.Paginate` | A query returns a list. |

## Routes

| Method | Path | Purpose |
|---|---|---|
| GET | `/` | Splash page |
| POST | `/hello` | Example app: greeting fragment |
| GET | `/healthz` | Health check (pings the database) |
| POST | `/seed` | Load sample data (development only) |
| GET | `/static/*` | Static assets |

## Testing

```bash
make e2e-install   # once: downloads Chromium and Firefox for Playwright-Go (`make setup` does this too); for
                   # other browsers see "Choosing the browsers" below
make test          # everything: unit, integration (real routes and middleware, throwaway SQLite
                   # database) and end-to-end (a real browser)
make check         # generate, format, vet, test
```

The end-to-end tests are behind the `e2e` build tag: `make test` adds the tag, while a plain `go test ./...`
runs only the unit and integration tests and needs no browser.

### Choosing the browsers

One environment variable, `E2E_BROWSERS`, picks the browsers the end-to-end tests run in. Every test runs
once per browser, as a subtest named after it (`TestE2ESplashPage/firefox`).

| `E2E_BROWSERS` | Runs in | Use it for |
|---|---|---|
| `chromium+firefox` (the default) | Chromium, Firefox | Everyday runs; both work on every Linux distribution Playwright runs on |
| `chromium` | Chromium | One engine by itself |
| `firefox` | Firefox | One engine by itself |
| `webkit` | WebKit | One engine by itself |
| `chromium+firefox+webkit`, or `all` | Chromium, Firefox, WebKit | CI, or before a release |
| `blood` | [Blood Browser](#blood-browser), already running | The quickest local runs; it is not one of the three engines |

```bash
make e2e-install E2E_BROWSERS=all    # once per setting: downloads what the setting needs
make test E2E_BROWSERS=all           # or: E2E_BROWSERS=all make check
export E2E_BROWSERS=chromium         # or keep a setting for the whole shell session

# one test in one browser
E2E_BROWSERS=all go test -tags e2e -run 'TestE2ESplashPage/firefox' ./cmd/server/
```

The variable comes from the environment or the `make` command line. It is not read from `.env`, which
holds the server's configuration only. Leaving it out is never an error: the default runs. A value that is not in the table stops the run before the first test.

**CI always runs every engine.** When the `CI` variable is set (GitHub Actions and most CI services set
`CI=true`), the tests and `make e2e-install` use `chromium+firefox+webkit` without being told to. Leave
`E2E_BROWSERS` out of the workflow. Setting it to that value or `all` is accepted; any other value stops
the run, so a job cannot pass in fewer browsers than a merge requires. In the workflow, install the
browsers and their system packages with `make e2e-install WITH_DEPS=1`. To run a CI-like command on your own machine with another setting, add
`CI=false`.

Playwright's WebKit is built for Ubuntu and Debian. On other distributions it may need libraries the system
does not have (`make e2e-install WITH_DEPS=1` installs them where Playwright supports the package manager);
until then, the default, `chromium+firefox`, is the widest setting that runs.

#### Blood Browser

`E2E_BROWSERS=blood` attaches to a Blood Browser that is already running, instead of launching a browser:

```bash
make e2e-blood                 # in a terminal of its own: blood-browser serve --cdp, on port 9222
make test E2E_BROWSERS=blood   # in another
```

Blood Browser has to be installed (`blood-browser` on `PATH`); `make e2e-install E2E_BROWSERS=blood`
downloads only Playwright's driver. For another port, run `make e2e-blood BLOOD_PORT=9333` and set
`E2E_BLOOD_URL=http://127.0.0.1:9333` for the tests. A server that requires a token gets it from
`BLOOD_BROWSER_TOKEN`, and has to be started with `--allow-private-networks`, or it refuses to open the
app under test on `127.0.0.1`. The local server `make e2e-blood` starts needs neither.

It is quick, but it is none of the engines your visitors use, so a pass there does not replace a run in
them: run the default (or `all`) before a merge. A check Blood Browser cannot make is skipped there
with `skipIn(t, b, "why", blood)`; today that is one, the focus ring check, because Blood Browser draws no
focus ring of its own.

### Writing an end-to-end test

```go
func TestE2ESomething(t *testing.T) {
	inEachBrowser(t, func(t *testing.T, b engine) {
		a := newE2EApp(t, b) // or: page, consoleErrors := newPage(t, b)
		a.open(t, "/")
		// ...
	})
}
```

- `cmd/server/e2e_browsers_test.go` is the browser selection: the settings, `inEachBrowser`, `skipIn`, and one
  shared browser per engine, started on first use.
- `cmd/server/e2e_helpers_test.go` is the harness: a fresh browser context per test, and
  helpers for routes, tabs, and console errors.
- `cmd/server/e2e_generic_test.go` holds checks that apply to any app (visible focus rings, accessible toasts,
  no third-party requests, no horizontal scroll, loading without JavaScript). Keep them when you replace the example.
- The axe accessibility scan needs `axe-core`, which is not vendored. Run it with
  `AXE_CORE_JS=/path/to/axe.min.js make test`, or copy `axe.min.js` to `cmd/server/testdata/`; otherwise it is skipped.

## Removing the example app

The example app (the hello form and the counter) is confined to:

- `internal/view/example.templ` (and its generated `example_templ.go`), and the `@ExampleApp()` line in `internal/view/pages.templ`
- `internal/factory/example.go`
- the `POST /hello` route and `greetingSvc` in `internal/app/app.go`
- `GreetingService` in `internal/service/service.go` (and `service_test.go`) and `HelloRequest` in `internal/dto/dto.go`
- the `counter` component in `static/js/app.js`
- the hello and counter tests in `cmd/server/integration_test.go` and `cmd/server/e2e_test.go` (keep `e2e_browsers_test.go`, `e2e_helpers_test.go` and `e2e_generic_test.go`)

`model.Example`, `repository/example.go` (and `example_test.go`) and `seedData.json` are placeholders for the seed route; rename them to your first real model.

## Production notes

- Set `GoEnv=production`. That enables HSTS, `Secure` cookies, JSON logs and strict rate limits, and unregisters `/seed`.
- Set `AllowedHosts` to the hostnames the app is served on (`example.com,www.example.com`). Production does not start without it, and a request for any other host gets 421. `/healthz` is exempt, because probes call it by address.
- The server listens on `127.0.0.1`, for a reverse proxy on the same machine. In a container, set `ListenHost=0.0.0.0`, or the published port reaches nothing.
- Static files are cached by browsers and CDNs for an hour (`staticMaxAge` in `internal/app/app.go`), so a deploy takes that long to reach everybody unless you purge the CDN. Pages are never cached.
- Serve behind HTTPS. The rate limiter keys on the TCP peer address, so behind a reverse proxy put real-IP handling in front of it or rate-limit at the proxy.
- Commit the downloaded JS libraries and build `static/output.css` in your deploy step.
- If you use the cache, point `CacheURL` at a server only the app can reach, with a password and TLS (`rediss://`). See `SECURITY.md`.
- See `AGENTS.md` for the full conventions and security checklist.
