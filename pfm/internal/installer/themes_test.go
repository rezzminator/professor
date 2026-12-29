package installer

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/themesync"
	"github.com/rezzminator/professor/pfm/internal/updatecheck"
)

// releaseThemeClient serves a release the way GitHub does.
func releaseThemeClient(t *testing.T, ref string, themes map[string]map[string][]byte, listing string) *http.Client {
	t.Helper()
	raw := releaseThemeURL(ref)
	served := map[string]string{
		"https://api.github.com/repos/o/r/contents/templates/themes?ref=" + ref: listing,
	}
	for theme, files := range themes {
		for file, body := range files {
			served[raw+theme+"/"+file] = string(body)
		}
	}
	return &http.Client{Transport: themeRoundTripFunc(func(request *http.Request) (*http.Response, error) {
		body, ok := served[request.URL.String()]
		status := http.StatusOK
		if !ok {
			status, body = http.StatusNotFound, "not found"
		}
		return &http.Response{
			StatusCode: status, Status: http.StatusText(status), Request: request,
			Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{},
		}, nil
	})}
}

// splitTheme is profile as the theme directory pfm install reads (themesync.SplitProfile), file -> body, and the
// profile document install assembles from it.
func splitTheme(t *testing.T, profile string) (map[string][]byte, []byte) {
	t.Helper()
	files, err := themesync.SplitProfile([]byte(profile))
	if err != nil {
		t.Fatalf("split fixture profile %s: %v", profile, err)
	}
	document, err := themesync.AssembleProfile(func(file string) ([]byte, error) { return files[file], nil })
	if err != nil {
		t.Fatalf("assemble fixture profile %s: %v", profile, err)
	}
	return files, document
}

// writeThemeDir writes profile as the theme directory themes/{name}/ and returns the document install assembles from
// it (splitTheme).
func writeThemeDir(t *testing.T, themes, name, profile string) []byte {
	t.Helper()
	files, document := splitTheme(t, profile)
	for file, body := range files {
		writeFixture(t, filepath.Join(themes, name, filepath.FromSlash(file)), string(body))
	}
	return document
}

// releaseThemeURL is the fixture release's templates/themes/ URL at ref.
func releaseThemeURL(ref string) string {
	return "https://raw.githubusercontent.com/o/r/" + ref + "/templates/themes/"
}

func TestProfileInstallsFromSourceCloneThenFromTheReleaseListing(t *testing.T) {
	t.Parallel()
	const profile = `{"name":"Sonar Gold","base":"dark","overrides":{"claude":"#ffd60a"}}`
	releaseFiles, themeBody := splitTheme(t, profile)

	// 1. the clone holds the theme directory beside its README: discovered, installed, idempotent.
	home := t.TempDir()
	sourceRepo := t.TempDir()
	recordFixtureSourceRepo(t, home, sourceRepo)
	writeThemeDir(t, filepath.Join(sourceRepo, "templates", "themes"), "sonar-gold", profile)
	writeFixture(t, filepath.Join(sourceRepo, "templates", "themes", "README.md"), "not a profile\n")
	target := filepath.Join(home, ".claude", "themes", "sonar-gold.json")
	first, firstOutput, err := themeRun(t, ModeApply, home, sourceRepo)
	if err != nil {
		t.Fatalf("discovered profile install: %v\n%s", err, firstOutput)
	}
	if got := []byte(readFixture(t, target)); !bytes.Equal(got, themeBody) {
		t.Fatalf("installed profile=%q, want %q", got, themeBody)
	}
	if first.Changed == 0 || !strings.Contains(firstOutput, "write theme sonar-gold -> "+target) {
		t.Fatalf("first report=%#v, want a named profile write\n%s", first, firstOutput)
	}
	if strings.Contains(firstOutput, "theme README") {
		t.Fatalf("a file beside the profiles was taken for one:\n%s", firstOutput)
	}
	second, secondOutput, err := themeRun(t, ModeApply, home, sourceRepo)
	if err != nil || second.Changed != 0 || !strings.Contains(secondOutput, "theme sonar-gold unchanged") {
		t.Fatalf("second run err=%v report=%#v, want changed=0 and an unchanged row\n%s", err, second, secondOutput)
	}

	// 2. no templates/themes/ in the clone.
	listing := `[{"name":"README.md","type":"file"},` +
		`{"name":"sonar-gold","type":"dir"},{"name":"linked","type":"symlink"}]`
	client := releaseThemeClient(t, "v1.0.0", map[string]map[string][]byte{"sonar-gold": releaseFiles}, listing)
	releaseHome := t.TempDir()
	releaseURL := releaseThemeURL("v1.0.0")
	_, releaseOutput := mustThemeRun(t, ModeApply, releaseHome, t.TempDir(), releaseThemes(releaseURL, client))
	got := []byte(readFixture(t, filepath.Join(releaseHome, ".claude", "themes", "sonar-gold.json")))
	if !bytes.Equal(got, themeBody) || strings.Contains(releaseOutput, "theme linked") {
		t.Fatalf("release-listing profile=%q, want %q and no symlink taken for a theme\n%s",
			got, themeBody, releaseOutput)
	}

	// 3. the listing is unreachable: the whole theme step names it, never an empty set of profiles.
	broken := releaseThemeClient(t, "v1.0.0", nil, "")
	_, brokenOutput := mustThemeRun(t, ModeApply, t.TempDir(), t.TempDir(), releaseThemes(releaseURL, broken))
	unavailable := "themes NOT installed: load " + themeProfilesRelative + ": local themes unavailable: "
	if !strings.Contains(brokenOutput, unavailable) ||
		!strings.Contains(brokenOutput,
			"; list release profiles: decode https://api.github.com/repos/o/r/contents/templates/themes?ref=v1.0.0") {
		t.Fatalf("an unreadable release listing was silent or vague:\n%s", brokenOutput)
	}

	// 4. the listing holds a single-file profile: refused by name, never skipped unseen.
	flat := releaseThemeClient(t, "v1.0.0", nil, `[{"name":"sonar-gold.json","type":"file"}]`)
	_, flatOutput := mustThemeRun(t, ModeApply, t.TempDir(), t.TempDir(), releaseThemes(releaseURL, flat))
	if !strings.Contains(flatOutput, "sonar-gold.json in "+releaseURL+" is a single-file profile") {
		t.Fatalf("a single-file release profile was not refused by name:\n%s", flatOutput)
	}
}

