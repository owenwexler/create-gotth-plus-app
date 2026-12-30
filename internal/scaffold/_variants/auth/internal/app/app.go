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
	"github.com/owenwexler/gotth-plus/internal/auth"
	"github.com/owenwexler/gotth-plus/internal/background"
	"github.com/owenwexler/gotth-plus/internal/cache"
	"github.com/owenwexler/gotth-plus/internal/config"
	"github.com/owenwexler/gotth-plus/internal/csrf"
	"github.com/owenwexler/gotth-plus/internal/factory"
	"github.com/owenwexler/gotth-plus/internal/handler"
	// cgpa:if password
	"github.com/owenwexler/gotth-plus/internal/mail"
	// cgpa:end
	"github.com/owenwexler/gotth-plus/internal/middleware"
	"github.com/owenwexler/gotth-plus/internal/repository"
	"github.com/owenwexler/gotth-plus/internal/requestid"
	"github.com/owenwexler/gotth-plus/internal/seed"
	"github.com/owenwexler/gotth-plus/internal/service"
	// cgpa:if oauth
	"github.com/owenwexler/gotth-plus/internal/view"
	// cgpa:end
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

// Option changes how NewHandler builds the app. Tests use them to swap in fakes.
type Option func(*options)

type options struct {
	// cgpa:if password
	mailer mail.Mailer
	// cgpa:end
	// cgpa:if oauth
	endpoints map[string]auth.Endpoints
	// cgpa:end
}

// WithMailer sends the app's emails through m instead of SMTP (or the log, in development).
//
// cgpa:if password
func WithMailer(m mail.Mailer) Option {
	return func(o *options) { o.mailer = m }
}

// newMailer is SMTP when SMTPHost is set, and the log otherwise (config refuses production without SMTP).
func newMailer(env config.Env) mail.Mailer {
	if env.SMTPHost == "" {
		return mail.LogMailer{}
	}
	return mail.SMTPMailer{Host: env.SMTPHost, Port: env.SMTPPort, Username: env.SMTPUsername, Password: env.SMTPPassword, From: env.MailFrom}
}

// WithEndpoints points the named sign-in provider ("google", "github", "apple") at other URLs.
// Tests use it to talk to a fake provider.
//
// cgpa:end
// cgpa:if oauth
func WithEndpoints(provider string, e auth.Endpoints) Option {
	return func(o *options) {
		if o.endpoints == nil {
			o.endpoints = map[string]auth.Endpoints{}
		}
		o.endpoints[provider] = e
	}
}

