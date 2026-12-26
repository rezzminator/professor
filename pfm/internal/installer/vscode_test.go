package installer

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestVSCodeTerminalProfileIsPreviewedMergedIdempotentAndReversed(t *testing.T) {
	t.Parallel()
	host := vscodeHost(t)
	settings := host.path(".config", "Code", "User", "settings.json")
	original := `{
  // operator comment must survive PFM's merge
  "editor.fontSize": 16,
  "terminal.integrated.profiles.linux": {
    // existing profiles belong to the operator
    "zsh": {"path": "/bin/zsh"},
  },
  "terminal.integrated.defaultProfile.linux": "zsh",
}
`
	writeFixture(t, settings, original)
	operator := []string{
		"// operator comment must survive PFM's merge", "// existing profiles belong to the operator",
		`"zsh": {"path": "/bin/zsh"}`,
	}

	report, preview, err := host.run(ModeDryRun, vscodeOn(settings))
	if err != nil || report.Changed == 0 {
		t.Fatalf("preview report=%#v err=%v\n%s", report, err, preview)
	}
	wantContains(t, preview, "merge VS Code PFM terminal profile "+settings)
	wantContent(t, settings, original)

	host.mustRun(ModeApply, vscodeOn(settings))
	merged := readFixture(t, settings)
	wantContains(t, merged, operator...)
	// The terminal-persistence keys: tmux is the chat's survival layer, the tab only a view — persistence
	// reconnects the view across a reload, revive stays "never" so a dead server does not spawn one live picker
	// per tab, and the exit alert / port-forward keys stay off (see vscodeOwnershipRecord.ScalarOwned).
	wantContains(t, merged, `"PFM":`, `"PFM_AUTO_OPEN": "pfm"`, `"terminal.integrated.defaultProfile.linux": "PFM"`,
		`"terminal.integrated.enablePersistentSessions": true`,
		`"terminal.integrated.persistentSessionReviveProcess": "never"`,
		`"terminal.integrated.showExitAlert": false`, `"remote.autoForwardPorts": false`)
	decodeSettings(t, settings)

	// The ownership ledger keeps updates reconciled without --vscode.
	report, _, err = host.run(ModeApply, vscodeOn(settings), noOptIn)
	if err != nil || report.Changed != 0 {
		t.Fatalf("second apply report=%#v err=%v", report, err)
	}
	wantContent(t, settings, merged)

	host.mustRun(ModeUninstall, vscodeOn(settings), noOptIn)
	restored := readFixture(t, settings)
	wantContains(t, restored, operator...)
	wantContains(t, restored, `"terminal.integrated.defaultProfile.linux": "zsh"`)
	wantLacks(t, restored, `"PFM"`, "PFM_AUTO_OPEN", "enablePersistentSessions", "persistentSessionReviveProcess",
		"terminal.integrated.showExitAlert", "remote.autoForwardPorts")
	wantGone(t, host.path(".local", "share", "pfm", "install", vscodeOwnershipName))
}

func TestVSCodeTerminalProfileRefusesAnOperatorProfileWithTheSameName(t *testing.T) {
	t.Parallel()
	host := newInstallHost(t)
	settings := host.path("settings.json")
	original := `{"terminal.integrated.profiles.linux":{"PFM":{"path":"/operator/shell"}}}`
	writeFixture(t, settings, original)
	_, _, err := host.run(ModeDryRun, vscodeOn(settings))
	if err == nil || !strings.Contains(err.Error(), `profile "PFM" already exists and is not PFM-owned`) {
		t.Fatalf("error=%v, want an exact-name profile conflict", err)
	}
	wantContent(t, settings, original)
}

