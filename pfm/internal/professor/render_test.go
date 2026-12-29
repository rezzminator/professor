package professor

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// renderFixtureText is the one template carrying every render rule: a token the
// manifests supply ({PROJECT_NAME}), one they leave unsupplied ({PROJECT_MOTTO}),
// a runtime metavariable ({SHA}) and a lowercase pattern one ({project}).
const renderFixtureText = "# {PROJECT_NAME} contract\ntagline: {PROJECT_MOTTO}\nsha: {SHA}\ngeneric: {project}\n"

const acmeAnswers = `{"PROJECT_NAME":"Acme"}`

// renderFixtureLocal is where the fixture's token-carrying template deploys.
const renderFixtureLocal = ".claude/settings.json"

type renderFixture struct{ source, target string }

func newRenderFixtureStore(t *testing.T) string {
	t.Helper()
	root := newScaffoldFixtureStore(t)
	writeFile(t, filepath.Join(root, "templates", "project", "settings.json"), renderFixtureText)
	writeFile(t, filepath.Join(root, "docs", "PLACEHOLDERS.md"),
		"# Placeholders\n\nInstall-time tokens: {PROJECT_NAME}, {PROJECT_MOTTO}.\n\n"+
			"## Runtime metavariables\n\nFilled at runtime: {SHA}.\n")
	return root
}

// scaffoldFixture deploys source into target (a fresh directory when empty) and writes
// the answers manifest, none when answers is "".
func scaffoldFixture(t *testing.T, source, target, answers string) renderFixture {
	t.Helper()
	if target == "" {
		target = t.TempDir()
	}
	if _, err := Scaffold(source, target, false, io.Discard); err != nil {
		t.Fatalf("Scaffold() err = %v", err)
	}
	fixture := renderFixture{source, target}
	if answers != "" {
		fixture.answer(t, answers)
	}
	return fixture
}

func newRender(t *testing.T, answers string) renderFixture {
	t.Helper()
	return scaffoldFixture(t, newRenderFixtureStore(t), "", answers)
}

func (f renderFixture) answer(t *testing.T, tokensJSON string) {
	t.Helper()
	writeFile(t, f.manifest(), `{"tokens":`+tokensJSON+`}`)
}

func (f renderFixture) manifest() string {
	return filepath.Join(f.target, ".professor", "manifest.json")
}

func (f renderFixture) local() string {
	return filepath.Join(f.target, filepath.FromSlash(renderFixtureLocal))
}

func (f renderFixture) template(name string) string {
	return filepath.Join(f.source, "templates", "project", name)
}

func (f renderFixture) render() (rendered, left int, stdout string, err error) {
	var out bytes.Buffer
	rendered, left, err = RenderScaffold(f.source, f.target, &out)
	return rendered, left, out.String(), err
}

// mustRender renders, failing on an error or on other counts.
func (f renderFixture) mustRender(t *testing.T, wantRendered, wantLeft int) string {
	t.Helper()
	rendered, left, stdout, err := f.render()
	if err != nil || rendered != wantRendered || left != wantLeft {
		t.Fatalf("RenderScaffold() = (%d, %d) err=%v, want (%d, %d): stdout=%q",
			rendered, left, err, wantRendered, wantLeft, stdout)
	}
	return stdout
}

// pinAgain pins local from the fixture local's own pin.
func (f renderFixture) pinAgain(t *testing.T, local, from string) {
	t.Helper()
	baseline, err := Load(f.target)
	if err != nil {
		t.Fatal(err)
	}
	baseline.Files[local] = baseline.Files[from]
	if err := Save(f.target, baseline); err != nil {
		t.Fatal(err)
	}
}

// assertUnchanged verifies an error path wrote nothing to the scaffolded local.
func (f renderFixture) assertUnchanged(t *testing.T) {
	t.Helper()
	if got := readFile(t, f.local()); got != renderFixtureText {
		t.Fatalf("%s changed on an error path: got %q, want %q", renderFixtureLocal, got, renderFixtureText)
	}
}

func wantIn(t *testing.T, got string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(got, want) {
			t.Fatalf("output = %q, want it to contain %q", got, want)
		}
	}
}

