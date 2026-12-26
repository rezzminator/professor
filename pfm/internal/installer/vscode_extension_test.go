package installer

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// newVSCodeExtensionEngine builds the minimal *engine a linkVSCodeExtension / wireVSCode test needs, mirroring the
// low-level construction TestVSCodeNewPathUsesLivePlatformNotAnOlderRecordsPlatform already uses in vscode_test.go.
func newVSCodeExtensionEngine(t *testing.T, home string, roots []string, vscodeFlag bool) *engine {
	clone := filepath.Join(home, "professor-clone")
	writeVSCodeLawFixture(t, clone)
	installer := &engine{
		options: Options{
			Mode: ModeApply, Home: home, Runner: &fakeRunner{}, Stdout: &bytes.Buffer{},
			VSCode: vscodeFlag, vscodePlatform: "linux", vscodeSettingsPaths: []string{},
			vscodeExtensionRoots: roots, SourceRepo: clone,
		},
		apply:       true,
		managedRoot: filepath.Join(home, ".local", "share", "pfm", "install"),
		stamp:       "fixture",
	}
	stageVSCodeExtensionFixture(t, installer.managedRoot)
	return installer
}

func readVSCodeLedgerFixture(t *testing.T, managedRoot string) vscodeOwnershipDocument {
	t.Helper()
	return readJSONFile[vscodeOwnershipDocument](t, filepath.Join(managedRoot, vscodeOwnershipName))
}

// productRoot is a present VS Code product root under home.
func productRoot(t *testing.T, home, name string) string {
	t.Helper()
	root := filepath.Join(home, name)
	makeDirs(t, root)
	return root
}

func extensionTarget(root string) string {
	return filepath.Join(root, "extensions", vscodeExtensionLinkName)
}

func wantExtensionLinks(t *testing.T, managed string, targets ...string) {
	t.Helper()
	for _, target := range targets {
		assertLink(t, target, filepath.Join(managed, filepath.FromSlash(vscodeExtensionSource)))
	}
}

func wantExtensionLedger(t *testing.T, managed string, targets ...string) {
	t.Helper()
	if got := readVSCodeLedgerFixture(t, managed).Extensions; !slices.Equal(got, targets) {
		t.Fatalf("ledger extensions = %v, want %v", got, targets)
	}
}

func engineOutput(installer *engine) string { return installer.options.Stdout.(*bytes.Buffer).String() }

// vscodeManifest is the embedded extension package.json.
type vscodeManifest struct {
	Main             string   `json:"main"`
	ActivationEvents []string `json:"activationEvents"`
	Contributes      struct {
		Terminal struct {
			Profiles []struct {
				ID    string `json:"id"`
				Title string `json:"title"`
			} `json:"profiles"`
		} `json:"terminal"`
		Keybindings []struct {
			Command string `json:"command"`
			Key     string `json:"key"`
			Mac     string `json:"mac"`
			When    string `json:"when"`
		} `json:"keybindings"`
	} `json:"contributes"`
}

func readVSCodeManifest(t *testing.T) vscodeManifest {
	t.Helper()
	raw, err := embeddedAssets.ReadFile("assets/" + vscodeExtensionSource + "/package.json")
	must(t, err)
	var manifest vscodeManifest
	must(t, json.Unmarshal(raw, &manifest))
	return manifest
}

// TestVSCodeExtensionLinksIntoEveryPresentProductRootNeverAnAbsentOne pins vscodeExtensionLinks' root os.Stat gate.
func TestVSCodeExtensionLinksIntoEveryPresentProductRootNeverAnAbsentOne(t *testing.T) {
	t.Setenv("VSCODE_PORTABLE", "")
	home := t.TempDir()
	rootA, rootB := productRoot(t, home, "product-a"), productRoot(t, home, "product-b")
	rootMissing := filepath.Join(home, "product-missing")

	installer := newVSCodeExtensionEngine(t, home, []string{rootA, rootB, rootMissing}, true)
	must(t, installer.wireVSCode())

	wantExtensionLinks(t, installer.managedRoot, extensionTarget(rootA), extensionTarget(rootB))
	wantGone(t, rootMissing)
	wantExtensionLedger(t, installer.managedRoot, extensionTarget(rootA), extensionTarget(rootB))
	output := engineOutput(installer)
	const reload = "  reload  reload every open VS Code window (Developer: Reload Window): " +
		"VS Code reads the extension's contributed colour themes only at window start\n"
	if !strings.HasSuffix(output, reload) {
		t.Fatalf("install --vscode output does not end on %q:\n%s", reload, output)
	}
}

