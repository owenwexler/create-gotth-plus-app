# GOTTH+ - run `make help` for the list of targets.

PLAYWRIGHT := go run github.com/mxschmitt/playwright-go/cmd/playwright

.DEFAULT_GOAL := help
.PHONY: help setup js generate css build run dev dev-templ dev-css air seed fmt vet test e2e-install e2e-blood vuln check clean

help: ## Show this help
	@grep -E '^[a-zA-Z0-9_-]+:.*## ' $(MAKEFILE_LIST) | awk -F ':.*## ' '{printf "  %-14s %s\n", $$1, $$2}'

setup: ## First-time setup: .env, Go modules, the JS libraries, the test browsers (E2E_BROWSERS) and a first build
	@test -f .env || (install -m 600 .env.example .env && echo "created .env from .env.example")
	go mod download
	$(MAKE) js generate css e2e-install

js: ## Download the latest htmx, its preload extension, Alpine (CSP build) and hx-optimistic into static/js
	./download-js.sh

generate: ## Regenerate *_templ.go from the .templ files
	templ generate

css: ## Build the minified Tailwind CSS
	tailwindcss -i static/input.css -o static/output.css --minify

build: generate css ## Build the server binary into ./tmp/main
	go build -o ./tmp/main ./cmd/server

run: generate css ## Run the server without live reload
	go run ./cmd/server

dev: ## Live reload: Tailwind and templ watchers; open the proxy at http://localhost:7331
	$(MAKE) -j2 dev-css dev-templ

dev-templ:
	templ generate --watch --cmd="go run ./cmd/server" --proxy="http://localhost:$$(sed -n 's/^Port=//p' .env | tr -d '"')"

dev-css:
	tailwindcss -i static/input.css -o static/output.css --watch

air: ## Alternative live reload with air (config in air.toml); run `make dev-css` beside it
	air -c air.toml

seed: ## Load seedData.json through the dev-only POST /seed route (the server must be running)
	./seed.sh

fmt: ## Format Go and templ files
	gofmt -w cmd internal
	templ fmt .

vet: ## Vet everything, including the e2e tests
	go vet -tags e2e ./...

# The e2e build tag adds the browser tests to the unit and integration tests, wherever they live, so this
# works for any layout. E2E_BROWSERS picks the browsers they run in, from the environment or the command
# line (`make test E2E_BROWSERS=firefox`); it is not read from .env:
#   chromium+firefox (the default)     also runs where Playwright's WebKit does not (some Linux distributions)
#   chromium | firefox | webkit        one engine
#   chromium+firefox+webkit, or all    every engine, as in CI
#   blood                              a running Blood Browser (`make e2e-blood`): quicker, no real engine
# In CI (the CI variable is set) the tests run in every engine whatever this says; another setting stops them.
# Set AXE_CORE_JS to the path of an axe.min.js to include the accessibility scan.
test: generate css ## Unit, integration and end-to-end tests (needs `make js` and `make e2e-install` once); E2E_BROWSERS picks the browsers
	go test -race -count=1 -tags e2e ./...

# The same names as browserSettings in cmd/server/e2e_browsers_test.go; a test there fails if they drift.
# blood needs Playwright's driver and no browser of Playwright's: any playwright command downloads the
# driver first, and `install` without a browser would download all three.
# In CI (the CI variable, unless it is "false" or "0") the setting is every engine, as in the tests: left
# out it means that, and anything else is refused.
e2e-install: ## Download what E2E_BROWSERS selects (default chromium+firefox; in CI always all), once per setting; WITH_DEPS=1 adds system packages (CI)
	@setting="$${E2E_BROWSERS:-chromium+firefox}"; \
	case "$${CI:-}" in \
		""|false|0) ;; \
		*) case "$${E2E_BROWSERS:-all}" in \
			chromium+firefox+webkit|all) setting=all ;; \
			*) echo "E2E_BROWSERS=$$E2E_BROWSERS is not allowed in CI (CI is set), which always runs chromium+firefox+webkit: remove it from the job" >&2; exit 1 ;; \
		esac ;; \
	esac; \
	case "$$setting" in \
		chromium|firefox|webkit) browsers="$$setting" ;; \
		chromium+firefox) browsers="chromium firefox" ;; \
		chromium+firefox+webkit|all) browsers="chromium firefox webkit" ;; \
		blood) echo "E2E_BROWSERS=blood: the Playwright driver only; Blood Browser itself is installed separately"; exec $(PLAYWRIGHT) --version ;; \
		*) echo "E2E_BROWSERS=$$E2E_BROWSERS is not a browser setting; use one of: chromium, firefox, webkit, chromium+firefox, chromium+firefox+webkit, all, blood" >&2; exit 1 ;; \
	esac; \
	set -x; $(PLAYWRIGHT) install $(if $(WITH_DEPS),--with-deps) $$browsers

# Leave it running in a terminal of its own, then: make test E2E_BROWSERS=blood. For another port:
# make e2e-blood BLOOD_PORT=9333, and E2E_BLOOD_URL=http://127.0.0.1:9333 for the tests.
e2e-blood: ## Start Blood Browser for E2E_BROWSERS=blood (needs blood-browser on PATH); stop it with Ctrl-C
	blood-browser serve --cdp --port=$(or $(BLOOD_PORT),9222)

vuln: ## Check dependencies and the standard library for known vulnerabilities
	go run golang.org/x/vuln/cmd/govulncheck@latest ./...

check: generate fmt vet test ## Everything that must pass before a commit

clean: ## Remove build output
	rm -rf tmp static/output.css

codegen:
	go run github.com/mxschmitt/playwright-go/cmd/playwright codegen "http://localhost:$$(sed -n 's/^Port=//p' .env | tr -d '"')"