func TestThemeListingURLAcceptsOnlyARawReleaseThemeURL(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ release, want, refusal string }{
		{
			release: ThemeReleaseURL("1.2.3"),
			want:    "https://api.github.com/repos/" + updatecheck.ProfessorRepo + "/contents/templates/themes?ref=1.2.3",
		},
		{
			release: "https://raw.githubusercontent.com/o/r/release/v2/" + themeProfilesRelative,
			want:    "https://api.github.com/repos/o/r/contents/templates/themes?ref=release%2Fv2",
		},
		{release: "https://example.test/o/r/main/" + themeProfilesRelative + "/", refusal: "is not https://raw.githubusercontent.com/"},
		{release: "https://raw.githubusercontent.com/o/r/main/themes/", refusal: "is not https://raw.githubusercontent.com/"},
		{release: "https://raw.githubusercontent.com/" + themeProfilesRelative + "/", refusal: "is not https://raw.githubusercontent.com/"},
	} {
		got, err := themeListingURL(tc.release)
		if tc.refusal != "" {
			if err == nil || !strings.Contains(err.Error(), tc.refusal) || !strings.Contains(err.Error(), tc.release) {
				t.Errorf("themeListingURL(%s) = %q, %v; want a refusal naming it", tc.release, got, err)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("themeListingURL(%s) = %q, %v; want %q", tc.release, got, err, tc.want)
		}
	}
}

func TestOfflineThemesInstallTheCloneProfilesWithoutAFetch(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	sourceRepo := t.TempDir()
	recordFixtureSourceRepo(t, home, sourceRepo)
	palette := string(writeThemeDir(t, filepath.Join(sourceRepo, "templates", "themes"), "local",
		`{"name":"Local","base":"dark","overrides":{"claude":"#ffd60a"}}`))
	_, output := mustThemeRun(t, ModeApply, home, sourceRepo, func(options *Options) {
		options.ThemesOffline, options.ThemeHTTPClient = true, refusingClient(t)
	})
	if got := readFixture(t, filepath.Join(home, ".claude", "themes", "local.json")); got != palette {
		t.Fatalf("bundled palette = %q, want %q", got, palette)
	}
	wantContains(t, output, "write theme local")
}

