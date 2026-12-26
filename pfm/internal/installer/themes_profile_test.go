package installer

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/themesync"
)

// pinnedProfile carries per-surface pins beside the palette.
const pinnedProfile = `{
  "name": "Pinned Night",
  "base": "dark",
  "overrides": {"claude": "#ff5fa2", "promptBorder": "#ff8fc0"},
  "surfaces": {"vscode": {"colors": {"terminal.background": "#101820"}}}
}
`

// plainProfile pins no surface: its assembled document reaches Claude whole.
const plainProfile = `{"name": "Plain Lagoon", "base": "dark", "overrides": {"claude": "#40e0d0"}}`

// profileHost is a temp home beside a source clone whose templates/themes/ holds the theme directories it is seeded
// with, and the document install assembles from each (name -> document).
type profileHost struct {
	t          *testing.T
	home, repo string
	documents  map[string]string
}

func newProfileHost(t *testing.T) *profileHost {
	t.Helper()
	host := &profileHost{t: t, home: t.TempDir(), repo: t.TempDir()}
	recordFixtureSourceRepo(t, host.home, host.repo)
	return host
}

// seed rewrites the clone: templates/themes/ holds exactly these themes (name -> profile, written as its directory),
// so discovery finds them and nothing else.
func (host *profileHost) seed(profiles map[string]string) {
	host.t.Helper()
	dir := filepath.Join(host.repo, "templates", "themes")
	if err := os.RemoveAll(dir); err != nil {
		host.t.Fatal(err)
	}
	host.documents = map[string]string{}
	for name, profile := range profiles {
		host.documents[name] = string(writeThemeDir(host.t, dir, name, profile))
	}
}

// document is the profile document install assembles from the seeded theme name.
func (host *profileHost) document(name string) string {
	host.t.Helper()
	document, seeded := host.documents[name]
	if !seeded {
		host.t.Fatalf("theme %s was never seeded", name)
	}
	return document
}

func (host *profileHost) run(mode Mode) (Report, string) {
	host.t.Helper()
	return mustThemeRun(host.t, mode, host.home, host.repo)
}

// installedHost is a host whose clone ships plain-lagoon and already installed it.
func installedHost(t *testing.T) *profileHost {
	t.Helper()
	host := newProfileHost(t)
	host.seed(map[string]string{"plain-lagoon": plainProfile})
	host.run(ModeApply)
	return host
}

func (host *profileHost) copyOf(name string) string { return themesync.ProfilePath(host.home, name) }

// wantText holds a file (or its absent marker) to an exact text.
func (host *profileHost) wantText(path, want string) {
	host.t.Helper()
	if got := contents(host.t, path); got != want {
		host.t.Fatalf("%s = %q, want %q", path, got, want)
	}
}

// wantRecord holds the ledger entry key to the file at path.
func (host *profileHost) wantRecord(key, path string) {
	host.t.Helper()
	if record, owned := host.ledger()[key]; !owned || record.Path != path {
		host.t.Errorf("ledger[%s] = %+v (owned %v), want %s", key, record, owned, path)
	}
}

func (host *profileHost) claudeFile(name string) string {
	return filepath.Join(host.home, ".claude", "themes", name+".json")
}

func (host *profileHost) ledgerPath() string {
	return filepath.Join(managedRootForHome(host.home), themeOwnershipName)
}

func (host *profileHost) ledger() map[string]themeOwnershipRecord {
	host.t.Helper()
	records, err := readThemeOwnership(host.ledgerPath())
	if err != nil {
		host.t.Fatalf("read ownership ledger: %v", err)
	}
	return records
}

// own plants a file install wrote earlier: the bytes on disk and its ledger record.
func (host *profileHost) own(key, path, body string) {
	host.t.Helper()
	writeFixture(host.t, path, body)
	records := host.ledger()
	records[key] = themeOwnershipRecord{Path: path, SHA256: contentSHA256([]byte(body))}
	if err := writeThemeOwnership(host.ledgerPath(), records); err != nil {
		host.t.Fatalf("seed ownership ledger: %v", err)
	}
}

// contents is a file's text, or a marker when it is not there, so a missing file fails the assertion that compares
// it instead of ending the test.
func contents(t *testing.T, path string) string {
	t.Helper()
	if absent(t, path) {
		return "<absent: " + path + ">"
	}
	return readFixture(t, path)
}

func absent(t *testing.T, path string) bool {
	t.Helper()
	_, err := os.Lstat(path)
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("inspect %s: %v", path, err)
	}
	return err != nil
}

func profileKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func TestProfileWithSurfacesReachesClaudeAsThePaletteAloneAndKeepsTheWholeCopy(t *testing.T) {
	t.Parallel()
	host := newProfileHost(t)
	host.seed(map[string]string{"pinned-night": pinnedProfile})

	_, output := host.run(ModeApply)

	var claude map[string]json.RawMessage
	if err := json.Unmarshal([]byte(contents(t, host.claudeFile("pinned-night"))), &claude); err != nil {
		t.Fatalf("Claude theme file is not JSON: %v", err)
	}
	if got := profileKeys(claude); strings.Join(got, ",") != "base,name,overrides" {
		t.Fatalf("Claude theme file keys = %v, want only name, base and overrides\n%s", got, output)
	}
	if string(claude["name"]) != `"Pinned Night"` ||
		!strings.Contains(string(claude["overrides"]), `"promptBorder": "#ff8fc0"`) {
		t.Fatalf("Claude theme file lost palette content: %s", claude)
	}
	copyPath := themesync.ProfilePath(host.home, "pinned-night")
	host.wantText(copyPath, host.document("pinned-night"))
	ledger := host.ledger()
	for key, path := range map[string]string{"pinned-night": host.claudeFile("pinned-night"), "profile:pinned-night": copyPath} {
		if record, owned := ledger[key]; !owned || record.Path != path ||
			record.SHA256 != contentSHA256([]byte(contents(t, path))) {
			t.Errorf("ledger[%s] = %+v (owned %v), want %s with its digest", key, record, owned, path)
		}
	}
	_, second := host.run(ModeApply)
	if !strings.Contains(second, "theme pinned-night unchanged at "+host.claudeFile("pinned-night")) {
		t.Fatalf("second run did not report the profile unchanged:\n%s", second)
	}
}

func TestProfileWithoutSurfacesReachesClaudeAsItsWholeDocument(t *testing.T) {
	t.Parallel()
	host := newProfileHost(t)
	host.seed(map[string]string{"plain-lagoon": plainProfile})
	want := "{\n  \"name\": \"Plain Lagoon\",\n  \"base\": \"dark\",\n  \"overrides\": {\n    \"claude\": \"#40e0d0\"\n  }\n}\n"

	host.run(ModeApply)

	host.wantText(host.claudeFile("plain-lagoon"), want)
	host.wantText(host.copyOf("plain-lagoon"), want)
}

func TestThemeWithAnUnknownKeyIsSkippedByNameAndTheRestInstalls(t *testing.T) {
	t.Parallel()
	host := newProfileHost(t)
	host.seed(map[string]string{
		"sloppy": `{"name":"Sloppy","base":"dark","overrides":{"claude":"#ffffff"}}`, "plain-lagoon": plainProfile,
	})
	sloppy := filepath.Join(host.repo, "templates", "themes", "sloppy")
	writeFixture(t, filepath.Join(sloppy, "theme.json"),
		"{\n  \"base\": \"dark\",\n  \"extra\": 1,\n  \"name\": \"Sloppy\"\n}\n")

	_, output := host.run(ModeApply)

	if !strings.Contains(output, "skip    theme sloppy read failed: theme "+sloppy+": theme.json:") ||
		!strings.Contains(output, `unknown field "extra"`) {
		t.Fatalf("a profile with an unknown key was not skipped by name:\n%s", output)
	}
	wantGone(t, host.claudeFile("sloppy"), themesync.ProfilePath(host.home, "sloppy"))
	if _, owned := host.ledger()["sloppy"]; owned {
		t.Errorf("rejected profile was recorded in the ledger")
	}
	host.wantText(host.claudeFile("plain-lagoon"), host.document("plain-lagoon"))
}