// A fresh scaffold renders PROJECT_NAME once and reports the unsupplied
// PROJECT_MOTTO as LEFT, {SHA} and {project} untouched; a second run skips the
// now-changed file byte-identically.
func TestRenderScaffoldRendersOnceAndReportsLeftovers(t *testing.T) {
	f := newRender(t, acmeAnswers)
	stdout := f.mustRender(t, 1, 1)
	wantIn(t, stdout, "RENDERED .claude/settings.json (1 substitutions)", "LEFT .claude/settings.json: {PROJECT_MOTTO}")
	if strings.Contains(stdout, "{SHA}") {
		t.Fatalf("runtime metavariable {SHA} reported: %q", stdout)
	}
	want := "# Acme contract\ntagline: {PROJECT_MOTTO}\nsha: {SHA}\ngeneric: {project}\n"
	if got := readFile(t, f.local()); got != want {
		t.Fatalf("rendered %s = %q, want %q", renderFixtureLocal, got, want)
	}
	stdout = f.mustRender(t, 0, 1)
	wantIn(t, stdout, "SKIP .claude/settings.json: changed since scaffold")
	if strings.Contains(stdout, "RENDERED") {
		t.Fatalf("second run printed a RENDERED line: %q", stdout)
	}
	if got := readFile(t, f.local()); got != want {
		t.Fatalf("second run changed the file: %q, want %q", got, want)
	}
}

// TestRenderScaffoldLeavesShellExpansionsAlone pins that a {TOKEN} led by $ is
// a shell parameter expansion: never substituted, never counted, never LEFT,
// while the bare {TOKEN} beside it renders and reports as before.
func TestRenderScaffoldLeavesShellExpansionsAlone(t *testing.T) {
	for _, tc := range []struct {
		name, template, answers string
		wantFile, wantStdout    string
		wantRendered, wantLeft  int
	}{
		{
			name:     "answered token beside an expansion",
			template: "root=${PROJECT_NAME} name={PROJECT_NAME}\n",
			answers:  `{"PROJECT_NAME":"Acme"}`,
			wantFile: "root=${PROJECT_NAME} name=Acme\n", wantRendered: 1,
			wantStdout: "RENDERED .claude/settings.json (1 substitutions)\n",
		},
		{
			name:     "unanswered expansion alone is no leftover",
			template: "root=${PROJECT_NAME}\n",
			answers:  `{"PROJECT_MOTTO":"Go"}`,
			wantFile: "root=${PROJECT_NAME}\n",
		},
		{
			name:     "unanswered bare token beside an expansion is the only leftover",
			template: "root=${PROJECT_NAME} name={PROJECT_NAME}\n",
			answers:  `{"PROJECT_MOTTO":"Go"}`,
			wantFile: "root=${PROJECT_NAME} name={PROJECT_NAME}\n", wantLeft: 1,
			wantStdout: "LEFT .claude/settings.json: {PROJECT_NAME}\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := newRenderFixtureStore(t)
			writeFile(t, filepath.Join(source, "templates", "project", "settings.json"), tc.template)
			f := scaffoldFixture(t, source, "", tc.answers)
			if got := f.mustRender(t, tc.wantRendered, tc.wantLeft); got != tc.wantStdout {
				t.Fatalf("stdout=%q, want %q", got, tc.wantStdout)
			}
			if got := readFile(t, f.local()); got != tc.wantFile {
				t.Fatalf("%s = %q, want %q", f.local(), got, tc.wantFile)
			}
		})
	}
}