// TestVSCodeWithoutTheFlagSaysSo.
func TestVSCodeWithoutTheFlagSaysSo(t *testing.T) {
	home := t.TempDir()
	root := productRoot(t, home, "product-a")
	installer := newVSCodeExtensionEngine(t, home, []string{root}, false)
	must(t, installer.wireVSCode())
	if output := engineOutput(installer); output != "  skip    vscode — pass --vscode\n" {
		t.Fatalf("output = %q, want the one skip row", output)
	}
	wantGone(t, filepath.Join(root, "extensions"))
}

// TestVSCodeExtensionReinstallIsIdempotent proves a second apply over the same roots changes nothing.
func TestVSCodeExtensionFailingProductCostsOnlyThatProduct(t *testing.T) {
	t.Setenv("VSCODE_PORTABLE", "")
	home := t.TempDir()
	rootA := filepath.Join(home, "product-a")
	rootB := filepath.Join(home, "product-b")
	writeFixture(t, filepath.Join(rootA, "extensions"), "a file where the extensions directory belongs\n")
	makeDirs(t, rootB)

	installer := newVSCodeExtensionEngine(t, home, []string{rootA, rootB}, true)
	broken := extensionTarget(rootA)
	err := installer.wireVSCode()
	if err == nil || !strings.Contains(err.Error(), "link VS Code extension "+broken+": ") {
		t.Fatalf("wireVSCode = %v, want the failure of %s", err, broken)
	}
	wantExtensionLinks(t, installer.managedRoot, extensionTarget(rootB))
	wantExtensionLedger(t, installer.managedRoot, extensionTarget(rootB))
}

func TestVSCodeExtensionReinstallIsIdempotent(t *testing.T) {
	t.Setenv("VSCODE_PORTABLE", "")
	home := t.TempDir()
	root := productRoot(t, home, "product-a")
	roots := []string{root}

	first := newVSCodeExtensionEngine(t, home, roots, true)
	must(t, first.wireVSCode())
	ledgerPath := filepath.Join(first.managedRoot, vscodeOwnershipName)
	before := readFixture(t, ledgerPath)
	beforeLink, _ := resolvedLink(extensionTarget(root))

	second := newVSCodeExtensionEngine(t, home, roots, true)
	must(t, second.wireVSCode())
	if second.report.Changed != 0 {
		t.Fatalf("second apply reported %d changes, want 0:\n%s", second.report.Changed, engineOutput(second))
	}
	wantContent(t, ledgerPath, before)
	assertLink(t, extensionTarget(root), beforeLink)
}