func TestVSCodeUninstallPreservesAnOperatorOverrideAfterInstall(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		key                 string
		installed, override any
	}{
		{"terminal.integrated.defaultProfile.linux", "PFM", "bash"},
		{"terminal.integrated.showExitAlert", false, true},
	} {
		host := vscodeHost(t)
		settings := host.path("settings.json")
		writeFixture(t, settings, `{}`)
		host.mustRun(ModeApply, vscodeOn(settings))
		if got := decodeSettings(t, settings)[tc.key]; got != tc.installed {
			t.Fatalf("install set %s = %v, want %v", tc.key, got, tc.installed)
		}
		value, err := json.Marshal(tc.override)
		must(t, err)
		overridden, err := setJSONCProperty([]byte(readFixture(t, settings)), 0, tc.key, value)
		must(t, err)
		writeFixture(t, settings, string(overridden))
		host.mustRun(ModeUninstall, vscodeOn(settings), noOptIn)
		got, want := decodeSettings(t, settings), map[string]any{tc.key: tc.override}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("uninstall left %v, want the operator's %v", got, want)
		}
	}
}

// decodeSettings reads a VS Code settings file as the JSONC object it is.
func decodeSettings(t *testing.T, path string) map[string]any {
	t.Helper()
	object, err := decodeJSONCObject([]byte(readFixture(t, path)))
	if err != nil {
		t.Fatalf("%s does not parse as JSONC: %v", path, err)
	}
	return object
}

func TestVSCodeUninstallRemovesASettingsFilePFMCreated(t *testing.T) {
	t.Parallel()
	host := vscodeHost(t)
	settings := host.path(".config", "Code", "User", "settings.json")
	host.mustRun(ModeApply, vscodeOn(settings))
	wantPresent(t, settings)
	host.mustRun(ModeUninstall, vscodeOn(settings), noOptIn)
	wantGone(t, settings)
	if backups, _ := filepath.Glob(settings + ".pre-professor-*"); len(backups) != 0 {
		t.Fatalf("uninstall backed up an installer-created settings file: %v", backups)
	}
}

func TestVSCodeDarwinUsesTheOSXTerminalKeysAndUserSettingsPath(t *testing.T) {
	t.Parallel()
	host := vscodeHost(t)
	settings := host.path("Library", "Application Support", "Code", "User", "settings.json")
	paths := (&engine{options: Options{Home: host.Home, vscodePlatform: vscodePlatformOSX}}).vscodeSettingsPaths()
	if len(paths) != 1 || paths[0] != settings {
		t.Fatalf("darwin settings paths=%q, want %q", paths, settings)
	}
	host.mustRun(ModeApply, vscodeOn(settings), func(o *Options) { o.vscodePlatform = vscodePlatformOSX })
	got := readFixture(t, settings)
	wantContains(t, got, `"terminal.integrated.profiles.osx"`, `"terminal.integrated.defaultProfile.osx": "PFM"`)
	wantLacks(t, got, "profiles.linux", "defaultProfile.linux")
}

func TestVSCodeNewPathUsesLivePlatformNotAnOlderRecordsPlatform(t *testing.T) {
	t.Parallel()
	home := vscodeLawHome(t)
	managed := filepath.Join(home, ".local", "share", "pfm", "install")
	oldPath := filepath.Join(home, "a-old-settings.json")
	newPath := filepath.Join(home, "z-new-settings.json")
	profile, err := json.Marshal(vscodeProfile())
	must(t, err)
	writeFixture(t, oldPath, `{"terminal.integrated.profiles.osx":{"PFM":`+string(profile)+
		`},"terminal.integrated.defaultProfile.osx":"PFM"}`)
	writeJSONFile(t, filepath.Join(managed, vscodeOwnershipName), vscodeOwnershipDocument{
		Version: vscodeOwnershipVersion, Files: []vscodeOwnershipRecord{{
			Path: oldPath, Platform: "osx", ProfileOwned: true, DefaultOwned: true,
		}},
	})
	writeFixture(t, newPath, `{}`)
	installer := engine{
		options: Options{
			MCPConfigPath: testConfigPath(t), Mode: ModeApply, Home: home, VSCode: true, Stdout: &bytes.Buffer{},
			vscodePlatform: "linux", vscodeSettingsPaths: []string{newPath},
		},
		apply: true, managedRoot: managed, stamp: "fixture",
	}
	must(t, installer.wireVSCode())
	got, want := slices.Sorted(maps.Keys(decodeSettings(t, newPath))), []string{
		"remote.autoForwardPorts", "terminal.integrated.defaultProfile.linux",
		"terminal.integrated.enablePersistentSessions", "terminal.integrated.persistentSessionReviveProcess",
		"terminal.integrated.profiles.linux", "terminal.integrated.showExitAlert",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("new VS Code path keys = %q\nwant %q", got, want)
	}
}