// A file edited by hand, a template moved or gone since the pin, and a missing
// local are each skipped by name; the rest still renders.
func TestRenderScaffoldSkips(t *testing.T) {
	t.Run("hand-edited file", func(t *testing.T) {
		f := newRender(t, acmeAnswers)
		writeFile(t, f.local(), "# hand-edited\n")
		wantIn(t, f.mustRender(t, 0, 0), "SKIP .claude/settings.json: changed since scaffold")
		if got := readFile(t, f.local()); got != "# hand-edited\n" {
			t.Fatalf("hand-edited file was touched: %q", got)
		}
	})
	t.Run("template moved since pin", func(t *testing.T) {
		f := newRender(t, acmeAnswers)
		writeFile(t, f.template("settings.json"), "# moved upstream\n")
		wantIn(t, f.mustRender(t, 0, 1), "SKIP .claude/settings.json: template changed since pin")
	})
	// A gone template once aborted the whole render on the HashTemplate error.
	t.Run("template gone upstream", func(t *testing.T) {
		f := newRender(t, acmeAnswers)
		if err := os.Remove(f.template("rumdl-policy.toml")); err != nil {
			t.Fatal(err)
		}
		want := "RENDERED .claude/settings.json (1 substitutions)\nLEFT .claude/settings.json: {PROJECT_MOTTO}\n" +
			"SKIP .rumdl.toml: template changed since pin\n"
		if got := f.mustRender(t, 1, 1); got != want {
			t.Fatalf("stdout=%q, want %q", got, want)
		}
	})
	t.Run("missing local and missing parent", func(t *testing.T) {
		f := newRender(t, acmeAnswers)
		if err := os.Remove(f.local()); err != nil {
			t.Fatal(err)
		}
		f.pinAgain(t, "docs/guide.md", renderFixtureLocal)
		wantIn(t, f.mustRender(t, 0, 0), "SKIP .claude/settings.json: missing", "SKIP docs/guide.md: missing")
	})
}

func TestRenderScaffoldRefusesLinkedLocals(t *testing.T) {
	for _, local := range []string{renderFixtureLocal, "docs/guide.md"} {
		t.Run(local, func(t *testing.T) {
			f := newRender(t, acmeAnswers)
			baseline, err := Load(f.target)
			if err != nil {
				t.Fatal(err)
			}
			pin := baseline.Files[renderFixtureLocal]
			templateRaw := readFile(t, filepath.Join(f.source, "templates", filepath.FromSlash(pin.Template)))
			outside := t.TempDir()
			external := filepath.Join(outside, filepath.Base(local))
			original := addScaffoldMarker(local, pin.Template, pin.PinnedSHA, []byte(templateRaw))
			writeFile(t, external, string(original))
			link, linkTarget := f.local(), external
			wantError := "render .claude/settings.json: a symlink, refused — pfm init --render writes only regular files"
			if local == renderFixtureLocal {
				if err := os.Remove(link); err != nil {
					t.Fatal(err)
				}
			} else {
				f.pinAgain(t, local, renderFixtureLocal)
				link, linkTarget = filepath.Join(f.target, "docs"), outside
				wantError = "render docs/guide.md: resolves outside the project"
			}
			if err := os.Symlink(linkTarget, link); err != nil {
				t.Fatal(err)
			}
			_, _, stdout, err := f.render()
			if err == nil || err.Error() != wantError {
				t.Errorf("RenderScaffold() err=%v, want %q; stdout=%q", err, wantError, stdout)
			}
			if info, statErr := os.Lstat(link); statErr != nil || info.Mode()&os.ModeSymlink == 0 {
				t.Errorf("link was changed: info=%v error=%v", info, statErr)
			}
			if after := readFile(t, external); after != string(original) {
				t.Errorf("external file changed: %q", after)
			}
			if local != renderFixtureLocal {
				f.assertUnchanged(t)
			}
		})
	}
}

// An answers manifest naming a key that is not registered, a runtime
// metavariable or a bad value is refused by name and nothing is written.
func TestRenderScaffoldRejectsBadAnswers(t *testing.T) {
	for _, test := range []struct{ name, tokensJSON, want string }{
		{"unregistered key", `{"LOG_FILE":"/var/log/x"}`, "INVALID LOG_FILE: not a registered install-time token"},
		{"runtime key", `{"SHA":"abc123"}`, "INVALID SHA: a runtime metavariable"},
		{"number", `{"PROJECT_NAME":42}`, "INVALID PROJECT_NAME: not a string"},
		{"empty", `{"PROJECT_NAME":""}`, "INVALID PROJECT_NAME: empty value"},
		{"whitespace", `{"PROJECT_NAME":"   "}`, "INVALID PROJECT_NAME: empty value"},
		{
			"carries a token", `{"PROJECT_NAME":"prefix {PROJECT_MOTTO} suffix"}`,
			"INVALID PROJECT_NAME: value carries a registered token",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newRender(t, test.tokensJSON)
			rendered, left, stdout, err := f.render()
			if err == nil || rendered != 0 || left != 0 {
				t.Fatalf("RenderScaffold() = (%d, %d) err=%v, want an error: stdout=%q", rendered, left, err, stdout)
			}
			wantIn(t, stdout, test.want)
			f.assertUnchanged(t)
		})
	}
}

