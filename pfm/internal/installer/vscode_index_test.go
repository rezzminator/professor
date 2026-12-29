package installer

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestVSCodeExtensionIsRegisteredInEachProductsIndexNotOnlyLinked pins issue #24 9a.
func TestVSCodeExtensionIsRegisteredInEachProductsIndexNotOnlyLinked(t *testing.T) {
	t.Setenv("VSCODE_PORTABLE", "")
	home := t.TempDir()
	rootEmptyArray := filepath.Join(home, "product-empty-array")
	rootNoIndex := filepath.Join(home, "product-no-index")
	rootForeign := filepath.Join(home, "product-foreign")
	for _, root := range []string{rootEmptyArray, rootNoIndex, rootForeign} {
		must(t, os.MkdirAll(filepath.Join(root, "extensions"), 0o755))
	}
	must(t, os.WriteFile(
		filepath.Join(rootEmptyArray, "extensions", "extensions.json"),
		[]byte("[]"),
		0o644,
	))
	foreignEntry := `[{"identifier":{"id":"foo.bar"},"version":"1.2.3","relativeLocation":"foo.bar-1.2.3","location":{"$mid":1,"path":"/opt/foo/extensions/foo.bar-1.2.3","scheme":"file"}}]`
	foreignIndexPath := filepath.Join(rootForeign, "extensions", "extensions.json")
	must(t, os.WriteFile(foreignIndexPath, []byte(foreignEntry), 0o644))

	raw, err := embeddedAssets.ReadFile("assets/" + vscodeExtensionSource + "/package.json")
	must(t, err)
	var manifest struct {
		Version string `json:"version"`
	}
	must(t, json.Unmarshal(raw, &manifest))

	installer := newVSCodeExtensionEngine(t, home, []string{rootEmptyArray, rootNoIndex, rootForeign}, true)
	must(t, installer.wireVSCode())

	for _, root := range []string{rootEmptyArray, rootNoIndex} {
		indexPath := filepath.Join(root, "extensions", "extensions.json")
		raw, err := os.ReadFile(indexPath)
		if err != nil {
			t.Fatalf("read %s: %v", indexPath, err)
		}
		var entries []map[string]any
		if err := json.Unmarshal(raw, &entries); err != nil {
			t.Fatalf("decode %s: %v", indexPath, err)
		}
		if len(entries) != 1 {
			t.Fatalf("%s entries = %v, want exactly one", indexPath, entries)
		}
		identifier, _ := entries[0]["identifier"].(map[string]any)
		if id, _ := identifier["id"].(string); id != "professor.professor" {
			t.Fatalf("%s identifier.id = %v, want professor.professor", indexPath, entries[0]["identifier"])
		}
		if relativeLocation, _ := entries[0]["relativeLocation"].(string); relativeLocation != "professor" {
			t.Fatalf("%s relativeLocation = %v, want professor", indexPath, entries[0]["relativeLocation"])
		}
		if version, _ := entries[0]["version"].(string); version != manifest.Version {
			t.Fatalf("%s version = %v, want %s", indexPath, entries[0]["version"], manifest.Version)
		}
	}

	foreignRaw, err := os.ReadFile(foreignIndexPath)
	must(t, err)
	var foreignEntries []map[string]any
	must(t, json.Unmarshal(foreignRaw, &foreignEntries))
	if len(foreignEntries) != 2 {
		t.Fatalf("%s entries = %v, want the foreign entry plus professor.professor", foreignIndexPath, foreignEntries)
	}
	var foreignSurvived, professorPresent bool
	for _, entry := range foreignEntries {
		identifier, _ := entry["identifier"].(map[string]any)
		id, _ := identifier["id"].(string)
		switch id {
		case "foo.bar":
			relativeLocation, _ := entry["relativeLocation"].(string)
			location, _ := entry["location"].(map[string]any)
			path, _ := location["path"].(string)
			if relativeLocation == "foo.bar-1.2.3" && path == "/opt/foo/extensions/foo.bar-1.2.3" {
				foreignSurvived = true
			}
		case "professor.professor":
			professorPresent = true
		}
	}
	if !foreignSurvived {
		t.Fatalf("foreign pre-existing entry did not survive: %v", foreignEntries)
	}
	if !professorPresent {
		t.Fatalf("professor.professor was not registered alongside the foreign entry: %v", foreignEntries)
	}
}