func TestVSCodeEditedProfileSurvivesUninstallAndDoesNotBlockReinstall(t *testing.T) {
	t.Parallel()
	host := vscodeHost(t)
	settings := host.path("settings.json")
	writeFixture(t, settings, `{}`)
	host.mustRun(ModeApply, vscodeOn(settings))
	writeFixture(t, settings,
		strings.Replace(readFixture(t, settings), `"path": "/bin/zsh"`, `"path": "/operator/zsh"`, 1))
	host.mustRun(ModeUninstall, vscodeOn(settings), noOptIn)
	wantOutputLines(t, readFixture(t, settings), []string{`      "path": "/operator/zsh"`},
		"/operator/zsh", "defaultProfile")
	// The recovery ownership stays for the edited profile, and a reinstall goes through.
	wantPresent(t, host.path(".local", "share", "pfm", "install", vscodeOwnershipName))
	host.mustRun(ModeApply, vscodeOn(settings))
	wantOutputLines(t, readFixture(t, settings), []string{
		`      "path": "/operator/zsh"`, `  "terminal.integrated.defaultProfile.linux": "PFM"`,
	}, "/operator/zsh", "defaultProfile")
}

func TestMalformedVSCodeSettingsSkipsVisiblyWithoutBlockingInstall(t *testing.T) {
	t.Parallel()
	host := newInstallHost(t)
	recordFixtureSourceRepo(t, host.Home, writeVSCodeLawFixture(t, t.TempDir()))
	settings := host.path("settings.json")
	writeFixture(t, settings, "{broken\n")
	output := host.mustRun(ModeApply, vscodeOn(settings))
	wantContains(t, output, "skip", "VS Code", "decode")
	wantPresent(t, host.path(".zshrc"))
	wantContent(t, settings, "{broken\n")
}

// realMalformedVSCodeSettings is a byte-for-byte copy of the live ~/.vscode-server/data/Machine/settings.json backup
// taken on devbox 2026-09-03 (settings.json.bak-20260903, 1733 bytes).
const realMalformedVSCodeSettings = `{
  "terminal.integrated.profiles.linux": {
    "bash": {
      "path": "/usr/bin/bash"
    },
    "zsh": {
      "path": "/usr/bin/zsh"
    },
    "tmux": {
      "path": "/usr/local/bin/tmux",
      "icon": "terminal-tmux"
    },
    "tmux + claude": {
      "path": "/usr/bin/zsh",
      "env": {
        "VSCODE_AUTO_CC": "1"
      }
    },
    "devbox-2 (tmux)": {
      "path": "/usr/local/bin/tmux",
      "args": [
        "-L",
        "vscode",
        "new-session",
        "-A",
        "-s",
        "main"
      ],
      "icon": "server-environment"
    },
    "devbox-2 (zsh)": {
      "path": "/usr/bin/zsh",
      "icon": "terminal"
    },
    "vsct": {
      "path": "/opt/ops/scripts/vsct.sh",
      "icon": "server-process",
      "env": {
        "VSCODE_AUTO_CC": "1"
      }
    },
    "devbox (tmux)": {
      "path": "/usr/local/bin/tmux",
      "args": [
        "-L",
        "vscode",
        "new-session",
        "-A",
        "-s",
        "main"
      ],
      "icon": "server-environment"
    },
    "devbox (zsh)": {
      "path": "/usr/bin/zsh",
      "icon": "terminal"
    }
  ,
    "PFM": {
      "args": [
        "-l"
      ],
      "env": {
		"PFM_AUTO_OPEN": "pfm"
      },
      "path": "/bin/zsh"
    },
  },
  "terminal.integrated.defaultProfile.linux": "PFM",
  "terminal.integrated.automationProfile.linux": {
    "path": "/usr/bin/zsh"
  },
  "terminal.integrated.tabs.title": "${sequence}",
  "remote.autoForwardPorts": false,
  "terminal.integrated.enablePersistentSessions": true,
  "terminal.integrated.persistentSessionReviveProcess": "never",
  "terminal.integrated.persistentSessionScrollback": 2000,
  "terminal.integrated.showExitAlert": false
}
`

