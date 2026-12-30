// Package app builds the full HTTP handler (routes plus global middleware) so that
// cmd/server and the integration tests run exactly the same wiring.
package app

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/go-playground/validator/v10"
	"gorm.io/gorm"

	"github.com/owenwexler/gotth-plus/internal/assets"
	"github.com/owenwexler/gotth-plus/internal/background"
	"github.com/owenwexler/gotth-plus/internal/cache"
	"github.com/owenwexler/gotth-plus/internal/config"
	"github.com/owenwexler/gotth-plus/internal/csrf"
	"github.com/owenwexler/gotth-plus/internal/factory"
	"github.com/owenwexler/gotth-plus/internal/handler"
	"github.com/owenwexler/gotth-plus/internal/middleware"
	"github.com/owenwexler/gotth-plus/internal/repository"
	"github.com/owenwexler/gotth-plus/internal/requestid"
	"github.com/owenwexler/gotth-plus/internal/seed"
	"github.com/owenwexler/gotth-plus/internal/service"
)

// Deps are what the handler is built on. The caller owns them: it closes them, last opened first, once no
// handler can still be using them.
type Deps struct {
	DB *gorm.DB
	// Cache is the server-side cache: cache.Disabled() when CacheURL is empty.
	Cache cache.Cache
	// Background runs work that outlives a request. Shut it down after the server and before the cache and
	// the database.
	Background *background.Group
}

// NewHandler registers every route and wraps them in the global middleware. It fails when the static files
// cannot be found.
func NewHandler(env config.Env, d Deps) (http.Handler, error) {
	mux, err := newMux(env, d)
	if err != nil {
		return nil, err
	}

	return buildHandler(env, mux), nil
}

// newMux wires the dependencies and registers every route. Register new routes here. Pass d.Cache to the
// repositories or services that read through the cache with cache.CheckCache, and d.Background to the
// handlers that start work the response does not wait for.
//
// Every route that serves a page or changes something goes through web, which adds and checks the CSRF
// token. Static files and the health check do not: they need no token, and a cookie would keep a CDN from
// caching them.
func newMux(env config.Env, d Deps) (*http.ServeMux, error) {
	files := assets.Options{Private: []string{"input.css"}} // Tailwind's source
	if env.IsProduction() {
		files.MaxAge = staticMaxAge
	}
	static, err := assets.New("static", files)
	if err != nil {
		return nil, err
	}
	web := csrf.Middleware(env.IsProduction())

	validate := validator.New()

	exampleRepo := repository.NewExampleRepository(d.DB)
	greetingSvc := service.NewGreetingService()
	healthHandler := handler.NewHealthHandler(d.DB)
	seedHandler := seed.NewSeedHandler(d.DB, exampleRepo)

	mux := http.NewServeMux()
	mux.Handle("GET /static/", http.StripPrefix("/static/", static))
	mux.HandleFunc("GET /healthz", healthHandler.Check)
	// {$} matches "/" only, so unknown paths 404 instead of rendering the home page
	mux.Handle("GET /{$}", web(factory.RenderHome()))
	// everything else: a 404, but only after the CSRF check, as for a route that exists
	mux.Handle("/", web(http.NotFoundHandler()))

	// Example app: see "Removing the example app" in README.md
	mux.Handle("POST /hello", web(factory.Hello(greetingSvc, validate)))

	// Dev-only: the route is not registered at all in production, so it 404s.
	if !env.IsProduction() {
		mux.Handle("POST /seed", web(middleware.RequireAdminKey(env.SeedAdminKey,
			http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if err := seedHandler.Seed(r); err != nil {
					slog.ErrorContext(r.Context(), "seed failed", "err", err)
					http.Error(w, "seed failed", http.StatusInternalServerError)
					return
				}
				w.WriteHeader(http.StatusNoContent)
			}))))
	}

	return mux, nil
}

// staticMaxAge is how long browsers and a CDN use a static file without asking again. The names carry no
// version, so a deploy takes this long to reach everybody (or purge the CDN).
const staticMaxAge = time.Hour

// MaxBodyBytes caps every request body; raise it for routes that accept uploads.
const MaxBodyBytes = 1 << 20

// buildHandler wraps the mux in the global middleware. Outermost runs first, so cheap rejections
// (host, rate limit, cross-origin, body size) happen before any handler work. The CSRF check is per route
// (web in newMux), so files and health checks carry no cookie.
func buildHandler(env config.Env, mux http.Handler) http.Handler {
	// Limits are per client IP. Development is far looser so test suites and live reload don't trip them.
	limits := middleware.RateLimits{
		All:       middleware.Limit{Rate: 20, Burst: 60},
		Mutations: middleware.Limit{Rate: 5, Burst: 20},
		// a page asks for all of its files at once
		Static: middleware.Limit{Rate: 100, Burst: 300},
	}
	if !env.IsProduction() {
		limits = middleware.RateLimits{
			All:       middleware.Limit{Rate: 1000, Burst: 2000},
			Mutations: middleware.Limit{Rate: 500, Burst: 1000},
			Static:    middleware.Limit{Rate: 1000, Burst: 2000},
		}
	}

	// Rejects cross-origin browser requests using Sec-Fetch-Site/Origin (defence in depth next to the CSRF token).
	// Requests without those headers (curl, tests) pass; they are covered by the CSRF token check.
	crossOrigin := http.NewCrossOriginProtection()
	if !env.IsProduction() {
		// templ's live-reload proxy serves the app from another port
		for _, origin := range []string{"http://localhost:7331", "http://127.0.0.1:7331"} {
			if err := crossOrigin.AddTrustedOrigin(origin); err != nil {
				slog.Error("trusting dev origin", "origin", origin, "err", err)
			}
		}
	}

	handler := middleware.MaxBodyBytes(MaxBodyBytes)(mux)
	handler = crossOrigin.Handler(handler)
	handler = middleware.RateLimit(limits)(handler)
	// inside compression and the headers, so the 500 for a panic is an ordinary response
	handler = middleware.Recover(handler)
	handler = middleware.Compress(handler)
	// inside the security headers, so a refusal carries them too; probes call /healthz by address
	handler = middleware.AllowedHosts(env.AllowedHosts, "/healthz")(handler)
	handler = middleware.SecurityHeaders(env.IsProduction())(handler)
	handler = requestid.Middleware(handler)

	return handler
}