// NewHandler registers every route and wraps them in the global middleware. It fails when the static files
// cannot be found.
//
// cgpa:end
func NewHandler(env config.Env, d Deps, opts ...Option) (http.Handler, error) {
	o := options{}
	for _, opt := range opts {
		opt(&o)
	}
	// cgpa:if password
	if o.mailer == nil {
		o.mailer = newMailer(env)
	}
	// cgpa:end

	mux, err := newMux(env, d, o)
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
// token and then loads the session and the signed-in user. Static files and the health check do not: they
// need neither, and a cookie would keep a CDN from caching them.
func newMux(env config.Env, d Deps, o options) (*http.ServeMux, error) {
	files := assets.Options{Private: []string{"input.css"}} // Tailwind's source
	if env.IsProduction() {
		files.MaxAge = staticMaxAge
	}
	static, err := assets.New("static", files)
	if err != nil {
		return nil, err
	}

	sessions := auth.NewSessions(d.DB, env.IsProduction())
	users := repository.NewUserRepository(d.DB)
	// the CSRF check is outside, so a forged request is refused before any session lookup
	withCSRF, withUser := csrf.Middleware(env.IsProduction()), auth.Middleware(sessions, users)
	web := func(next http.Handler) http.Handler { return withCSRF(withUser(next)) }

	validate := validator.New()

	exampleRepo := repository.NewExampleRepository(d.DB)
	greetingSvc := service.NewGreetingService()
	healthHandler := handler.NewHealthHandler(d.DB)
	seedHandler := seed.NewSeedHandler(d.DB, exampleRepo)
	authHandlers := &factory.Auth{Sessions: sessions, Users: users, Secure: env.IsProduction()}
	// cgpa:if password
	authHandlers.Login.Password = true
	passwordHandlers := factory.NewPasswordAuth(authHandlers, service.NewAuthService(users, o.mailer, env.BaseURL), validate)
	// cgpa:end
	// cgpa:if oauth
	providers := newProviders(env, o.endpoints)
	for _, p := range providers.All() {
		authHandlers.Login.Providers = append(authHandlers.Login.Providers, view.LoginProvider{Name: p.Name, Label: p.Label})
	}
	oauthHandlers := factory.NewOAuth(authHandlers, providers, service.NewIdentityService(users, repository.NewIdentityRepository(d.DB)))
	// cgpa:end
	// cgpa:if supabase
	authHandlers.Login.Password = true
	supabaseProviders, buttons := supabaseProviderButtons(env.SupabaseProviders)
	authHandlers.Login.Providers = append(authHandlers.Login.Providers, buttons...)
	supabaseHandlers := factory.NewSupabase(authHandlers, auth.NewSupabase(env.SupabaseURL, env.SupabasePublishableKey),
		service.NewIdentityService(users, repository.NewIdentityRepository(d.DB)), validate, env.BaseURL, supabaseProviders)
	// cgpa:end
	// cgpa:if oidc
	// signing out here ends the provider's session too, when it has a logout endpoint
	if p := providers.Get("oidc"); p != nil {
		authHandlers.AfterLogout = func(r *http.Request) string { return p.LogoutURL(r.Context(), env.BaseURL+"/") }
	}
	// cgpa:end

	mux := http.NewServeMux()
	mux.Handle("GET /static/", http.StripPrefix("/static/", static))
	mux.HandleFunc("GET /healthz", healthHandler.Check)
	// {$} matches "/" only, so unknown paths 404 instead of rendering the home page
	mux.Handle("GET /{$}", web(factory.RenderHome()))
	// everything else: a 404, but only after the CSRF check, as for a route that exists
	mux.Handle("/", web(http.NotFoundHandler()))

	// Sign-in. Wrap routes that need a signed-in user in auth.RequireUser.
	mux.Handle("GET /login", web(authHandlers.LoginPage()))
	mux.Handle("POST /logout", web(authHandlers.Logout()))
	mux.Handle("GET /account", web(auth.RequireUser(authHandlers.Account())))
	mux.Handle("POST /logout-everywhere", web(auth.RequireUser(authHandlers.LogoutEverywhere())))
	// cgpa:if password
	mux.Handle("POST /login", web(passwordHandlers.Login()))
	mux.Handle("GET /signup", web(passwordHandlers.SignupPage()))
	mux.Handle("POST /signup", web(passwordHandlers.Signup()))
	mux.Handle("GET /verify-email", web(passwordHandlers.VerifyPage()))
	mux.Handle("POST /verify-email", web(passwordHandlers.Verify()))
	mux.Handle("GET /forgot-password", web(passwordHandlers.ForgotPage()))
	mux.Handle("POST /forgot-password", web(passwordHandlers.Forgot()))
	mux.Handle("GET /reset-password", web(passwordHandlers.ResetPage()))
	mux.Handle("POST /reset-password", web(passwordHandlers.Reset()))
	// cgpa:end
	// cgpa:if oauth
	mux.Handle("GET /auth/{provider}/login", web(oauthHandlers.Begin()))
	mux.Handle("GET /auth/{provider}/callback", web(oauthHandlers.Callback()))
	// cgpa:end
	// cgpa:if supabase
	// Supabase Auth: users and passwords live in Supabase; the app keeps its own session
	mux.Handle("POST /login", web(supabaseHandlers.Login()))
	mux.Handle("GET /signup", web(supabaseHandlers.SignupPage()))
	mux.Handle("POST /signup", web(supabaseHandlers.Signup()))
	mux.Handle("GET /forgot-password", web(supabaseHandlers.ForgotPage()))
	mux.Handle("POST /forgot-password", web(supabaseHandlers.Forgot()))
	mux.Handle("GET /reset-password", web(supabaseHandlers.ResetPage()))
	mux.Handle("POST /reset-password", web(supabaseHandlers.Reset()))
	mux.Handle("GET /auth/{provider}/login", web(supabaseHandlers.Begin()))
	mux.Handle("GET /auth/supabase/callback", web(supabaseHandlers.Callback()))
	// cgpa:end
	// cgpa:if apple
	// Apple comes back with a cross-site POST (response_mode=form_post). It carries no CSRF token by design,
	// so this one route skips web's check (and the cross-origin one, see buildHandler). The OAuth state (tied
	// to a cookie set when the sign-in began) and the ID token's nonce protect it instead.
	appleCallback := oauthHandlers.Callback()
	mux.Handle(appleCallbackRoute, withUser(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.SetPathValue("provider", "apple")
		appleCallback(w, r)
	})))
	// cgpa:end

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
				// cgpa:if password
				if err := seed.DevUser(r.Context(), users, env.SeedUserPassword); err != nil {
					slog.ErrorContext(r.Context(), "seed dev user failed", "err", err)
					http.Error(w, "seed failed", http.StatusInternalServerError)
					return
				}
				// cgpa:end
				w.WriteHeader(http.StatusNoContent)
			}))))
	}

	return mux, nil
}

// cgpa:if apple

// appleCallbackRoute is where Apple sends the browser back.
const appleCallbackRoute = "POST /auth/apple/callback"

// cgpa:end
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
	// cgpa:if apple
	// a cross-site POST by design: see its route in newMux
	crossOrigin.AddInsecureBypassPattern(appleCallbackRoute)
	// cgpa:end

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