// The trailing-comma tolerance of decodeJSONCObject against the actual file that tripped
// errMalformedVSCodeSettings, not a synthetic stand-in.
func TestVSCodeMergeToleratesTheRealMalformedTrailingCommaFile(t *testing.T) {
	t.Parallel()
	host := vscodeHost(t)
	settings := host.path("settings.json")
	writeFixture(t, settings, realMalformedVSCodeSettings)
	wantOutputLines(t, host.mustRun(ModeApply, vscodeOn(settings)), nil, "VS Code settings skipped")
	// The merge adds pfm's keys and keeps the operator's own untouched.
	settingsKeys := []string{
		"remote.autoForwardPorts", "terminal.integrated.automationProfile.linux",
		"terminal.integrated.defaultProfile.linux", "terminal.integrated.enablePersistentSessions",
		"terminal.integrated.persistentSessionReviveProcess", "terminal.integrated.persistentSessionScrollback",
		"terminal.integrated.profiles.linux", "terminal.integrated.showExitAlert", "terminal.integrated.tabs.title",
	}
	got := decodeSettings(t, settings)
	if keys := slices.Sorted(maps.Keys(got)); !slices.Equal(keys, settingsKeys) {
		t.Fatalf("merged keys = %q\nwant %q", keys, settingsKeys)
	}
	profiles, _ := got["terminal.integrated.profiles.linux"].(map[string]any)
	wantProfiles := []string{
		"PFM", "bash", "devbox (tmux)", "devbox (zsh)", "devbox-2 (tmux)", "devbox-2 (zsh)", "tmux", "tmux + claude",
		"vsct", "zsh",
	}
	if keys := slices.Sorted(maps.Keys(profiles)); !slices.Equal(keys, wantProfiles) {
		t.Fatalf("merged profiles = %q\nwant %q: PFM beside every profile of the operator's", keys, wantProfiles)
	}
	for key, want := range map[string]any{
		"terminal.integrated.defaultProfile.linux": "PFM", "terminal.integrated.enablePersistentSessions": true,
		"terminal.integrated.persistentSessionReviveProcess": "never", "terminal.integrated.showExitAlert": false,
		"remote.autoForwardPorts": false, "terminal.integrated.tabs.title": "${sequence}",
		"terminal.integrated.persistentSessionScrollback": float64(2000),
	} {
		if got[key] != want {
			t.Errorf("merged %s = %v, want %v", key, got[key], want)
		}
	}
}