// TestVSCodeExtensionBacksUpAndRestoresARealNonLinkTarget covers the non-symlink branch of ensureLink for an
// extensions/professor that is already a real directory (an operator-installed extension of the same name, or a
// leftover from a manual copy).
func TestVSCodeExtensionBacksUpAndRestoresARealNonLinkTarget(t *testing.T) {
	t.Setenv("VSCODE_PORTABLE", "")
	home := t.TempDir()
	root := filepath.Join(home, "product-a")
	target := extensionTarget(root)
	marker := filepath.Join(target, "marker.txt")
	writeFixture(t, marker, "operator content\n")
	roots := []string{root}

	installer := newVSCodeExtensionEngine(t, home, roots, true)
	must(t, installer.wireVSCode())
	wantExtensionLinks(t, installer.managedRoot, target)
	backups, err := filepath.Glob(target + ".pre-professor-*")
	must(t, err)
	if len(backups) != 1 {
		t.Fatalf("expected exactly one backup of the real directory, got %v", backups)
	}
	wantContent(t, filepath.Join(backups[0], "marker.txt"), "operator content\n")

	uninstaller := newVSCodeExtensionEngine(t, home, roots, false)
	uninstaller.options.Mode = ModeUninstall
	must(t, uninstaller.wireVSCode())
	info, err := os.Lstat(target)
	if err != nil {
		t.Fatalf("uninstall removed the restored directory: %v", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		t.Fatal("uninstall left a symlink instead of restoring the real directory")
	}
	wantContent(t, marker, "operator content\n")
}

// TestVSCodeExtensionUninstallSkipsAForeignRelinkedTargetButStillDeletesTheLedger pins the resolvedLink == source
// guard in unwireVSCode.
func TestVSCodeExtensionUninstallSkipsAForeignRelinkedTargetButStillDeletesTheLedger(t *testing.T) {
	t.Setenv("VSCODE_PORTABLE", "")
	home := t.TempDir()
	root := productRoot(t, home, "product-a")
	roots := []string{root}

	installer := newVSCodeExtensionEngine(t, home, roots, true)
	must(t, installer.wireVSCode())
	target := extensionTarget(root)

	foreign := t.TempDir()
	must(t, os.Remove(target))
	must(t, os.Symlink(foreign, target))

	uninstaller := newVSCodeExtensionEngine(t, home, roots, false)
	uninstaller.options.Mode = ModeUninstall
	var output bytes.Buffer
	uninstaller.options.Stdout = &output
	must(t, uninstaller.wireVSCode())

	assertLink(t, target, filepath.Clean(foreign))
	if !strings.Contains(output.String(), target) ||
		!strings.Contains(output.String(), "no longer points at pfm's Professor extension") {
		t.Fatalf("uninstall did not name the skipped foreign link:\n%s", output.String())
	}
	wantGone(t, filepath.Join(installer.managedRoot, vscodeOwnershipName))
}

// TestVSCodeExtensionOrdinaryInstallUpgradesPreExtensionLedgerAndLinksExtension covers the ledger written before the
// extension shipped.
func TestVSCodeExtensionOrdinaryInstallUpgradesPreExtensionLedgerAndLinksExtension(t *testing.T) {
	t.Setenv("VSCODE_PORTABLE", "")
	home := vscodeLawHome(t)
	settings := filepath.Join(home, "settings.json")
	writeFixture(t, settings, `{
  "terminal.integrated.profiles.linux": {
    "PFM": {"path":"/bin/zsh","args":["-l"],"env":{"PFM_AUTO_OPEN":"pfm"}}
  },
  "terminal.integrated.defaultProfile.linux": "PFM"
}`)
	writeVSCodeOwnershipFixture(t, home, vscodeOwnershipRecord{
		Path: settings, Platform: "linux", ProfileOwned: true, DefaultOwned: true,
	})

	root := productRoot(t, home, "product-a")

	if _, err := Run(context.Background(), Options{
		MCPConfigPath: testConfigPath(t),
		Mode:          ModeApply, Home: home, Runner: &fakeRunner{}, Stdout: &bytes.Buffer{},
		vscodePlatform: "linux", vscodeSettingsPaths: []string{settings},
		vscodeExtensionRoots: []string{root},
	}); err != nil {
		t.Fatal(err)
	}

	got := readFixture(t, settings)
	if !strings.Contains(got, `"terminal.integrated.defaultProfile.linux": "PFM"`) {
		t.Fatalf("ordinary install moved the pre-extension default off the PFM settings profile:\n%s", got)
	}
	managed := managedRootForHome(home)
	wantExtensionLinks(t, managed, extensionTarget(root))
	wantExtensionLedger(t, managed, extensionTarget(root))
}

// TestVSCodeExtensionUninstallRestoresPreviousDefaultForBothCurrentAndLegacyValue pins unwireVSCode's restore
// condition covering BOTH values a pfm-owned default can hold at uninstall time.
func TestVSCodeExtensionUninstallRestoresPreviousDefaultForBothCurrentAndLegacyValue(t *testing.T) {
	for _, current := range []string{vscodeProfileName, vscodeExtensionProfileTitle} {
		t.Run(current, func(t *testing.T) {
			t.Setenv("VSCODE_PORTABLE", "")
			home := vscodeLawHome(t)
			settings := filepath.Join(home, "settings.json")
			writeFixture(t, settings, `{"terminal.integrated.defaultProfile.linux": "bash"}`)
			options := Options{
				MCPConfigPath: testConfigPath(t),
				Mode:          ModeApply, Home: home, Runner: &fakeRunner{}, Stdout: &bytes.Buffer{},
				vscodePlatform: "linux", vscodeSettingsPaths: []string{settings}, VSCode: true,
			}
			if _, err := Run(context.Background(), options); err != nil {
				t.Fatal(err)
			}
			got := readFixture(t, settings)
			if !strings.Contains(got, `"terminal.integrated.defaultProfile.linux": "PFM"`) {
				t.Fatalf("install did not claim the default:\n%s", got)
			}
			overridden, err := setJSONCProperty(
				[]byte(got),
				0,
				"terminal.integrated.defaultProfile.linux",
				[]byte(`"`+current+`"`),
			)
			must(t, err)
			writeFixture(t, settings, string(overridden))

			options.Mode, options.VSCode = ModeUninstall, false
			if _, err := Run(context.Background(), options); err != nil {
				t.Fatal(err)
			}
			restored := readFixture(t, settings)
			if !strings.Contains(restored, `"terminal.integrated.defaultProfile.linux": "bash"`) {
				t.Fatalf("uninstall from current value %q did not restore the previous default:\n%s", current, restored)
			}
		})
	}
}

// TestVSCodeExtensionDropsARecordedTargetWhoseProductRootVanished pins the root os.Stat gate in linkVSCodeExtension
// from the OTHER side of test #1.
func TestVSCodeExtensionDropsARecordedTargetWhoseProductRootVanished(t *testing.T) {
	t.Setenv("VSCODE_PORTABLE", "")
	home := t.TempDir()
	managed := filepath.Join(home, ".local", "share", "pfm", "install")
	goneRoot := filepath.Join(home, "gone-product")
	goneTarget := extensionTarget(goneRoot)
	stillRoot := productRoot(t, home, "still-product")
	stillTarget := extensionTarget(stillRoot)

	// A path under a regular file stats as ENOTDIR (even as root), so the root is unreadable rather than gone.
	blocker := filepath.Join(home, "blocker")
	writeFixture(t, blocker, "not a directory")
	blockedRoot := filepath.Join(blocker, "product")
	blockedTarget := extensionTarget(blockedRoot)

	writeJSONFile(t, filepath.Join(managed, vscodeOwnershipName), vscodeOwnershipDocument{
		Version: vscodeOwnershipVersion, Extensions: []string{goneTarget, stillTarget, blockedTarget},
	})

	installer := newVSCodeExtensionEngine(t, home, []string{}, false)
	must(t, installer.wireVSCode())

	wantGone(t, goneRoot)
	wantExtensionLedger(t, managed, blockedTarget, stillTarget)
	output := engineOutput(installer)
	wantSkip := "  skip    " + blockedTarget + " VS Code product " + blockedRoot +
		" could not be checked: stat " + blockedRoot + ": not a directory; extension link record kept\n"
	if !strings.Contains(output, wantSkip) {
		t.Fatalf("missing %q in install output:\n%s", wantSkip, output)
	}
	if _, linked := resolvedLink(stillTarget); !linked {
		t.Fatal("the still-present recorded target was not (re)linked")
	}
}

// TestVSCodeExtensionPortableLinksAtPortableRootAndSettingsPathUsesUserData covers VSCODE_PORTABLE end to end.
func TestVSCodeExtensionPortableLinksAtPortableRootAndSettingsPathUsesUserData(t *testing.T) {
	home := vscodeLawHome(t)
	portable := filepath.Join(t.TempDir(), "data")
	makeDirs(t, portable)
	t.Setenv("VSCODE_PORTABLE", portable)

	installer := &engine{
		options: Options{
			MCPConfigPath: testConfigPath(t),
			Mode:          ModeApply, Home: home, Runner: &fakeRunner{}, Stdout: &bytes.Buffer{},
			VSCode: true, vscodePlatform: "linux", vscodeSettingsPaths: []string{},
		},
		apply: true, managedRoot: filepath.Join(home, ".local", "share", "pfm", "install"), stamp: "fixture",
	}
	stageVSCodeExtensionFixture(t, installer.managedRoot)
	must(t, installer.wireVSCode())
	wantExtensionLinks(t, installer.managedRoot, extensionTarget(portable))

	want := filepath.Join(portable, "user-data", "User", "settings.json")
	makeDirs(t, filepath.Dir(want))
	got := (&engine{options: Options{Home: home, vscodePlatform: "linux"}}).vscodeSettingsPaths()
	if !slices.Contains(got, want) {
		t.Fatalf("vscodeSettingsPaths() = %v, want it to include %s", got, want)
	}
}

// TestVSCodeExtensionPackageJSONContractMatchesTheInstalledConstantsAndStagesBothFiles is the cross-language
// contract test.
func TestVSCodeExtensionPackageJSONContractMatchesTheInstalledConstantsAndStagesBothFiles(t *testing.T) {
	t.Parallel()
	manifest := readVSCodeManifest(t)
	if len(manifest.Contributes.Terminal.Profiles) == 0 {
		t.Fatal("package.json contributes no terminal profile")
	}
	profile := manifest.Contributes.Terminal.Profiles[0]
	if profile.Title != vscodeExtensionProfileTitle {
		t.Fatalf(
			"contributed profile title = %q, want vscodeExtensionProfileTitle %q",
			profile.Title,
			vscodeExtensionProfileTitle,
		)
	}
	wantEvent := "onTerminalProfile:" + profile.ID
	if !slices.Contains(manifest.ActivationEvents, wantEvent) {
		t.Fatalf("activationEvents %v missing %q", manifest.ActivationEvents, wantEvent)
	}
	// The + button's command reaches the extension's handler only once the extension is active.
	wantNewEvent := "onCommand:workbench.action.terminal.new"
	if !slices.Contains(manifest.ActivationEvents, wantNewEvent) {
		t.Fatalf("activationEvents %v missing %q", manifest.ActivationEvents, wantNewEvent)
	}
	mainRelative := strings.TrimPrefix(manifest.Main, "./")
	if mainRelative == "" {
		t.Fatal("package.json main is empty")
	}
	if _, err := embeddedAssets.ReadFile("assets/" + vscodeExtensionSource + "/" + mainRelative); err != nil {
		t.Fatalf("package.json main %q does not name an embedded file: %v", manifest.Main, err)
	}

	files, err := assetFiles(nativeScheduler())
	must(t, err)
	staged := map[string]bool{}
	for _, file := range files {
		staged[file.path] = true
	}
	for _, want := range []string{vscodeExtensionSource + "/package.json", vscodeExtensionSource + "/" + mainRelative} {
		if !staged[want] {
			t.Fatalf("assetFiles() did not stage %s; staged=%v", want, files)
		}
	}
}

// TestVSCodeExtensionContributesOneKeybindingForTheCommand is the M9 regression for issue #24 finding 11b.
func TestVSCodeExtensionContributesOneKeybindingForTheCommand(t *testing.T) {
	t.Parallel()
	manifest := readVSCodeManifest(t)
	if len(manifest.Contributes.Keybindings) != 1 {
		t.Fatalf("contributes.keybindings = %v, want exactly one entry", manifest.Contributes.Keybindings)
	}
	kb := manifest.Contributes.Keybindings[0]
	got := [3]string{kb.Command, kb.Key, kb.Mac}
	want := [3]string{"professor.newChatTerminal", "ctrl+shift+alt+t", "cmd+shift+alt+t"}
	if got != want {
		t.Fatalf("keybinding command/key/mac = %q, want %q", got, want)
	}
}

// TestVSCodeExtensionPreviewCreatesNoLinkAndNoLedger is the dry-run twin of test #1.
func TestVSCodeExtensionPreviewCreatesNoLinkAndNoLedger(t *testing.T) {
	t.Setenv("VSCODE_PORTABLE", "")
	home := vscodeLawHome(t)
	root := productRoot(t, home, "product-a")

	var preview bytes.Buffer
	if _, err := Run(context.Background(), Options{
		MCPConfigPath: testConfigPath(t),
		Mode:          ModeDryRun, Home: home, Runner: &fakeRunner{}, Stdout: &preview, VSCode: true,
		vscodePlatform: "linux", vscodeSettingsPaths: []string{},
		vscodeExtensionRoots: []string{root},
	}); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "extensions", vscodeExtensionLinkName)
	wantGone(t, target, filepath.Join(managedRootForHome(home), vscodeOwnershipName))
	wantOutputLines(t, preview.String(), []string{
		"  change  link " + target + " -> " + filepath.Join(
			managedRootForHome(home),
			filepath.FromSlash(vscodeExtensionSource),
		),
	}, "link "+target)
}

