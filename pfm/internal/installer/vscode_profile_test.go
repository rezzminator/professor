package installer

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
)

// TestVSCodeCanonicalProfileCarriesIconAndColourAndUpgradesTheIconlessShape pins issue #24 9c.
func TestVSCodeCanonicalProfileCarriesIconAndColourAndUpgradesTheIconlessShape(t *testing.T) {
	t.Parallel()
	home := vscodeLawHome(t)
	settings := filepath.Join(home, "settings.json")
	writeFixture(t, settings, `{
  "terminal.integrated.profiles.linux": {
    "PFM": {"path":"/bin/zsh","args":["-l"],"env":{"PFM_AUTO_OPEN":"pfm","CLAUDECODE":null,"CLAUDE_CODE_SESSION_ID":null,"CLAUDE_CODE_CHILD_SESSION":null,"TMUX":null,"TMUX_PANE":null}}
  },
  "terminal.integrated.defaultProfile.linux": "PFM"
}`)
	writeVSCodeOwnershipFixture(t, home, vscodeOwnershipRecord{
		Path: settings, Platform: "linux", ProfileOwned: true, DefaultOwned: true,
	})

	if _, err := Run(context.Background(), Options{
		MCPConfigPath: testConfigPath(t),
		Mode:          ModeApply, Home: home, Runner: &fakeRunner{}, Stdout: &bytes.Buffer{},
		vscodePlatform: "linux", vscodeSettingsPaths: []string{settings},
	}); err != nil {
		t.Fatal(err)
	}
	if got := readFixture(t, settings); got != vscodeCanonicalSettings {
		t.Fatalf(
			"owned icon-less canonical profile =\n%s\nwant the icon/colour upgrade\n%s",
			got,
			vscodeCanonicalSettings,
		)
	}

	ownershipPath := filepath.Join(home, ".local", "share", "pfm", "install", vscodeOwnershipName)
	owned, err := os.ReadFile(ownershipPath)
	must(t, err)
	var document vscodeOwnershipDocument
	must(t, json.Unmarshal(owned, &document))
	if len(document.Files) != 1 || !document.Files[0].ProfileOwned {
		t.Fatalf("ownership was not kept through the icon/colour upgrade: %#v", document)
	}

	// An operator edit after this upgrade still relinquishes, same as every other profile field.
	edited := strings.Replace(
		readFixture(t, settings),
		`"color": "terminal.ansiMagenta"`,
		`"color": "terminal.ansiGreen"`,
		1,
	)
	writeFixture(t, settings, edited)
	if _, err := Run(context.Background(), Options{
		MCPConfigPath: testConfigPath(t),
		Mode:          ModeApply, Home: home, Runner: &fakeRunner{}, Stdout: &bytes.Buffer{},
		vscodePlatform: "linux", vscodeSettingsPaths: []string{settings},
	}); err != nil {
		t.Fatal(err)
	}
	if afterEdit := readFixture(t, settings); afterEdit != edited {
		t.Fatalf("operator-edited profile was overwritten instead of relinquished:\n%s", afterEdit)
	}
}

func TestVSCodeProfileShapesPinned(t *testing.T) {
	t.Parallel()
	t.Run("canonical", func(t *testing.T) {
		want := map[string]any{"PFM_AUTO_OPEN": "pfm", "TMUX": nil, "TMUX_PANE": nil}
		for _, name := range claudelaunch.IdentityHygiene() {
			want[name] = nil
		}
		if len(claudelaunch.IdentityHygiene()) != 6 || !reflect.DeepEqual(vscodeProfile()["env"], want) {
			t.Fatalf("canonical env=%#v want %#v with six identity names", vscodeProfile()["env"], want)
		}
	})
	t.Run("legacy", func(t *testing.T) {
		literals := []string{
			`{"path":"/bin/zsh","args":["-l"],"env":{"CC_AUTO_OPEN":"pfm"}}`,
			`{"path":"/bin/zsh","args":["-l"],"env":{"PFM_AUTO_OPEN":"pfm"}}`,
			`{"path":"/bin/zsh","args":["-l"],"env":{"PFM_AUTO_OPEN":"pfm","TMUX":null,"TMUX_PANE":null,"CLAUDE_CODE_SESSION_ID":null,"CLAUDECODE":null,"CLAUDE_CODE_CHILD_SESSION":null}}`,
			`{"path":"/bin/zsh","args":["-l"],"env":{"PFM_AUTO_OPEN":"pfm","TMUX":null,"TMUX_PANE":null,"CLAUDE_CODE_SESSION_ID":null,"CLAUDECODE":null,"CLAUDE_CODE_CHILD_SESSION":null},"icon":"mortar-board","color":"terminal.ansiMagenta"}`,
			`{"path":"/bin/zsh","args":["-l"],"env":{"PFM_AUTO_OPEN":"pfm","TMUX":null,"TMUX_PANE":null,"CLAUDE_CODE_SESSION_ID":null,"CLAUDECODE":null,"CLAUDE_CODE_CHILD_SESSION":null,"CLAUDE_CONFIG_DIR":null,"CODEX_THREAD_ID":null},"icon":"mortar-board","color":"terminal.ansiMagenta"}`,
		}
		if len(vscodeLegacyProfiles) != len(literals) {
			t.Fatalf("legacy profiles=%d want %d", len(vscodeLegacyProfiles), len(literals))
		}
		for i, literal := range literals {
			var want map[string]any
			must(t, json.Unmarshal([]byte(literal), &want))
			if !reflect.DeepEqual(vscodeLegacyProfiles[i], want) {
				t.Errorf("legacy %d=%#v want %#v", i, vscodeLegacyProfiles[i], want)
			}
		}
	})
}