// The insert-shaped twin of the fixture above.
func TestVSCodeMergeWritesStrictJSONIntoTheMalformedProfilesObject(t *testing.T) {
	t.Parallel()
	host := vscodeHost(t)
	settings := host.path("settings.json")
	withoutPFM := strings.Replace(realMalformedVSCodeSettings, `    "PFM": {
      "args": [
        "-l"
      ],
      "env": {
		"PFM_AUTO_OPEN": "pfm"
      },
      "path": "/bin/zsh"
    },
`, "", 1)
	if withoutPFM == realMalformedVSCodeSettings {
		t.Fatal("fixture setup did not find the PFM block to strip — the constant above drifted")
	}
	writeFixture(t, settings, withoutPFM)
	wantLacks(t, host.mustRun(ModeApply, vscodeOn(settings)), "VS Code settings skipped")
	got := readFixture(t, settings)
	var strict map[string]any
	if err := json.Unmarshal([]byte(got), &strict); err != nil {
		t.Fatalf("result is not valid strict JSON: %v\n%s", err, got)
	}
	wantContains(t, got, `"PFM":`, `"PFM_AUTO_OPEN": "pfm"`, `"bash": {`, `"devbox (zsh)": {`)
}

func TestVSCodeMergePreservesExistingSettingsMode(t *testing.T) {
	t.Parallel()
	host := vscodeHost(t)
	settings := host.path("settings.json")
	writeFixture(t, settings, `{}`)
	must(t, os.Chmod(settings, 0o644))
	host.mustRun(ModeApply, vscodeOn(settings))
	info, err := os.Stat(settings)
	must(t, err)
	if got := info.Mode().Perm(); got != 0o644 {
		t.Fatalf("VS Code merge changed settings mode to %o, want 644", got)
	}
}

func TestVSCodeClaudeEnvironmentOwnership(t *testing.T) {
	for _, initial := range []string{`{}`, `{"claudeCode.environmentVariables":[]}`, `{"claudeCode.environmentVariables":[{"name":"OTHER","value":"kept"},{"name":"CLAUDE_CONFIG_DIR","value":"previous"},{"name":"LAST","value":"last"}]}`} {
		t.Run(initial, func(t *testing.T) {
			home := t.TempDir()
			settings := filepath.Join(home, "User", "settings.json")
			machine := filepath.Join(home, "Machine", "settings.json")
			inst := newVSCodeExtensionEngine(t, home, nil, true)
			inst.options.PrimaryConfigDir = filepath.Join(home, "primary")
			inst.options.vscodeSettingsPaths = []string{settings, machine}
			for _, path := range inst.options.vscodeSettingsPaths {
				writeFixture(t, path, initial)
			}
			must(t, inst.wireVSCode())
			for _, path := range inst.options.vscodeSettingsPaths {
				doc, err := decodeJSONCObject([]byte(readFixture(t, path)))
				must(t, err)
				env, ok := doc["claudeCode.environmentVariables"].([]any)
				if !ok {
					t.Fatalf("environment missing: %v", doc)
				}
				if len(env) == 0 {
					t.Fatalf("environment empty: %v", doc)
				}
				index := 0
				if strings.Contains(initial, "OTHER") {
					index = 1
					if env[0].(map[string]any)["value"] != "kept" || env[2].(map[string]any)["value"] != "last" {
						t.Fatalf("order changed: %v", env)
					}
				}
				if env[index].(map[string]any)["value"] != inst.options.PrimaryConfigDir {
					t.Fatalf("env=%v", env)
				}
			}
			ledger := readVSCodeLedgerFixture(t, inst.managedRoot)
			if len(ledger.Files) != 2 || !ledger.Files[0].EnvOwned {
				t.Fatalf("ownership=%+v", ledger)
			}
			inst.options.PrimaryConfigDir = filepath.Join(home, "next")
			inst.options.VSCode = false
			must(t, inst.wireVSCode())
			if !strings.Contains(readFixture(t, settings), inst.options.PrimaryConfigDir) {
				t.Fatal("primary not updated")
			}
			inst.options.Mode = ModeUninstall
			must(t, inst.wireVSCode())
			for _, path := range []string{settings, machine} {
				got, err := decodeJSONCObject([]byte(readFixture(t, path)))
				must(t, err)
				want, _ := decodeJSONCObject([]byte(initial))
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("restored=%v want %v", got, want)
				}
			}
		})
	}
}