// TestVSCodeExtensionIndexUnreadableIsSkippedVisiblyAndTheLinkStillMade pins the "an unreadable index is a visible
// skip, never absent" rule.
func TestVSCodeExtensionIndexUnreadableIsSkippedVisiblyAndTheLinkStillMade(t *testing.T) {
	t.Setenv("VSCODE_PORTABLE", "")
	home := t.TempDir()
	root := filepath.Join(home, "product-a")
	must(t, os.MkdirAll(filepath.Join(root, "extensions"), 0o755))
	indexPath := filepath.Join(root, "extensions", "extensions.json")
	malformed := "{not json"
	must(t, os.WriteFile(indexPath, []byte(malformed), 0o644))

	var output bytes.Buffer
	installer := newVSCodeExtensionEngine(t, home, []string{root}, true)
	installer.options.Stdout = &output
	must(t, installer.wireVSCode())

	if !strings.Contains(output.String(), "VS Code extension index "+indexPath+" unreadable") {
		t.Fatalf("did not name the unreadable index:\n%s", output.String())
	}
	got, err := os.ReadFile(indexPath)
	must(t, err)
	if string(got) != malformed {
		t.Fatalf("unreadable index was rewritten: %s", got)
	}
	source := filepath.Join(installer.managedRoot, filepath.FromSlash(vscodeExtensionSource))
	target := filepath.Join(root, "extensions", vscodeExtensionLinkName)
	resolved, linked := resolvedLink(target)
	if !linked || resolved != filepath.Clean(source) {
		t.Fatalf("link was not made despite the unreadable index: resolved=%q linked=%v", resolved, linked)
	}
}

// TestVSCodeExtensionUninstallRemovesOnlyItsOwnIndexEntry pins the removal predicate in unregisterVSCodeExtension.
func TestVSCodeExtensionUninstallRemovesOnlyItsOwnIndexEntry(t *testing.T) {
	t.Setenv("VSCODE_PORTABLE", "")
	home := t.TempDir()
	root := filepath.Join(home, "product-a")
	must(t, os.MkdirAll(root, 0o755))
	roots := []string{root}

	installer := newVSCodeExtensionEngine(t, home, roots, true)
	must(t, installer.wireVSCode())
	indexPath := filepath.Join(root, "extensions", "extensions.json")
	raw, err := os.ReadFile(indexPath)
	must(t, err)
	var entries []map[string]any
	must(t, json.Unmarshal(raw, &entries))
	entries = append(entries, map[string]any{
		"identifier":       map[string]any{"id": "foo.bar"},
		"version":          "1.2.3",
		"relativeLocation": "foo.bar-1.2.3",
		"location": map[string]any{
			"$mid":   float64(1),
			"path":   "/opt/foo/extensions/foo.bar-1.2.3",
			"scheme": "file",
		},
	})
	encoded, err := json.Marshal(entries)
	must(t, err)
	must(t, os.WriteFile(indexPath, encoded, 0o644))

	uninstaller := newVSCodeExtensionEngine(t, home, roots, false)
	uninstaller.options.Mode = ModeUninstall
	must(t, uninstaller.wireVSCode())

	got, err := os.ReadFile(indexPath)
	must(t, err)
	var after []map[string]any
	must(t, json.Unmarshal(got, &after))
	if len(after) != 1 {
		t.Fatalf("index entries after uninstall = %v, want only the foreign entry", after)
	}
	identifier, _ := after[0]["identifier"].(map[string]any)
	if id, _ := identifier["id"].(string); id != "foo.bar" {
		t.Fatalf("uninstall removed the wrong entry: %v", after)
	}
}