func TestStaleOwnedThemeIsRetiredAndAnEditedOneStaysReported(t *testing.T) {
	t.Parallel()
	host := installedHost(t)
	host.own("gone", host.claudeFile("gone"), "gone palette\n")
	host.own("profile:gone", host.copyOf("gone"), "gone profile\n")
	host.own("edited", host.claudeFile("edited"), "edited palette\n")
	host.own("profile:edited", host.copyOf("edited"), "edited profile\n")
	host.own("vanished", host.claudeFile("vanished"), "vanished palette\n")
	must(t, os.Remove(host.claudeFile("vanished")))
	writeFixture(t, host.claudeFile("edited"), "the user's own edit\n")

	_, preview := host.run(ModeDryRun)
	if absent(t, host.claudeFile("gone")) || !strings.Contains(preview, "retire theme gone "+host.claudeFile("gone")) {
		t.Fatalf("a dry run must preview the retirement and remove nothing:\n%s", preview)
	}

	report, output := host.run(ModeApply)

	wantGone(t, host.claudeFile("gone"), host.copyOf("gone"), host.copyOf("edited"))
	if !strings.Contains(output, "change  retire theme gone "+host.claudeFile("gone")) ||
		!strings.Contains(output, "change  retire theme gone profile copy "+host.copyOf("gone")) || report.Changed < 4 {
		t.Fatalf("retirement was not reported as changes (changed=%d):\n%s", report.Changed, output)
	}
	host.wantText(host.claudeFile("edited"), "the user's own edit\n")
	if !strings.Contains(output, "skip    theme edited no longer shipped and locally modified; left in place"+
		" and retained recovery ownership at "+host.claudeFile("edited")) {
		t.Fatalf("an edited retired theme was not reported as a skip naming it:\n%s", output)
	}
	host.wantText(host.claudeFile("plain-lagoon"), host.document("plain-lagoon"))
	want := []string{"edited", "plain-lagoon", "profile:plain-lagoon"}
	if got := profileKeys(host.ledger()); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("ledger keys = %v, want %v (a missing file just drops its record)", got, want)
	}
}

func TestRetiringAThemeAnAccountStillSelectsKeepsItAndNamesTheAccount(t *testing.T) {
	t.Parallel()
	host := installedHost(t)
	host.own("chosen", host.claudeFile("chosen"), "chosen palette\n")
	host.own("profile:chosen", host.copyOf("chosen"), "chosen profile\n")
	host.own("unchosen", host.claudeFile("unchosen"), "unchosen palette\n")
	settings := filepath.Join(host.home, ".cc", "1", "settings.json")
	writeFixture(t, filepath.Join(host.home, ".claude", "settings.json"), `{"theme":"dark"}`+"\n")
	writeFixture(t, settings, `{"theme":"custom:chosen"}`+"\n")
	settings, err := filepath.EvalSymlinks(settings)
	must(t, err)
	want := "skip    theme chosen is no longer shipped but " + settings + " still selects custom:chosen;" +
		" left in place: select another theme with `pfm theme use`, then install again to retire it"

	_, preview := host.run(ModeDryRun)
	retiring := []string{"  " + want, "  " + strings.Replace(want, "theme chosen", "theme chosen profile copy", 1)}
	wantOutputLines(t, preview, retiring, "theme chosen is", "theme chosen profile", "retire theme chosen")

	_, output := host.run(ModeApply)

	wantPresent(t, host.claudeFile("chosen"), host.copyOf("chosen"))
	wantOutputLines(t, output, retiring, "theme chosen is", "theme chosen profile", "retire theme chosen")
	wantGone(t, host.claudeFile("unchosen"))
	ledger := host.ledger()
	for _, key := range []string{"chosen", "profile:chosen"} {
		if _, owned := ledger[key]; !owned {
			t.Errorf("ledger dropped %s while its file stays", key)
		}
	}
}

func TestRetireKeepsTheThemeWhenAnAccountCannotBeRead(t *testing.T) {
	t.Parallel()
	host := installedHost(t)
	host.own("stale", host.claudeFile("stale"), "stale palette\n")
	if err := os.MkdirAll(filepath.Join(host.home, ".cc", "9", "settings.json"), 0o700); err != nil {
		t.Fatal(err) // a settings.json that is a directory: no read of it can succeed
	}

	_, output := host.run(ModeApply)

	wantPresent(t, host.claudeFile("stale"))
	unreadable, err := filepath.EvalSymlinks(filepath.Join(host.home, ".cc", "9", "settings.json"))
	must(t, err)
	wantOutputLines(t, output, []string{
		"  skip    theme stale retire check failed, left in place: themesync: read " + unreadable +
			": read " + unreadable + ": is a directory",
	}, "theme stale")
}

