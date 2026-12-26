package installer

// Fixtures of the VS Code, theme, prompt and price tests; harness_test.go has the shared install host.

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// vscodeHost is an install host that is also a managed VS Code law home.
func vscodeHost(t *testing.T) *installHost {
	t.Helper()
	host := newInstallHost(t)
	host.Home = vscodeLawHome(t)
	return host
}

// vscodeOn is a Linux --vscode install over the given settings files.
func vscodeOn(settings ...string) func(*Options) {
	return func(options *Options) {
		options.VSCode, options.vscodePlatform, options.vscodeSettingsPaths = true, "linux", settings
	}
}

// noOptIn drops --vscode: only the ownership ledger keeps a settings file managed.
func noOptIn(options *Options) { options.VSCode = false }

// envEngine is a VS Code step engine over one settings file holding initial ("" writes none),
// with a primary Claude config directory.
func envEngine(t *testing.T, initial string, optIn bool) (*engine, string) {
	t.Helper()
	home := t.TempDir()
	settings := home + "/settings.json"
	if initial != "" {
		writeFixture(t, settings, initial)
	}
	inst := newVSCodeExtensionEngine(t, home, nil, optIn)
	inst.options.PrimaryConfigDir = home + "/primary"
	inst.options.vscodeSettingsPaths = []string{settings}
	return inst, settings
}

// wantContains fails for every fragment text lacks.
func wantContains(t *testing.T, text string, fragments ...string) {
	t.Helper()
	for _, fragment := range fragments {
		if !strings.Contains(text, fragment) {
			t.Errorf("missing %q in:\n%s", fragment, text)
		}
	}
}

// wantLacks fails for every fragment text holds.
func wantLacks(t *testing.T, text string, fragments ...string) {
	t.Helper()
	for _, fragment := range fragments {
		if strings.Contains(text, fragment) {
			t.Errorf("unwanted %q in:\n%s", fragment, text)
		}
	}
}

// themeRun is one themes-enabled install of repo into home; output is what it printed.
func themeRun(t *testing.T, mode Mode, home, repo string, mutate ...func(*Options)) (Report, string, error) {
	t.Helper()
	var output bytes.Buffer
	options := Options{
		MCPConfigPath: testConfigPath(t), Mode: mode, Home: home, SourceRepo: repo, Stdout: &output,
		Runner: &fakeRunner{nameSyncIdle: true}, CodexHomes: []string{}, InstallThemes: true,
	}
	for _, change := range mutate {
		change(&options)
	}
	report, err := Run(context.Background(), options)
	return report, output.String(), err
}

func mustThemeRun(t *testing.T, mode Mode, home, repo string, mutate ...func(*Options)) (Report, string) {
	t.Helper()
	report, output, err := themeRun(t, mode, home, repo, mutate...)
	if err != nil {
		t.Fatalf("theme install (mode %v): %v\n%s", mode, err, output)
	}
	return report, output
}

// releaseThemes points an install at a release URL read through client.
func releaseThemes(url string, client *http.Client) func(*Options) {
	return func(options *Options) { options.ThemeReleaseURL, options.ThemeHTTPClient = url, client }
}

// refusingClient fails the test on any fetch.
func refusingClient(t *testing.T) *http.Client {
	t.Helper()
	return &http.Client{Transport: themeRoundTripFunc(func(request *http.Request) (*http.Response, error) {
		t.Errorf("unwanted fetch of %s", request.URL)
		return nil, fmt.Errorf("fixture transport refuses %s", request.URL)
	})}
}