func TestThemesDryRunOffline(t *testing.T) {
	for _, offline := range []bool{true, false} {
		t.Run(fmt.Sprint("offline=", offline), func(t *testing.T) {
			home, sourceRepo := t.TempDir(), t.TempDir()
			writeThemeDir(t, filepath.Join(sourceRepo, "templates", "themes"), "local",
				`{"name":"Local","base":"dark","overrides":{"claude":"#ffd60a"}}`)
			var output bytes.Buffer
			installer := &engine{options: Options{
				Mode: ModeDryRun, Home: home, SourceRepo: sourceRepo, Stdout: &output,
				InstallThemes: true, ThemesOffline: offline,
			}, managedRoot: filepath.Join(home, "install")}
			installer.installThemes(context.Background())
			target := filepath.Join(home, ".claude", "themes", "local.json")
			want := "  change  read bundled theme local -> " + target + "\n"
			if output.String() != want || installer.report.Changed != 1 || installer.report.Skipped != 0 {
				t.Fatalf(
					"report = %+v, output = %q; want changed = 1, skipped = 0, output = %q",
					installer.report,
					output.String(),
					want,
				)
			}
		})
	}
}

func TestOfflineThemesWithoutCloneProfilesNameSkip(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	sourceRepo := t.TempDir()
	_, output := mustThemeRun(
		t,
		ModeApply,
		home,
		sourceRepo,
		releaseThemes(releaseThemeURL("v1.0.0"), refusingClient(t)),
		func(options *Options) { options.ThemesOffline = true },
	)
	profiles := filepath.Join(sourceRepo, "templates", "themes")
	wantOutputLines(t, output, []string{
		"  skip    themes NOT installed: load templates/themes: local themes unavailable: list themes in " + profiles +
			": open " + profiles + ": no such file or directory; fetch skipped: PFM_THEMES_OFFLINE=1",
	}, "themes NOT installed")
}

// Each entry that is no theme is refused by name and costs itself alone.
func TestThemeDiscoveryRefusesEachBadEntryByName(t *testing.T) {
	t.Parallel()
	const profile = `{"name":"X","base":"dark","overrides":{"claude":"#ffd60a"}}`
	for _, tc := range []struct {
		name    string
		themes  []string
		files   []string
		symlink string
		want    string
	}{
		{"name leaves the bare-name law", []string{"a:b", "good"}, nil, "", `theme a:b: name must be a bare profile name`},
		{"ledger key collision", []string{"profile:x", "good"}, nil, "", `theme profile:x: name must be a bare profile name`},
		{"symlinked theme", []string{"good"}, nil, "linked", `linked in `},
		{"single-file profile", []string{"good"}, []string{"y.json"}, "", `y.json in `},
		{"nothing to install", nil, []string{"README.md"}, "", `no theme in `},
	} {
		sourceRepo := t.TempDir()
		dir := filepath.Join(sourceRepo, "templates", "themes")
		makeDirs(t, dir)
		for _, theme := range tc.themes {
			writeThemeDir(t, dir, theme, profile)
		}
		for _, file := range tc.files {
			writeFixture(t, filepath.Join(dir, file), profile)
		}
		if tc.symlink != "" {
			writeThemeDir(t, sourceRepo, "elsewhere", profile)
			must(t, os.Symlink(filepath.Join(sourceRepo, "elsewhere"), filepath.Join(dir, tc.symlink)))
		}
		profiles, refused, err := loadThemeProfiles(context.Background(), Options{SourceRepo: sourceRepo})
		if len(tc.themes) == 0 {
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("%s: err=%v, want it to contain %q", tc.name, err, tc.want)
			}
			continue
		}
		if err != nil || strings.Join(profileKeys(profiles), ",") != "good" {
			t.Errorf("%s: profiles=%v err=%v, want the good theme alone", tc.name, profileKeys(profiles), err)
		}
		if len(refused) != 1 || !strings.Contains(refused[0].Error(), tc.want) {
			t.Errorf("%s: refused=%v, want one refusal containing %q", tc.name, refused, tc.want)
		}
	}

	// a theme whose theme.json is not JSON: that theme is a named skip, the install carries on.
	home := t.TempDir()
	sourceRepo := t.TempDir()
	themes := filepath.Join(sourceRepo, "templates", "themes")
	writeThemeDir(t, themes, "x", profile)
	writeFixture(t, filepath.Join(themes, "x", "theme.json"), "not json\n")
	_, output := mustThemeRun(t, ModeApply, home, sourceRepo)
	wantContains(t, output, "theme x read failed", "theme.json: not JSON")
	wantGone(t, filepath.Join(home, ".claude", "themes", "x.json"))
}