func TestByteIdenticalUnownedThemeIsAdoptedAndADifferingOneIsKept(t *testing.T) {
	t.Parallel()
	host := newProfileHost(t)
	host.seed(map[string]string{
		"plain-lagoon": plainProfile, "pinned-night": pinnedProfile, "stranger": plainProfile,
		"older-night": pinnedProfile, "tweaked": plainProfile,
	})
	pinned := []byte(host.document("pinned-night"))
	profile, err := themesync.ParseProfile(pinned)
	must(t, err)
	palette, err := profile.ClaudeFile(pinned)
	must(t, err)
	writeFixture(t, host.claudeFile("plain-lagoon"), host.document("plain-lagoon"))
	writeFixture(t, host.claudeFile("pinned-night"), string(palette))
	writeFixture(t, host.claudeFile("stranger"), "somebody else's theme\n")
	// A stale copy: every key it holds matches the shipped profile, which has since gained a key and an override; a
	// tweaked copy changed one value.
	writeFixture(t, host.claudeFile("older-night"), `{"base": "dark", "overrides": {"claude": "#ff5fa2"}}`)
	tweaked := `{"name": "Plain Lagoon", "base": "dark", "overrides": {"claude": "#000000"}}`
	writeFixture(t, host.claudeFile("tweaked"), tweaked)

	report, output := host.run(ModeApply)

	olderPalette := func() string {
		olderDoc := []byte(host.document("older-night"))
		olderProfile, err := themesync.ParseProfile(olderDoc)
		must(t, err)
		out, err := olderProfile.ClaudeFile(olderDoc)
		must(t, err)
		return string(out)
	}()
	wantOutputLines(t, output, []string{
		"  change  write theme older-night -> " + host.claudeFile("older-night") +
			" (adopted a stale copy: every key it held matches the shipped profile)",
		"  skip    theme tweaked already exists but is not installer-owned; left in place at " + host.claudeFile(
			"tweaked",
		),
	}, host.claudeFile("older-night"), host.claudeFile("tweaked"))
	if got := readFixture(t, host.claudeFile("older-night")); got != olderPalette {
		t.Errorf("stale copy not rewritten to the shipped palette:\n%s\nwant\n%s", got, olderPalette)
	}
	host.wantRecord("older-night", host.claudeFile("older-night"))
	if got := readFixture(t, host.claudeFile("tweaked")); got != tweaked {
		t.Errorf("a tweaked unowned copy was overwritten: %q", got)
	}

	for _, name := range []string{"plain-lagoon", "pinned-night"} {
		if !strings.Contains(output, "ok      theme "+name+" adopted: "+host.claudeFile(name)) {
			t.Errorf("identical unowned %s was not adopted:\n%s", name, output)
		}
		host.wantRecord(name, host.claudeFile(name))
		if absent(t, themesync.ProfilePath(host.home, name)) {
			t.Errorf("adopting %s did not write its profile copy", name)
		}
	}
	host.wantText(host.claudeFile("stranger"), "somebody else's theme\n")
	if !strings.Contains(output, "skip    theme stranger already exists but is not installer-owned; left in place at "+
		host.claudeFile("stranger")) {
		t.Fatalf("a differing unowned file was not skipped by name:\n%s", output)
	}
	if _, owned := host.ledger()["stranger"]; owned || report.Skipped == 0 {
		t.Fatalf("differing unowned file entered the ledger (owned %v) or no skip counted: %+v", owned, report)
	}
	if _, second := host.run(ModeApply); !strings.Contains(second, "theme plain-lagoon unchanged at") {
		t.Fatalf("an adopted theme is not unchanged on the next run:\n%s", second)
	}
}

func TestPreviewNamesAnUnownedProfileCopyTheApplySkipsOver(t *testing.T) {
	t.Parallel()
	host := newProfileHost(t)
	host.seed(map[string]string{"plain-lagoon": plainProfile})
	copyPath := host.copyOf("plain-lagoon")
	writeFixture(t, copyPath, "somebody else's profile\n")

	_, preview := host.run(ModeDryRun)

	if !strings.Contains(preview, "ok      theme plain-lagoon profile copy exists at "+copyPath+
		" and is not installer-owned; apply adopts it only when byte-identical to the install or a stale copy of the shipped profile, else skips the theme") {
		t.Fatalf("the preview did not name the unowned profile copy the apply will skip over:\n%s", preview)
	}
	_, output := host.run(ModeApply)
	if !strings.Contains(output, "skip    theme plain-lagoon profile copy already exists but is not installer-owned;"+
		" left in place at "+copyPath) {
		t.Fatalf("the apply did not skip the theme its preview warned about:\n%s", output)
	}
	host.wantText(copyPath, "somebody else's profile\n")
}

func TestPreviewSkipsAThemeWhoseOwnedProfileCopyWasEdited(t *testing.T) {
	t.Parallel()
	host := installedHost(t)
	copyPath := host.copyOf("plain-lagoon")
	writeFixture(t, copyPath, "the user's own edit\n")
	want := "skip    theme plain-lagoon profile copy locally modified; left in place at " + copyPath

	_, preview := host.run(ModeDryRun)
	_, output := host.run(ModeApply)

	wantOutputLines(t, preview, []string{"  " + want}, "plain-lagoon profile copy")
	wantOutputLines(t, output, []string{"  " + want}, "plain-lagoon profile copy")
}