func TestVSCodeClaudeEnvironmentOperatorEdit(t *testing.T) {
	for _, edit := range []string{`[{"name":"CLAUDE_CONFIG_DIR","value":"operator"}]`, `[]`} {
		t.Run(edit, func(t *testing.T) {
			inst, settings := envEngine(t, `{}`, true)
			home := inst.options.Home
			must(t, inst.wireVSCode())
			raw, err := setJSONCProperty([]byte(readFixture(t, settings)), 0, vscodeEnvironmentKey, []byte(edit))
			must(t, err)
			writeFixture(t, settings, string(raw))
			inst.options.PrimaryConfigDir = filepath.Join(home, "next")
			inst.options.VSCode = false
			for i := 0; i < 2; i++ {
				must(t, inst.wireVSCode())
				if got := readFixture(t, settings); got != string(raw) {
					t.Fatalf("operator edit changed on run %d: %s", i, got)
				}
				ledger := readVSCodeLedgerFixture(t, inst.managedRoot)
				for _, record := range ledger.Files {
					if record.EnvOwned {
						t.Fatalf("ownership not dropped: %+v", record)
					}
				}
			}
			inst.options.Mode = ModeUninstall
			must(t, inst.wireVSCode())
			doc, _ := decodeJSONCObject([]byte(readFixture(t, settings)))
			var want any
			_ = json.Unmarshal([]byte(edit), &want)
			if !reflect.DeepEqual(doc["claudeCode.environmentVariables"], want) {
				t.Fatal(doc)
			}
		})
	}
}

func TestVSCodeClaudeEnvironmentMalformed(t *testing.T) {
	for _, env := range []string{`{}`, `null`, `[1]`, `[{"name":"OTHER"}]`, `[{"name":3,"value":"x"}]`, `[{"name":"OTHER","value":3}]`} {
		t.Run(env, func(t *testing.T) {
			inst, settings := envEngine(t, `{"claudeCode.environmentVariables":`+env+`}`, true)
			must(t, inst.wireVSCode())
			doc, err := decodeJSONCObject([]byte(readFixture(t, settings)))
			var want any
			must(t, json.Unmarshal([]byte(env), &want))
			if err != nil || !reflect.DeepEqual(doc[vscodeEnvironmentKey], want) {
				t.Fatalf("env=%#v want %#v err=%v", doc[vscodeEnvironmentKey], want, err)
			}
			profiles, _ := doc["terminal.integrated.profiles.linux"].(map[string]any)
			if !reflect.DeepEqual(profiles["PFM"], vscodeProfile()) ||
				doc["terminal.integrated.defaultProfile.linux"] != "PFM" {
				t.Fatalf("malformed env stopped profile/default upkeep: %#v", doc)
			}
			for _, key := range vscodeScalarKeys {
				if doc[key] != vscodeScalarValue(key) {
					t.Errorf("scalar %s=%v want %v", key, doc[key], vscodeScalarValue(key))
				}
			}
			for _, record := range readVSCodeLedgerFixture(t, inst.managedRoot).Files {
				if record.EnvOwned {
					t.Fatalf("malformed environment owned: %+v", record)
				}
			}
			reason := "claudeCode.environmentVariables must be an array"
			switch env {
			case `[1]`:
				reason = "claudeCode.environmentVariables element 0 must be an object"
			case `[{"name":"OTHER"}]`, `[{"name":3,"value":"x"}]`, `[{"name":"OTHER","value":3}]`:
				reason = "claudeCode.environmentVariables element 0 requires string name and value"
			}
			line := "  skip    VS Code Claude environment skipped " + settings + ": malformed VS Code settings: " + reason + "\n"
			if strings.Count(inst.options.Stdout.(*bytes.Buffer).String(), line) != 1 {
				t.Fatalf("missing %q: %s", line, inst.options.Stdout)
			}
		})
	}
}

