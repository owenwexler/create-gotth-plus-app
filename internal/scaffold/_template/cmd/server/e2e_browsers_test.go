//go:build e2e

package main

// Which browsers the end-to-end tests drive. One environment variable, E2E_BROWSERS, decides:
//
//	chromium                  Chromium only
//	firefox                   Firefox only
//	webkit                    WebKit only
//	chromium+firefox          the default: also runs where Playwright's WebKit does not (some Linux distributions)
//	chromium+firefox+webkit   every engine, as in CI; "all" is the same
//	blood                     a Blood Browser that is already running: quicker, but no real engine is tested
//
// Leaving it out is always fine: the tests then run in the default, or in CI in every engine. CI (the CI
// variable, which GitHub Actions and most CI services set) runs every engine and nothing less, so there
// E2E_BROWSERS may only name that setting; anything else stops the run.
//
// `make e2e-install` reads the same variable and downloads what the setting needs. The names in its
// `case` must stay the ones in browserSettings; TestE2EBrowserSettingsMatchMakefile fails if they drift.

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/mxschmitt/playwright-go"
)

// The environment variables of the harness. They are read here, not in internal/config, because they
// configure the tests and never the server.
const (
	// browsersVar picks the browsers; see the table above.
	browsersVar = "E2E_BROWSERS"
	// ciVar says the tests run in CI: set, and neither "false" nor "0".
	ciVar = "CI"
	// bloodURLVar is where Blood Browser's DevTools server listens, for a port other than its default.
	bloodURLVar = "E2E_BLOOD_URL"
	// bloodTokenVar is Blood Browser's own variable for the token a server off loopback requires. Such a
	// server reaches the app under test, which is on 127.0.0.1, only if started with --allow-private-networks.
	bloodTokenVar = "BLOOD_BROWSER_TOKEN"
)

const (
	// defaultBrowsers is used when E2E_BROWSERS is not set.
	defaultBrowsers = "chromium+firefox"
	// ciBrowsers is the one setting CI runs.
	ciBrowsers = "chromium+firefox+webkit"
	// defaultBloodURL is where `blood-browser serve --cdp` listens when it is given no port.
	defaultBloodURL = "http://127.0.0.1:9222"
)

// engine names a browser the tests can drive. Subtests are named after it.
type engine string

const (
	chromium engine = "chromium"
	firefox  engine = "firefox"
	webkit   engine = "webkit"
	// blood is Blood Browser, attached to over the DevTools protocol instead of launched.
	blood engine = "blood"
)

// browserSetting is one value of E2E_BROWSERS and the engines it runs every test in, in order.
type browserSetting struct {
	name    string
	engines []engine
}

// browserSettings lists every value E2E_BROWSERS accepts. The Makefile's e2e-install has the same names.
var browserSettings = []browserSetting{
	{"chromium", []engine{chromium}},
	{"firefox", []engine{firefox}},
	{"webkit", []engine{webkit}},
	{"chromium+firefox", []engine{chromium, firefox}},
	{"chromium+firefox+webkit", []engine{chromium, firefox, webkit}},
	{"all", []engine{chromium, firefox, webkit}},
	{"blood", []engine{blood}},
}

// enginesFor returns the engines a value of E2E_BROWSERS selects. Empty means the default, or
// every engine in CI. Values are matched exactly (after trimming spaces), as the Makefile matches them.
//
// CI runs every engine and nothing less. A value that selects anything else there is an error and not
// quietly replaced: a job that asks for one browser and passes in three, or the reverse, misleads
// whoever reads it.
func enginesFor(value string, ci bool) ([]engine, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		value = defaultBrowsers
		if ci {
			value = ciBrowsers
		}
	}

	names := make([]string, len(browserSettings))
	for i, s := range browserSettings {
		names[i] = s.name
		if s.name != value {
			continue
		}
		if ci && !slices.Equal(s.engines, []engine{chromium, firefox, webkit}) {
			return nil, fmt.Errorf("%s=%q is not allowed in CI (%s is set), which always runs %s: remove it from the job", browsersVar, value, ciVar, ciBrowsers)
		}
		return s.engines, nil
	}
	return nil, fmt.Errorf("%s=%q is not a browser setting; use one of: %s", browsersVar, value, strings.Join(names, ", "))
}

// inCI reports whether a value of the CI variable means CI. "false" and "0" let a developer say no.
func inCI(value string) bool {
	value = strings.TrimSpace(value)
	return value != "" && value != "false" && value != "0"
}