func TestUninstallRemovesTheProfileCopiesAndTheirDirectory(t *testing.T) {
	t.Parallel()
	host := newProfileHost(t)
	host.seed(map[string]string{"pinned-night": pinnedProfile, "plain-lagoon": plainProfile})
	host.run(ModeApply)
	writeFixture(t, host.copyOf("plain-lagoon"), "the user's edit of the copy\n")

	_, output := host.run(ModeUninstall)

	wantGone(t, host.copyOf("pinned-night"), host.claudeFile("pinned-night"))
	host.wantText(host.copyOf("plain-lagoon"), "the user's edit of the copy\n")
	wantOutputLines(t, output, []string{
		"  skip    theme plain-lagoon profile copy locally modified; left in place and retained recovery ownership at " +
			host.copyOf(
				"plain-lagoon",
			),
	}, "plain-lagoon profile copy")
}

// The real clone, read the way pfm install reads it.
func TestSourceCloneInstallsEveryThemeInTemplatesThemes(t *testing.T) {
	t.Parallel()
	_, testFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("resolve test file")
	}
	repoRoot := filepath.Clean(filepath.Join(filepath.Dir(testFile), "..", "..", ".."))
	themes := filepath.Join(repoRoot, filepath.FromSlash(themeProfilesRelative))
	entries, err := os.ReadDir(themes)
	must(t, err)
	var want []string
	for _, entry := range entries {
		if entry.IsDir() {
			want = append(want, entry.Name())
		}
	}
	if len(want) == 0 {
		t.Fatalf("no theme directory in %s: the enumeration found nothing to check", themes)
	}
	profiles, _, err := loadThemeProfiles(context.Background(), Options{SourceRepo: repoRoot})
	if err != nil {
		t.Fatalf("load the clone's themes: %v", err)
	}
	if got := profileKeys(profiles); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("discovered themes = %v, want every directory in %s: %v", got, themeProfilesRelative, want)
	}
	home := t.TempDir()
	var output bytes.Buffer
	installer := &engine{
		options: Options{
			Mode: ModeApply, Home: home, SourceRepo: repoRoot, Stdout: &output, InstallThemes: true,
		},
		apply: true, managedRoot: managedRootForHome(home),
	}
	installer.installThemes(context.Background())
	for _, name := range want {
		source := profiles[name]
		if source.local != filepath.Join(themes, name) || source.raw != "" {
			t.Errorf("%s = %+v, want a theme read from the clone's %s/", name, source, name)
			continue
		}
		body, err := themesync.ReadProfileDir(source.local)
		if err != nil {
			t.Errorf("%s does not assemble: %v", name, err)
			continue
		}
		profile, err := themesync.ParseProfile(body)
		if err != nil {
			t.Errorf("%s does not parse as a profile: %v", name, err)
			continue
		}
		palette, err := profile.ClaudeFile(body)
		if err != nil {
			t.Errorf("%s palette: %v", name, err)
			continue
		}
		if got := contents(t, filepath.Join(home, ".claude", "themes", name+".json")); got != string(palette) {
			t.Errorf("%s: installed Claude theme is not the profile's palette\n%s", name, output.String())
		}
		if got := contents(t, themesync.ProfilePath(home, name)); got != string(body) {
			t.Errorf("%s: installed profile copy differs from the assembled theme", name)
		}
	}
}

// legacyPalette is the Claude file a removed source-fetched theme left behind.
const legacyPalette = `{"name":"Legacy","base":"dark","overrides":{"claude":"#7aa2f7"}}` + "\n"

// TestARecordedThemeNoProfileShipsIsRetiredByAProfilesOnlyClone.
func TestARecordedThemeNoProfileShipsIsRetiredByAProfilesOnlyClone(t *testing.T) {
	t.Parallel()
	host := newProfileHost(t)
	host.seed(map[string]string{"plain-lagoon": plainProfile})
	writeFixture(t, filepath.Join(host.repo, "templates", "themes", "README.md"), "# Themes\n")
	host.own("legacy-fetched", host.claudeFile("legacy-fetched"), legacyPalette)

	_, output := host.run(ModeApply)

	if !absent(t, host.claudeFile("legacy-fetched")) ||
		!strings.Contains(output, "change  retire theme legacy-fetched "+host.claudeFile("legacy-fetched")) {
		t.Fatalf("a recorded, unmodified theme no profile ships was not retired:\n%s", output)
	}
	if _, owned := host.ledger()["legacy-fetched"]; owned {
		t.Fatalf("the retired theme's ledger record stayed: %v", profileKeys(host.ledger()))
	}
	host.wantText(host.claudeFile("plain-lagoon"), host.document("plain-lagoon"))
}