func TestRenderScaffoldRejectsMissingOrEmptyAnswers(t *testing.T) {
	for _, test := range []struct{ name, manifest string }{
		{"manifest missing", ""},
		{"manifest unparsable", "{not json"},
		{"tokens empty", `{"tokens":{}}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newRender(t, "")
			if test.manifest != "" {
				writeFile(t, f.manifest(), test.manifest)
			}
			_, _, _, err := f.render()
			if err == nil || !strings.Contains(err.Error(), f.manifest()) {
				t.Fatalf("RenderScaffold() err = %v, want it to name %s", err, f.manifest())
			}
			f.assertUnchanged(t)
		})
	}
}

func TestRenderScaffoldRefusesWhatItCannotRender(t *testing.T) {
	registry := func(content string) func(t *testing.T, source string) {
		return func(t *testing.T, source string) {
			path := filepath.Join(source, "docs", "PLACEHOLDERS.md")
			if content == "" {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				return
			}
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, tc := range []struct {
		name       string
		damage     func(t *testing.T, source string)
		scaffolded bool
		want       string
	}{
		{"an unscaffolded target", func(*testing.T, string) {}, false, "{target}/.professor/baseline.json not found; run pfm init"},
		{"missing registry", registry(""), true, "registry unreadable: {source}/docs/PLACEHOLDERS.md: open {source}/docs/PLACEHOLDERS.md: no such file or directory"},
		{"registry without a heading", registry("Install-time tokens: {PROJECT_NAME}.\n"), true, "registry unreadable: {source}/docs/PLACEHOLDERS.md: missing the '## Runtime metavariables' heading"},
		{
			"registry without an install-time token",
			registry("# Placeholders\n\n## Runtime metavariables\n\nFilled at runtime: {SHA}.\n"), true, "registry unreadable: {source}/docs/PLACEHOLDERS.md: no install-time token registered",
		},
	} {
		source := newRenderFixtureStore(t)
		tc.damage(t, source)
		f := renderFixture{source, t.TempDir()}
		if tc.scaffolded {
			f = scaffoldFixture(t, source, "", "")
		}
		f.answer(t, acmeAnswers)
		_, _, _, err := f.render()
		got := strings.NewReplacer(source, "{source}", f.target, "{target}").Replace(fmt.Sprint(err))
		if got != tc.want {
			t.Errorf("%s: RenderScaffold error = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// A local whose path cannot be inspected (a parent that is a file) is a failure
// to look, never "missing": it fails the run before any file is written, also
// the one that sorts before it.
func TestRenderScaffoldWritesNothingWhenALaterLocalCannotBeInspected(t *testing.T) {
	f := newRender(t, acmeAnswers)
	f.pinAgain(t, "docs/guide.md", renderFixtureLocal)
	writeFile(t, filepath.Join(f.target, "docs"), "a file where a directory belongs\n")
	_, _, stdout, err := f.render()
	if err == nil || !strings.Contains(err.Error(), "docs/guide.md") {
		t.Fatalf("RenderScaffold() err = %v, want a failure naming docs/guide.md: stdout=%q", err, stdout)
	}
	f.assertUnchanged(t)
}

// baseline.json ships inside a cloned project, so its paths are input: a local
// escaping the project root is refused before anything is written.
func TestRenderScaffoldRefusesABaselineLocalOutsideTheProject(t *testing.T) {
	source := newRenderFixtureStore(t)
	const policy = "name = \"{PROJECT_NAME}\"\n"
	writeFile(t, filepath.Join(source, "templates", "project", "rumdl-policy.toml"), policy)
	f := scaffoldFixture(t, source, filepath.Join(t.TempDir(), "project"), acmeAnswers)
	f.pinAgain(t, "../escape.toml", ".rumdl.toml")
	escape := filepath.Join(filepath.Dir(f.target), "escape.toml")
	writeFile(t, escape, policy)
	if _, _, stdout, err := f.render(); err == nil {
		t.Fatalf("RenderScaffold() err = nil, want the escaping local refused: stdout=%q", stdout)
	}
	if got := readFile(t, escape); got != policy {
		t.Fatalf("a file outside the project was rendered: %q", got)
	}
	f.assertUnchanged(t)
}