func TestVSCodeClaudeEnvironmentReclaim(t *testing.T) {
	for _, tc := range []struct {
		name         string
		optIn, owned bool
	}{
		{"relinquished --vscode", true, false},
		{"relinquished no --vscode", false, false},
		{"owned edited --vscode", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inst, settings := envEngine(t, "", tc.optIn)
			home := inst.options.Home
			record := vscodeOwnershipRecord{Path: settings, Platform: "linux", EnvValue: "/old"}
			value := "/op"
			if tc.owned {
				writeFixture(t, settings, `{}`)
				must(t, inst.wireVSCode())
				record = readVSCodeLedgerFixture(t, inst.managedRoot).Files[0]
				inst.options.PrimaryConfigDir = filepath.Join(home, "next")
				value = "operator"
			}
			initial := `{"claudeCode.environmentVariables":[{"name":"CLAUDE_CONFIG_DIR","value":"` + value + `"}]}`
			if tc.owned {
				env := []byte(`[{"name":"CLAUDE_CONFIG_DIR","value":"operator"}]`)
				raw, err := setJSONCProperty([]byte(readFixture(t, settings)), 0, vscodeEnvironmentKey, env)
				must(t, err)
				initial = string(raw)
			}
			writeFixture(t, settings, initial)
			writeVSCodeOwnershipFixture(t, home, record)
			must(t, inst.wireVSCode())
			ledger := readVSCodeLedgerFixture(t, inst.managedRoot)
			if len(ledger.Files) != 1 {
				t.Fatalf("ledger=%+v", ledger)
			}
			got := ledger.Files[0]
			if !tc.optIn {
				if readFixture(t, settings) != initial || !reflect.DeepEqual(got, record) {
					t.Fatalf("relinquished settings/record changed: %+v", got)
				}
				return
			}
			primary := inst.options.PrimaryConfigDir
			if !got.EnvOwned || got.EnvValue != primary || !got.HadEnv || got.PreviousEnv != value ||
				got.EnvKeyAdded {
				t.Fatalf("ownership=%+v want previous=%s primary=%s", got, value, primary)
			}
			report, err := InspectVSCode(home)
			rows := report.Settings
			if err != nil || len(rows) != 1 || rows[0].ClaudeConfigDir != primary || !rows[0].EnvOwned ||
				rows[0].EnvRelinquished {
				t.Fatalf("reclaimed inspection=%+v err=%v", report, err)
			}
			inst.options.Mode = ModeUninstall
			must(t, inst.wireVSCode())
			doc, err := decodeJSONCObject([]byte(readFixture(t, settings)))
			want := []any{map[string]any{"name": claudeConfigDirEnv, "value": value}}
			if err != nil || !reflect.DeepEqual(doc[vscodeEnvironmentKey], want) {
				t.Fatalf("restored env=%#v want %#v err=%v", doc[vscodeEnvironmentKey], want, err)
			}
		})
	}
}