// TestVSCodeSettingsMergeAndRestoreWriteThroughASymlinkedSettingsFile pins the dotfile-manager case.
func TestVSCodeSettingsMergeAndRestoreWriteThroughASymlinkedSettingsFile(t *testing.T) {
	t.Setenv("VSCODE_PORTABLE", "")
	home := t.TempDir()
	dotfiles := filepath.Join(home, "dotfiles", "settings.json")
	link := filepath.Join(home, ".config", "Code", "User", "settings.json")
	writeFixture(t, dotfiles, "{\n  // kept by the dotfile repo\n  \"editor.tabSize\": 2\n}\n")
	linkFixture(t, dotfiles, link)
	run := func(mode Mode) {
		t.Helper()
		installer := newVSCodeExtensionEngine(t, home, []string{}, mode == ModeApply)
		installer.options.Mode = mode
		installer.options.vscodeSettingsPaths = []string{link}
		must(t, installer.wireVSCode())
		assertLink(t, link, dotfiles)
	}

	run(ModeApply)
	wantContains(t, readFixture(t, dotfiles),
		`"terminal.integrated.defaultProfile.linux": "`+vscodeProfileName+`"`, "kept by the dotfile repo")
	if backups, _ := filepath.Glob(dotfiles + ".pre-professor-*"); len(backups) != 1 {
		t.Fatalf("install backups beside the target = %v, want exactly one", backups)
	}

	run(ModeUninstall)
	restored := readFixture(t, dotfiles)
	wantContains(t, restored, "kept by the dotfile repo")
	wantLacks(t, restored, "terminal.integrated.defaultProfile", "PFM_AUTO_OPEN")
}