// TestInspectVSCodeSurvivesOneUnreadableSettingsFileAndReportsEveryOtherRow is a REGRESSION test for issue #24 F6.
func TestInspectVSCodeSurvivesOneUnreadableSettingsFileAndReportsEveryOtherRow(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores file permissions")
	}
	t.Setenv("VSCODE_PORTABLE", "")
	home := t.TempDir()

	readablePath := filepath.Join(home, "readable-product", "settings.json")
	unreadablePath := filepath.Join(home, "unreadable-product", "settings.json")
	for _, path := range []string{readablePath, unreadablePath} {
		must(t, os.MkdirAll(filepath.Dir(path), 0o755))
		// Each file carries the owned profile.
		must(t, os.WriteFile(
			path,
			[]byte(`{"terminal.integrated.profiles.linux":{"PFM":{"path":"/bin/zsh"}}}`),
			0o644,
		))
	}
	must(t, os.Chmod(unreadablePath, 0o000))
	t.Cleanup(func() {
		if err := os.Chmod(unreadablePath, 0o644); err != nil {
			t.Errorf("restore unreadable settings permissions: %v", err)
		}
	})

	installer := newVSCodeExtensionEngine(t, home, nil, true)
	ownership := map[string]vscodeOwnershipRecord{
		readablePath:   {Path: readablePath, Platform: "linux", ProfileOwned: true},
		unreadablePath: {Path: unreadablePath, Platform: "linux", ProfileOwned: true},
	}
	ownershipPath := filepath.Join(installer.managedRoot, vscodeOwnershipName)
	must(t, installer.writeVSCodeOwnership(ownershipPath, nil, ownership, nil, nil))

	report, err := InspectVSCode(home)
	if err != nil {
		t.Fatalf("InspectVSCode(%q) returned an error instead of a per-row unreadable status: %v", home, err)
	}
	if len(report.Settings) != 2 {
		t.Fatalf(
			"report.Settings has %d rows, want 2 (the readable row must survive the unreadable one): %+v",
			len(report.Settings),
			report.Settings,
		)
	}
	var sawReadable, sawUnreadable bool
	for _, status := range report.Settings {
		switch status.Path {
		case readablePath:
			sawReadable = true
			if status.Profile != "owned" {
				t.Fatalf("readable settings row Profile=%q, want %q", status.Profile, "owned")
			}
		case unreadablePath:
			sawUnreadable = true
			if status.Profile != "unreadable" {
				t.Fatalf("unreadable settings row Profile=%q, want %q", status.Profile, "unreadable")
			}
			if status.Error == "" {
				t.Fatal(
					"unreadable settings row carries no Error text — a read error must never render as bare absence",
				)
			}
		}
	}
	if !sawReadable || !sawUnreadable {
		t.Fatalf(
			"report.Settings missing a row: sawReadable=%v sawUnreadable=%v: %+v",
			sawReadable,
			sawUnreadable,
			report.Settings,
		)
	}
}

func TestInspectVSCodeClaudeEnvironment(t *testing.T) {
	for _, value := range []string{"", "primary"} {
		t.Run(value, func(t *testing.T) {
			home := t.TempDir()
			settings := filepath.Join(home, "settings.json")
			writeFixture(
				t,
				settings,
				`{"claudeCode.environmentVariables":[{"name":"CLAUDE_CONFIG_DIR","value":"`+value+`"}]}`,
			)
			writeVSCodeOwnershipFixture(
				t,
				home,
				vscodeOwnershipRecord{Path: settings, Platform: "linux", EnvOwned: true, EnvValue: value},
			)
			report, err := InspectVSCode(home)
			if err != nil || len(report.Settings) != 1 || report.Settings[0].ClaudeConfigDir != value ||
				!report.Settings[0].EnvOwned {
				t.Fatalf("report=%+v err=%v", report, err)
			}
		})
	}
}

func TestInspectVSCodeOwnedClaudeEnvironmentDuplicate(t *testing.T) {
	home := t.TempDir()
	settings := filepath.Join(home, "settings.json")
	primary := filepath.Join(home, "primary")
	writeFixture(
		t,
		settings,
		`{"claudeCode.environmentVariables":[{"name":"CLAUDE_CONFIG_DIR","value":"/op"},{"name":"CLAUDE_CONFIG_DIR","value":"`+primary+`"}]}`,
	)
	writeVSCodeOwnershipFixture(t, home, vscodeOwnershipRecord{
		Path: settings, Platform: "linux", EnvOwned: true, EnvValue: primary,
	})
	report, err := InspectVSCode(home)
	if err != nil || len(report.Settings) != 1 || report.Settings[0].ClaudeConfigDir != primary ||
		!report.Settings[0].EnvOwned {
		t.Fatalf("owned duplicate report=%+v err=%v", report, err)
	}
}

func TestInspectVSCodeMalformedClaudeEnvironment(t *testing.T) {
	home := t.TempDir()
	settings := filepath.Join(home, "settings.json")
	writeFixture(
		t,
		settings,
		`{"terminal.integrated.profiles.linux":{"PFM":{"path":"/bin/zsh"}},"terminal.integrated.defaultProfile.linux":"PFM","claudeCode.environmentVariables":{}}`,
	)
	writeVSCodeOwnershipFixture(t, home, vscodeOwnershipRecord{
		Path: settings, Platform: "linux", ProfileOwned: true,
	})
	report, err := InspectVSCode(home)
	if err != nil || len(report.Settings) != 1 {
		t.Fatalf("report=%+v err=%v", report, err)
	}
	status := report.Settings[0]
	want := "malformed VS Code settings: claudeCode.environmentVariables must be an array"
	if status.Profile != "owned" || status.Default != "PFM" || status.Error != "" || status.EnvError != want ||
		status.ClaudeConfigDir != "" {
		t.Fatalf("malformed environment status=%+v want owned profile/default and EnvError=%q", status, want)
	}
}