// TestThemeUnpublishedAlphaRefusal.
func TestThemeUnpublishedAlphaRefusal(t *testing.T) {
	t.Parallel()
	const alphaURL = "https://raw.githubusercontent.com/example/professor/0.78.0-alpha/templates/themes/"
	const refusal = "release themes for an unpublished -alpha build; run pfm install from the source clone"
	client := refusingClient(t)
	sourceRepo := t.TempDir()
	profiles := filepath.Join(sourceRepo, "templates", "themes")
	for _, tc := range []struct {
		name    string
		options Options
		want    string
	}{
		{"no source repository", Options{ThemeReleaseURL: alphaURL, ThemeHTTPClient: client}, "no source repository: " + refusal},
		{
			"source repository without profiles",
			Options{SourceRepo: sourceRepo, ThemeReleaseURL: alphaURL, ThemeHTTPClient: client},
			"local themes unavailable: list themes in " + profiles + ": open " + profiles + ": no such file or directory; " + refusal,
		},
	} {
		if _, _, err := loadThemeProfiles(context.Background(), tc.options); err == nil || err.Error() != tc.want {
			t.Errorf("%s: loadThemeProfiles() error = %v, want %q", tc.name, err, tc.want)
		}
	}
}

type themeRoundTripFunc func(*http.Request) (*http.Response, error)

func (fn themeRoundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return fn(request)
}

// TestThemePreviewLabelsBundledPaletteAsReadNotFetch is a REGRESSION test.
func TestThemePreviewLabelsBundledPaletteAsReadNotFetch(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	sourceRepo := t.TempDir()
	writeThemeDir(t, filepath.Join(sourceRepo, "templates", "themes"), "sonar-gold",
		`{"name":"Sonar Gold","overrides":{"claude":"#ffd60a"}}`)
	_, output := mustThemeRun(t, ModeDryRun, home, sourceRepo)
	target := filepath.Join(home, ".claude", "themes", "sonar-gold.json")
	want := "read bundled theme sonar-gold -> " + target
	wantOutputLines(t, output, []string{"  change  " + want}, "theme sonar-gold")
}

// TestFetchThemeWritesAnHTTPOutRecordForConstructedAndInjectedClients pins the installer's http.out door (spec §
// Middleware).
func TestFetchThemeWritesAnHTTPOutRecordForConstructedAndInjectedClients(t *testing.T) {
	_, recorder := obs.Test(t)
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		if _, err := io.WriteString(response, `{"name":"Sonar Gold"}`); err != nil {
			t.Errorf("write theme: %v", err)
		}
	}))
	defer server.Close()
	for _, client := range []*http.Client{nil, server.Client()} {
		content, err := fetchTheme(
			context.Background(), client, server.URL+"/themes/sonar-gold/theme.json?token=THEMESECRET",
		)
		if err != nil || string(content) != `{"name":"Sonar Gold"}` {
			t.Fatalf("fetchTheme = %q, %v", content, err)
		}
	}
	records := recorder.Records()
	if len(records) != 2 {
		t.Fatalf("records = %d, want one http.out record per fetch: %s", len(records), recorder.Raw())
	}
	for _, record := range records {
		for key, want := range map[string]any{
			obs.FieldComp: "http.out", "op": "request", "method": http.MethodGet, "path": "/themes/sonar-gold/theme.json",
			"status": float64(http.StatusOK), "bytes": float64(len(`{"name":"Sonar Gold"}`)),
		} {
			if got, _ := record.Field(key); got != want {
				t.Fatalf("http.out record %s = %v, want %v: %v", key, got, want, record.Fields)
			}
		}
	}
	if strings.Contains(recorder.Raw(), "THEMESECRET") {
		t.Fatalf("the query string reached the activity log: %s", recorder.Raw())
	}
}

// TestThemeEditedAfterInstallIsLeftInPlace.
func TestThemeEditedAfterInstallIsLeftInPlace(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	sourceRepo := t.TempDir()
	recordFixtureSourceRepo(t, home, sourceRepo)
	themes := filepath.Join(sourceRepo, "templates", "themes")
	target := filepath.Join(home, ".claude", "themes", "gold.json")
	first := `{"name":"Gold","base":"dark","overrides":{"claude":"#ffd60a"}}`
	edited := `{"name":"Gold","base":"dark","overrides":{"claude":"#7aa2f7"}}`
	second := `{"name":"Gold","base":"dark","overrides":{"claude":"#ffcc00"}}`
	writeThemeDir(t, themes, "gold", first)
	mustThemeRun(t, ModeApply, home, sourceRepo)
	writeFixture(t, target, edited)
	writeThemeDir(t, themes, "gold", second)

	_, output := mustThemeRun(t, ModeApply, home, sourceRepo)
	if got := readFixture(t, target); got != edited {
		t.Fatalf("edited theme rewritten to %q, want it left at %q\n%s", got, edited, output)
	}
	if !strings.Contains(output, "theme gold locally modified; left in place at "+target) {
		t.Fatalf("locally modified row missing:\n%s", output)
	}
}