// TestVSCodeDefaultTerminalIsASettingsProfileNeverAnExtensionContributedOne pins the reload regression.
func TestVSCodeDefaultTerminalIsASettingsProfileNeverAnExtensionContributedOne(t *testing.T) {
	t.Setenv("VSCODE_PORTABLE", "")
	manifest := readVSCodeManifest(t)
	contributed := map[string]bool{}
	for _, profile := range manifest.Contributes.Terminal.Profiles {
		contributed[profile.Title] = true
	}

	home := t.TempDir()
	settings := filepath.Join(home, "settings.json")
	writeFixture(t, settings, "{}\n")
	run := func(vscodeFlag bool) (string, map[string]any) {
		t.Helper()
		installer := newVSCodeExtensionEngine(t, home, []string{}, vscodeFlag)
		if vscodeFlag {
			installer.options.vscodeSettingsPaths = []string{settings}
		}
		must(t, installer.wireVSCode())
		content := []byte(readFixture(t, settings))
		var document map[string]any
		if err := json.Unmarshal(content, &document); err != nil {
			t.Fatalf("settings are not strict JSON: %v\n%s", err, content)
		}
		profiles, _ := document["terminal.integrated.profiles.linux"].(map[string]any)
		value, _ := document["terminal.integrated.defaultProfile.linux"].(string)
		return value, profiles
	}
	assertSettingsProfileDefault := func(stage, value string, profiles map[string]any) {
		t.Helper()
		if _, isSettingsProfile := profiles[value]; !isSettingsProfile || contributed[value] {
			t.Fatalf(
				"%s: default terminal %q is not a settings profile pfm writes (settings profiles %v; the extension contributes %v) — a window reload would hand every restored terminal to the extension",
				stage,
				value,
				profiles,
				contributed,
			)
		}
	}

	value, profiles := run(true)
	assertSettingsProfileDefault("install", value, profiles)

	// The owned default holding the extension's title moves back.
	for title := range contributed {
		content := readFixture(t, settings)
		writeFixture(t, settings, strings.Replace(content,
			`"terminal.integrated.defaultProfile.linux": "`+value+`"`,
			`"terminal.integrated.defaultProfile.linux": "`+title+`"`, 1))
		value, profiles = run(false)
		assertSettingsProfileDefault("ordinary install over an owned "+title+" default", value, profiles)
	}
}