// selectedEngines is enginesFor with the environment of this run.
func selectedEngines() ([]engine, error) {
	return enginesFor(os.Getenv(browsersVar), inCI(os.Getenv(ciVar)))
}

// checkBrowserSetting stops the run before the first test when E2E_BROWSERS is misspelt, or not CI's
// setting in CI, so the mistake is reported once and not by every browser test.
func checkBrowserSetting() error {
	_, err := selectedEngines()
	return err
}

func init() {
	beforeTests = append(beforeTests, checkBrowserSetting)
	afterTests = append(afterTests, browsers.stop)
}

// inEachBrowser runs test once in every browser E2E_BROWSERS selects, each as a subtest named after the
// browser: `go test -tags e2e -run 'TestE2ESplashPage/firefox' ./cmd/server/` runs one of them. Every
// browser test goes through it, because newE2EApp needs the engine it hands out.
func inEachBrowser(t *testing.T, test func(t *testing.T, b engine)) {
	t.Helper()

	engines, err := selectedEngines()
	if err != nil {
		t.Fatal(err) // unreachable through TestMain, which runs checkBrowserSetting first
	}
	for _, b := range engines {
		t.Run(string(b), func(t *testing.T) { test(t, b) })
	}
}

// skipIn skips the test in the listed engines, for a check an engine cannot make. Say why in reason; the
// test still runs in the others.
func skipIn(t *testing.T, b engine, reason string, engines ...engine) {
	t.Helper()

	for _, e := range engines {
		if b == e {
			t.Skipf("skipped in %s: %s", b, reason)
		}
	}
}

// browserPool is Playwright and the browsers started so far. Each engine starts on first use and is then
// shared by every test, which still gets its own browser context (fresh cookies and storage): much
// faster than a browser per test.
type browserPool struct {
	mu      sync.Mutex
	pw      *playwright.Playwright
	pwErr   error
	started map[engine]startedBrowser
}

// startedBrowser is the outcome of starting one engine. A failure is kept, so the tests after the first
// fail at once instead of each waiting for the same timeout.
type startedBrowser struct {
	browser playwright.Browser
	err     error
}

// browsers is the one pool of the test binary. Package-level state is the exception here: tests share
// it through TestMain, which has nothing to pass it down with.
var browsers browserPool

// get returns the running browser for b, starting it if this is its first use.
func (p *browserPool) get(b engine) (playwright.Browser, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if s, ok := p.started[b]; ok {
		if s.err != nil {
			// Playwright's reasons run to a screen; one copy is enough
			return nil, fmt.Errorf("%s did not start: the first test that failed has the reason", b)
		}
		return s.browser, nil
	}
	if p.pw == nil && p.pwErr == nil {
		p.pw, p.pwErr = playwright.Run()
	}
	if p.pwErr != nil {
		return nil, fmt.Errorf("starting playwright (run `make e2e-install` first): %w", p.pwErr)
	}

	browser, err := start(p.pw, b)
	if p.started == nil {
		p.started = map[engine]startedBrowser{}
	}
	p.started[b] = startedBrowser{browser, err}
	return browser, err
}

// stop shuts every started browser down after the last test (see afterTests in testutil_test.go). Blood
// Browser is only disconnected from: whoever started it stops it.
func (p *browserPool) stop() {
	p.mu.Lock()
	defer p.mu.Unlock()

	for _, s := range p.started {
		if s.browser != nil {
			_ = s.browser.Close() // nothing to do about a browser that will not close; the process exits next
		}
	}
	if p.pw != nil {
		_ = p.pw.Stop() // as above
	}
}

// start launches Playwright's build of b, or attaches to Blood Browser. The errors say what to run,
// since a missing browser is the usual reason.
func start(pw *playwright.Playwright, b engine) (playwright.Browser, error) {
	if b == blood {
		return attachToBlood(pw)
	}

	types := map[engine]playwright.BrowserType{chromium: pw.Chromium, firefox: pw.Firefox, webkit: pw.WebKit}
	browser, err := types[b].Launch()
	if err != nil {
		return nil, fmt.Errorf("starting %s (run `make e2e-install` with the same %s first; on Linux, WebKit may also need system packages): %w", b, browsersVar, err)
	}
	return browser, nil
}