func TestVSCodeDevelopEraProfileUpgrade(t *testing.T) {
	for _, owned := range []bool{true, false} {
		name := "relinquished"
		if owned {
			name = "owned"
		}
		t.Run(name, func(t *testing.T) {
			home := vscodeLawHome(t)
			settings := filepath.Join(home, "settings.json")
			writeFixture(
				t,
				settings,
				`{"terminal.integrated.profiles.linux":{"PFM":{"path":"/bin/zsh","args":["-l"],"env":{"PFM_AUTO_OPEN":"pfm","TMUX":null,"TMUX_PANE":null,"CLAUDE_CODE_SESSION_ID":null,"CLAUDECODE":null,"CLAUDE_CODE_CHILD_SESSION":null,"CLAUDE_CONFIG_DIR":null,"CODEX_THREAD_ID":null},"icon":"mortar-board","color":"terminal.ansiMagenta"}},"terminal.integrated.defaultProfile.linux":"PFM"}`,
			)
			writeVSCodeOwnershipFixture(t, home, vscodeOwnershipRecord{
				Path: settings, Platform: "linux", ProfileOwned: owned, DefaultOwned: true,
			})
			if _, err := Run(context.Background(), Options{
				MCPConfigPath: testConfigPath(t), Mode: ModeApply, Home: home,
				Runner: &fakeRunner{}, Stdout: &bytes.Buffer{}, VSCode: !owned,
				PrimaryConfigDir: filepath.Join(home, "primary"),
				vscodePlatform:   "linux", vscodeSettingsPaths: []string{settings},
			}); err != nil {
				t.Fatalf("develop-era profile upgrade refused: %v", err)
			}
			doc, err := decodeJSONCObject([]byte(readFixture(t, settings)))
			must(t, err)
			if got := doc["terminal.integrated.profiles.linux"].(map[string]any)["PFM"]; !reflect.DeepEqual(
				got,
				vscodeProfile(),
			) {
				t.Fatalf("profile=%#v want canonical %#v", got, vscodeProfile())
			}
			ledger := readVSCodeLedgerFixture(t, managedRootForHome(home))
			if len(ledger.Files) != 1 || !ledger.Files[0].ProfileOwned || (!owned && !ledger.Files[0].EnvOwned) {
				t.Fatalf("profile/env ownership=%+v", ledger)
			}
		})
	}
}

// TestVSCodeReclaimsARelinquishedPostM8ProfileUnderVSCode pins the 2026-10-03 host.
func TestVSCodeReclaimsARelinquishedPostM8ProfileUnderVSCode(t *testing.T) {
	t.Parallel()
	home := vscodeLawHome(t)
	settings := filepath.Join(home, "settings.json")
	writeFixture(t, settings, `{
  "terminal.integrated.profiles.linux": {
    "PFM": {"path":"/bin/zsh","args":["-l"],"env":{"PFM_AUTO_OPEN":"pfm","TMUX":null,"TMUX_PANE":null,"CLAUDECODE":null,"CLAUDE_CODE_CHILD_SESSION":null,"CLAUDE_CODE_SESSION_ID":null},"icon":"mortar-board","color":"terminal.ansiMagenta"}
  },
  "terminal.integrated.defaultProfile.linux": "PFM"
}`)
	writeVSCodeOwnershipFixture(t, home, vscodeOwnershipRecord{
		Path: settings, Platform: "linux", ProfileOwned: false, DefaultOwned: true,
	})
	primary := filepath.Join(home, "primary")

	var output bytes.Buffer
	if _, err := Run(context.Background(), Options{
		MCPConfigPath: testConfigPath(t),
		Mode:          ModeApply, Home: home, Runner: &fakeRunner{}, Stdout: &output, VSCode: true,
		PrimaryConfigDir: primary,
		vscodePlatform:   "linux", vscodeSettingsPaths: []string{settings},
	}); err != nil {
		t.Fatalf("--vscode refused pfm's own relinquished profile: %v\n%s", err, output.String())
	}

	document, err := decodeJSONCObject([]byte(readFixture(t, settings)))
	must(t, err)
	profiles, _ := document["terminal.integrated.profiles.linux"].(map[string]any)
	canonicalRaw, err := json.Marshal(vscodeProfile())
	must(t, err)
	var canonical any
	must(t, json.Unmarshal(canonicalRaw, &canonical))
	if !reflect.DeepEqual(profiles[vscodeProfileName], canonical) {
		t.Fatalf("profile not rewritten to canonical:\ngot  %#v\nwant %#v", profiles[vscodeProfileName], canonical)
	}
	env, _ := document[vscodeEnvironmentKey].([]any)
	wrote := false
	for _, entry := range env {
		if item, ok := entry.(map[string]any); ok && item["name"] == "CLAUDE_CONFIG_DIR" && item["value"] == primary {
			wrote = true
		}
	}
	if !wrote {
		t.Fatalf("CLAUDE_CONFIG_DIR=%s not written: %#v", primary, document[vscodeEnvironmentKey])
	}
	ledger := readVSCodeLedgerFixture(t, filepath.Join(home, ".local", "share", "pfm", "install"))
	if len(ledger.Files) != 1 || !ledger.Files[0].ProfileOwned || !ledger.Files[0].EnvOwned {
		t.Fatalf("profile and env not owned after reclaim: %+v", ledger)
	}
}
