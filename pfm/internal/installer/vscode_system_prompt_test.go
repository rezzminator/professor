package installer

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const vscodeLawFixture = "---\nname: law:prompt\ndescription: routing\n---\n\n# Prompt Quality\n\nCut every line.\n"

// writeVSCodeLawFixture puts a /law:prompt source into the clone repo and returns repo.
func writeVSCodeLawFixture(t *testing.T, repo string) string {
	t.Helper()
	writeFixture(t, vscodeLawSource(repo), vscodeLawFixture)
	return repo
}

// vscodeLawHome is a home whose install resolves the clone ~/.professor (no source-repo marker), holding the law.
func vscodeLawHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	writeVSCodeLawFixture(t, filepath.Join(home, ".professor"))
	return home
}

// TestVSCodeSystemPromptIsPromptLintThenTheLaw.
func TestVSCodeSystemPromptIsPromptLintThenTheLaw(t *testing.T) {
	t.Setenv("VSCODE_PORTABLE", "")
	home := t.TempDir()
	first := newVSCodeExtensionEngine(t, home, []string{}, true)
	must(t, first.wireVSCode())
	lint, err := readAsset(vscodeLintPromptAsset)
	must(t, err)
	target := filepath.Join(first.managedRoot, "vscode", "professor", "prompt-lint.system.md")
	want := strings.TrimRight(string(lint), "\n") + "\n\n# Prompt Quality\n\nCut every line.\n"
	if got := readFixture(t, target); got != want {
		t.Fatalf("prompt-lint.system.md =\n%s\nwant\n%s", got, want)
	}

	second := newVSCodeExtensionEngine(t, home, []string{}, true)
	must(t, second.wireVSCode())
	if second.report.Changed != 0 {
		t.Fatalf("rerun reported %d changes, want 0:\n%s", second.report.Changed, second.options.Stdout.(*bytes.Buffer))
	}

	third := newVSCodeExtensionEngine(t, home, []string{}, true)
	writeFixture(t, vscodeLawSource(third.options.SourceRepo), "# Prompt Quality\n\nCut harder.\n")
	must(t, third.wireVSCode())
	if got, want := readFixture(
		t,
		target,
	), strings.TrimRight(
		string(lint),
		"\n",
	)+"\n\n# Prompt Quality\n\nCut harder.\n"; got != want {
		t.Fatalf("rebuilt prompt-lint.system.md =\n%s\nwant\n%s", got, want)
	}
}

// TestVSCodeSystemPromptMissingLawFailsByPath.
func TestVSCodeSystemPromptMissingLawFailsByPath(t *testing.T) {
	t.Setenv("VSCODE_PORTABLE", "")
	home := t.TempDir()
	root := filepath.Join(home, "product-a")
	must(t, os.MkdirAll(root, 0o755))
	installer := newVSCodeExtensionEngine(t, home, []string{root}, true)
	installer.options.SourceRepo = filepath.Join(home, "empty-clone")
	err := installer.wireVSCode()
	law := vscodeLawSource(installer.options.SourceRepo)
	want := "build VS Code " + vscodeSystemPromptName + ": read the prompt law " + law + ": open " + law +
		": no such file or directory"
	if err == nil || err.Error() != want {
		t.Fatalf("wireVSCode error = %v, want %q", err, want)
	}
	requireNoPath(t, installer.vscodeSystemPromptPath(), "system prompt built without the law")
	if _, linked := resolvedLink(filepath.Join(root, "extensions", vscodeExtensionLinkName)); !linked {
		t.Fatal("a missing law also dropped the extension link")
	}
}

// TestVSCodeSystemPromptUninstallRemovesIt.
func TestVSCodeSystemPromptUninstallRemovesIt(t *testing.T) {
	t.Setenv("VSCODE_PORTABLE", "")
	home := t.TempDir()
	installer := newVSCodeExtensionEngine(t, home, []string{}, true)
	must(t, installer.wireVSCode())
	target := installer.vscodeSystemPromptPath()
	if _, err := os.Stat(target); err != nil {
		t.Fatal(err)
	}
	installer.options.Mode = ModeUninstall
	must(t, installer.wireVSCode())
	requireNoPath(t, target, "uninstall left the system prompt")
}

func TestVSCodeSystemPromptFrontmatter(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, law, want string }{
		{"stripped", vscodeLawFixture, "L\n\n# Prompt Quality\n\nCut every line.\n"},
		{"none", "# Law\n", "L\n\n# Law\n"},
		{"unterminated kept whole", "---\nname: x\n# Law\n", "L\n\n---\nname: x\n# Law\n"},
		{"crlf stripped", "---\r\nname: x\r\n---\r\n\r\n# Law\r\n", "L\n\n# Law\n"},
	} {
		if got := string(vscodeSystemPrompt([]byte("L\n"), []byte(tc.law))); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestVSCodeSystemPromptMissingLawFailsOnlyItsStep.
func TestVSCodeSystemPromptMissingLawFailsOnlyItsStep(t *testing.T) {
	home := t.TempDir()
	settings := filepath.Join(home, ".config", "Code", "User", "settings.json")
	writeFixture(t, settings, `{}`)
	clone := t.TempDir()
	var output bytes.Buffer
	_, err := Run(context.Background(), Options{
		Mode: ModeApply, Home: home, Runner: &fakeRunner{}, Stdout: &output, MCPConfigPath: testConfigPath(t),
		SourceRepo: clone, VSCode: true, vscodePlatform: "linux", vscodeSettingsPaths: []string{settings},
	})
	law := vscodeLawSource(clone)
	want := "build VS Code " + vscodeSystemPromptName + ": read the prompt law " + law + ": open " + law +
		": no such file or directory"
	if err == nil || err.Error() != want {
		t.Fatalf("install error=%v output=%s, want the step failure %q", err, output.String(), want)
	}
	wantOutputLines(t, output.String(), []string{"  FAIL    " + want}, "  FAIL    ")
	profiles, _ := decodeSettings(t, settings)["terminal.integrated.profiles.linux"].(map[string]any)
	if _, landed := profiles["PFM"]; !landed {
		t.Fatalf("VS Code settings did not land past the missing law:\n%s", readFixture(t, settings))
	}
	requireNoPath(
		t,
		filepath.Join(managedRootForHome(home), filepath.FromSlash(vscodeExtensionSource), vscodeSystemPromptName),
		"a missing law wrote a system prompt",
	)
}