// attachToBlood connects to a Blood Browser somebody started with `blood-browser serve --cdp`. It speaks
// the DevTools protocol, so Playwright drives it through its Chromium client.
func attachToBlood(pw *playwright.Playwright) (playwright.Browser, error) {
	endpoint := os.Getenv(bloodURLVar)
	if endpoint == "" {
		endpoint = defaultBloodURL
	}

	options := playwright.BrowserTypeConnectOverCDPOptions{
		// fail in seconds, not Playwright's 30, when nothing is listening
		Timeout: playwright.Float(5000),
	}
	if token := os.Getenv(bloodTokenVar); token != "" {
		options.Headers = map[string]string{"Authorization": "Bearer " + token}
	}

	browser, err := pw.Chromium.ConnectOverCDP(endpoint, options)
	if err != nil {
		return nil, fmt.Errorf("connecting to Blood Browser at %s (start it with `make e2e-blood`; %s names another address, %s its token): %w", endpoint, bloodURLVar, bloodTokenVar, err)
	}
	return browser, nil
}

func TestE2EBrowserSettings(t *testing.T) {
	tests := []struct {
		value string
		ci    bool
		want  string // the engines, joined by spaces; empty for an error
	}{
		{"", false, "chromium firefox"},
		{"chromium", false, "chromium"},
		{"firefox", false, "firefox"},
		{"webkit", false, "webkit"},
		{"chromium+firefox", false, "chromium firefox"},
		{"chromium+firefox+webkit", false, "chromium firefox webkit"},
		{"all", false, "chromium firefox webkit"},
		{"blood", false, "blood"},
		{" firefox\n", false, "firefox"},
		{"Chromium", false, ""},
		{"firefox+chromium", false, ""},
		{"chromium,firefox", false, ""},
		{"blood+chromium", false, ""},
		{"safari", false, ""},

		// CI runs every engine: unset is that, the two names for it pass, and everything else is refused
		{"", true, "chromium firefox webkit"},
		{"  ", true, "chromium firefox webkit"},
		{"chromium+firefox+webkit", true, "chromium firefox webkit"},
		{"all", true, "chromium firefox webkit"},
		{"chromium", true, ""},
		{"firefox", true, ""},
		{"webkit", true, ""},
		{"chromium+firefox", true, ""},
		{"blood", true, ""},
		{"safari", true, ""},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%q ci=%t", tt.value, tt.ci), func(t *testing.T) {
			engines, err := enginesFor(tt.value, tt.ci)
			if tt.want == "" {
				if err == nil {
					t.Fatalf("enginesFor(%q, %t) = %v, want an error", tt.value, tt.ci, engines)
				}
				if !strings.Contains(err.Error(), browsersVar) || !strings.Contains(err.Error(), "chromium+firefox") {
					t.Errorf("the error should name the variable and the settings: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Trim(fmt.Sprint(engines), "[]"); got != tt.want {
				t.Errorf("enginesFor(%q, %t) = %s, want %s", tt.value, tt.ci, got, tt.want)
			}
		})
	}
}

func TestE2EInCI(t *testing.T) {
	tests := []struct {
		value string
		want  bool
	}{
		{"", false},
		{"false", false},
		{"0", false},
		{" ", false},
		{"true", true}, // GitHub Actions, GitLab CI, CircleCI
		{"1", true},
		{"yes", true},
	}
	for _, tt := range tests {
		if got := inCI(tt.value); got != tt.want {
			t.Errorf("inCI(%q) = %t, want %t", tt.value, got, tt.want)
		}
	}
}

// TestE2EBrowserSettingsMatchMakefile: `make e2e-install` maps the same setting names to downloads in a
// shell `case`. A setting added here and not there would run tests in a browser nobody installed.
func TestE2EBrowserSettingsMatchMakefile(t *testing.T) {
	makefile, err := os.ReadFile("Makefile")
	if err != nil {
		t.Fatal(err)
	}
	_, recipe, found := strings.Cut(string(makefile), "\ne2e-install:")
	if !found {
		t.Fatal("the Makefile has no e2e-install target")
	}
	recipe, _, _ = strings.Cut(recipe, "\n\n")

	for _, s := range browserSettings {
		// a case label: the name after whitespace or "|", before "|" or ")"
		labelled := false
		for _, end := range []string{")", "|"} {
			for _, begin := range []string{"\t", " ", "|"} {
				labelled = labelled || strings.Contains(recipe, begin+s.name+end)
			}
		}
		if !labelled {
			t.Errorf("e2e-install in the Makefile has no case for %s=%s", browsersVar, s.name)
		}
	}
}