func TestVSCodeClaudeEnvironmentDuplicates(t *testing.T) {
	for name, owned := range map[string]bool{"owned": true, "unowned": false} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			settings := filepath.Join(home, "settings.json")
			inst := newVSCodeExtensionEngine(t, home, nil, !owned)
			inst.options.PrimaryConfigDir = filepath.Join(home, "next")
			inst.options.vscodeSettingsPaths = []string{settings}
			first, second := "/a", "/b"
			if owned {
				first, second = "/op", filepath.Join(home, "primary")
				record := vscodeOwnershipRecord{Path: settings, Platform: "linux", EnvOwned: true, EnvValue: second}
				writeVSCodeOwnershipFixture(t, home, record)
			}
			initial := `{"claudeCode.environmentVariables":[{"name":"CLAUDE_CONFIG_DIR","value":"` + first + `"},{"name":"CLAUDE_CONFIG_DIR","value":"` + second + `"}]}`
			writeFixture(t, settings, initial)
			must(t, inst.wireVSCode())
			if owned {
				second = inst.options.PrimaryConfigDir
			} else {
				first = inst.options.PrimaryConfigDir
			}
			want := []any{
				map[string]any{"name": claudeConfigDirEnv, "value": first},
				map[string]any{"name": claudeConfigDirEnv, "value": second},
			}
			doc, err := decodeJSONCObject([]byte(readFixture(t, settings)))
			if err != nil || !reflect.DeepEqual(doc[vscodeEnvironmentKey], want) {
				t.Fatalf("duplicates=%#v want %#v err=%v", doc[vscodeEnvironmentKey], want, err)
			}
			ledger := readVSCodeLedgerFixture(t, inst.managedRoot)
			if len(ledger.Files) != 1 || !ledger.Files[0].EnvOwned {
				t.Fatalf("duplicate ownership=%+v", ledger)
			}
			if owned {
				inst.options.Mode = ModeUninstall
				must(t, inst.wireVSCode())
				doc, err = decodeJSONCObject([]byte(readFixture(t, settings)))
				if err != nil || !reflect.DeepEqual(doc[vscodeEnvironmentKey], want[:1]) {
					t.Fatalf("duplicate uninstall=%#v want %#v err=%v", doc[vscodeEnvironmentKey], want[:1], err)
				}
			}
		})
	}
}

func TestVSCodeMalformedEnvironmentProfileUpgrade(t *testing.T) {
	for name, owned := range map[string]bool{"owned": true, "untouched": false} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			settings := filepath.Join(home, "settings.json")
			inst := newVSCodeExtensionEngine(t, home, nil, false)
			inst.options.vscodeSettingsPaths = []string{settings}
			record := vscodeOwnershipRecord{Path: settings, Platform: "linux", ProfileOwned: true, EnvOwned: owned}
			if owned {
				record.EnvValue = "/x"
			}
			writeVSCodeOwnershipFixture(t, home, record)
			initial := `{"claudeCode.environmentVariables":{},"terminal.integrated.profiles.linux":{"PFM":{"path":"/bin/zsh","args":["-l"],"env":{"PFM_AUTO_OPEN":"pfm","TMUX":null,"TMUX_PANE":null,"CLAUDE_CODE_SESSION_ID":null,"CLAUDECODE":null,"CLAUDE_CODE_CHILD_SESSION":null}}}}`
			writeFixture(t, settings, initial)
			must(t, inst.wireVSCode())
			doc, err := decodeJSONCObject([]byte(readFixture(t, settings)))
			must(t, err)
			if !reflect.DeepEqual(doc[vscodeEnvironmentKey], map[string]any{}) ||
				!reflect.DeepEqual(doc["terminal.integrated.profiles.linux"].(map[string]any)["PFM"], vscodeProfile()) {
				t.Fatalf("malformed env stopped profile upgrade or changed: %#v", doc)
			}
			ledger := readVSCodeLedgerFixture(t, inst.managedRoot)
			if len(ledger.Files) != 1 || !reflect.DeepEqual(ledger.Files[0], record) {
				t.Fatalf("env fields changed: %+v", ledger)
			}
			line := "  skip    VS Code Claude environment skipped " + settings + ": malformed VS Code settings: claudeCode.environmentVariables must be an array\n"
			output := inst.options.Stdout.(*bytes.Buffer).String()
			if (owned && strings.Count(output, line) != 1) ||
				(!owned && strings.Contains(output, "skipped "+settings)) {
				t.Fatalf("skip output=%q want owned=%v", output, owned)
			}
		})
	}
}

func TestVSCodeClaudeEnvironmentRequiresOptInOrOwnership(t *testing.T) {
	inst, settings := envEngine(t, `{"editor.fontSize":17}`, false)
	must(t, inst.wireVSCode())
	wantContent(t, settings, `{"editor.fontSize":17}`)
}
