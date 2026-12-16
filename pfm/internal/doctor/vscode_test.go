package doctor

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/usagehook"
)

// TestDoctorReportsEachVSCodeProductLinkAndIndexState pins issue #24 9b: no
// doctor row covered the VS Code wiring at all, so 9a's link-without-index
// registration was invisible to `pfm doctor`. A jail ledger recording two
// product links — one whose product index already registers pfm's entry,
// one whose index is a bare empty array — must produce two rows and count
// exactly the MISSING one as a warning; a host with no ledger at all reports
// "not managed" and adds no warning.
func TestDoctorReportsEachVSCodeProductLinkAndIndexState(t *testing.T) {
	home := t.TempDir()
	managedRoot := filepath.Join(home, ".local", "share", "pfm", "install")
	source := filepath.Join(managedRoot, "vscode", "professor")
	if err := os.MkdirAll(source, 0o755); err != nil {
		t.Fatal(err)
	}

	rootRegistered := filepath.Join(home, "product-registered")
	rootMissing := filepath.Join(home, "product-missing")
	targetRegistered := filepath.Join(rootRegistered, "extensions", "professor")
	targetMissing := filepath.Join(rootMissing, "extensions", "professor")
	for _, target := range []string{targetRegistered, targetMissing} {
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(source, target); err != nil {
			t.Fatal(err)
		}
	}

	registeredIndex := filepath.Join(filepath.Dir(targetRegistered), "extensions.json")
	entry := map[string]any{
		"identifier":       map[string]any{"id": "professor.professor"},
		"version":          "0.1.0",
		"relativeLocation": "professor",
		"location":         map[string]any{"$mid": 1, "path": targetRegistered, "scheme": "file"},
	}
	encodedIndex, err := json.Marshal([]map[string]any{entry})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(registeredIndex, encodedIndex, 0o644); err != nil {
		t.Fatal(err)
	}
	missingIndex := filepath.Join(filepath.Dir(targetMissing), "extensions.json")
	if err := os.WriteFile(missingIndex, []byte("[]"), 0o644); err != nil {
		t.Fatal(err)
	}

	ledger := map[string]any{"version": 1, "extensions": []string{targetRegistered, targetMissing}}
	encodedLedger, err := json.Marshal(ledger)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(managedRoot, "vscode-ownership.json"), encodedLedger, 0o600); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	warnings := printVSCodeDoctor(&out, home, "", &paths.MapEnv{}, warningFilter{})
	output := out.String()
	rows := 0
	for _, line := range strings.Split(output, "\n") {
		if strings.HasPrefix(line, "doctor: vscode product=") {
			rows++
		}
	}
	if rows != 2 {
		t.Fatalf("vscode product rows = %d, want 2:\n%s", rows, output)
	}
	if !strings.Contains(output, "product="+rootRegistered+" link=ok index=registered") {
		t.Fatalf("registered product row missing or wrong:\n%s", output)
	}
	if !strings.Contains(output, "product="+rootMissing+" link=ok index=MISSING") {
		t.Fatalf("missing-index product row missing or wrong:\n%s", output)
	}
	if warnings != 1 {
		t.Fatalf("warnings = %d, want 1 (only the MISSING product):\n%s", warnings, output)
	}

	var absent bytes.Buffer
	absentWarnings := printVSCodeDoctor(&absent, t.TempDir(), "", &paths.MapEnv{}, warningFilter{})
	if absent.String() != "doctor: vscode not managed (pfm install --vscode never ran; no VS Code install found)\n" {
		t.Fatalf("ledger-absent host without VS Code did not report not-managed:\n%s", absent.String())
	}
	if absentWarnings != 0 {
		t.Fatalf("ledger-absent host warnings = %d, want 0", absentWarnings)
	}

	// A host with VS Code Server installed and no ledger: the extension is
	// missing from an editor the user has, a warning naming the flag.
	vscodeHost := t.TempDir()
	server := filepath.Join(vscodeHost, ".vscode-server")
	if err := os.MkdirAll(server, 0o755); err != nil {
		t.Fatal(err)
	}
	var unlinked bytes.Buffer
	unlinkedWarnings := printVSCodeDoctor(
		&unlinked,
		vscodeHost,
		"",
		&paths.MapEnv{},
		warningFilter{configPath: "/cfg/pfm.config.json"},
	)
	wantUnlinked := "doctor: vscode installed at " + server + " but the professor extension is not linked " +
		"(pfm install --vscode never ran) — run pfm install --yes --vscode · don't want this? add \"vscode-unlinked\" " +
		"to doctor.ignoreWarnings in /cfg/pfm.config.json\n"
	if unlinked.String() != wantUnlinked || unlinkedWarnings != 1 {
		t.Fatalf("got %q warnings=%d\nwant %q warnings=1", unlinked.String(), unlinkedWarnings, wantUnlinked)
	}
}

func TestDoctorVSCodeClaudeEnvironment(t *testing.T) {
	const settingsHint = ` · don't want this? add "vscode-settings" to doctor.ignoreWarnings in /cfg/pfm.config.json` + "\n"
	for _, tc := range []struct {
		name, env, envValue, primary, row string
		owned, malformed                  bool
		warnings                          int
	}{
		{"owned missing", `[{"name":"CLAUDE_CONFIG_DIR","value":""}]`, "", "primary", "CLAUDE_CONFIG_DIR missing — run pfm install --yes --vscode", true, false, 1},
		{"owned drift", `[{"name":"CLAUDE_CONFIG_DIR","value":"other"}]`, "other", "primary", "CLAUDE_CONFIG_DIR=other, want primary — run pfm install --yes --vscode", true, false, 1},
		{"owned primary", `[{"name":"CLAUDE_CONFIG_DIR","value":"primary"}]`, "primary", "primary", "", true, false, 0},
		{"relinquished drift", `[{"name":"CLAUDE_CONFIG_DIR","value":"other"}]`, "/old", "primary", "CLAUDE_CONFIG_DIR=other, want primary (pfm relinquished it after an operator edit) — run pfm install --yes --vscode", false, false, 1},
		{"relinquished missing", `[]`, "/old", "primary", "CLAUDE_CONFIG_DIR missing (pfm relinquished it after an operator edit) — run pfm install --yes --vscode", false, false, 1},
		{"malformed", `{}`, "", "primary", "claudeCode.environmentVariables unreadable error=malformed VS Code settings: claudeCode.environmentVariables must be an array", false, true, 1},
		{"malformed no primary", `{}`, "", "", "claudeCode.environmentVariables unreadable error=malformed VS Code settings: claudeCode.environmentVariables must be an array", false, true, 1},
		{"owned settings deleted", `[{"name":"CLAUDE_CONFIG_DIR","value":"primary"}]`, "primary", "primary", "", true, false, 1},
		{"owned profile missing", `[{"name":"CLAUDE_CONFIG_DIR","value":"primary"}]`, "primary", "primary", "", true, false, 1},
		{"conflicting profile env primary", `[{"name":"CLAUDE_CONFIG_DIR","value":"primary"}]`, "primary", "primary", "", true, false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			settings := filepath.Join(home, "settings.json")
			raw := `{"claudeCode.environmentVariables":` + tc.env + `}`
			profileState := "relinquished"
			profileOwned := tc.malformed
			profileFix := ""
			if tc.malformed {
				raw = `{"terminal.integrated.profiles.linux":{"PFM":{"path":"/bin/zsh"}},"claudeCode.environmentVariables":` + tc.env + `}`
				profileState = "owned"
			}
			switch tc.name {
			case "owned settings deleted", "owned profile missing":
				profileOwned, profileState = true, "missing"
				profileFix = "run pfm install --yes --vscode"
			case "conflicting profile env primary":
				raw = `{"terminal.integrated.profiles.linux":{"PFM":{"path":"/operator/shell"}},"claudeCode.environmentVariables":` + tc.env + `}`
				profileFix = `rename or remove the "PFM" terminal profile in ` + settings + ", then run pfm install --yes --vscode"
			}
			if tc.name != "owned settings deleted" {
				if err := os.WriteFile(settings, []byte(raw), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			root := filepath.Join(home, ".local", "share", "pfm", "install")
			if err := os.MkdirAll(root, 0o700); err != nil {
				t.Fatal(err)
			}
			ledger, _ := json.Marshal(
				map[string]any{
					"version": 1,
					"files": []map[string]any{
						{
							"path":         settings,
							"platform":     "linux",
							"envOwned":     tc.owned,
							"envValue":     tc.envValue,
							"profileOwned": profileOwned,
						},
					},
				},
			)
			if err := os.WriteFile(filepath.Join(root, "vscode-ownership.json"), ledger, 0o600); err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			warnings := printVSCodeDoctor(
				&out,
				home,
				tc.primary,
				&paths.MapEnv{},
				warningFilter{configPath: "/cfg/pfm.config.json"},
			)
			want := "doctor: vscode settings=" + settings + " profile=PFM(" + profileState + ") default=(none)"
			if profileFix != "" {
				want += " — " + profileFix + settingsHint
			} else {
				want += "\n"
			}
			if tc.row != "" {
				want += "doctor: vscode settings=" + settings + " " + tc.row + settingsHint
			}
			if warnings != tc.warnings || out.String() != want {
				t.Fatalf("warnings=%d want %d; got %q want %q", warnings, tc.warnings, out.String(), want)
			}
		})
	}
}

// TestDoctorVSCodeConflictingProfileFixWorksVerbatim pins the 2026-10-03
// host: doctor told an unowned PFM profile's settings file to "run pfm
// install --yes --vscode", the very command that refuses an operator's own
// PFM profile. A conflicting (unowned, non-pfm-shaped) profile names the
// rename-or-remove step first; pfm's own earlier shape, which --vscode
// reclaims, keeps the plain install fix.
func TestDoctorVSCodeConflictingProfileFixWorksVerbatim(t *testing.T) {
	const settingsHint = ` · don't want this? add "vscode-settings" to doctor.ignoreWarnings in /cfg/pfm.config.json` + "\n"
	const plainFix = " CLAUDE_CONFIG_DIR missing — run pfm install --yes --vscode"
	for name, profile := range map[string]string{
		"operator": `{"path":"/operator/shell"}`,
		"legacy":   `{"path":"/bin/zsh","args":["-l"],"env":{"PFM_AUTO_OPEN":"pfm","TMUX":null,"TMUX_PANE":null,"CLAUDECODE":null,"CLAUDE_CODE_CHILD_SESSION":null,"CLAUDE_CODE_SESSION_ID":null},"icon":"mortar-board","color":"terminal.ansiMagenta"}`,
	} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			settings := filepath.Join(home, "settings.json")
			raw := `{"terminal.integrated.profiles.linux":{"PFM":` + profile + `},"terminal.integrated.defaultProfile.linux":"PFM"}`
			if err := os.WriteFile(settings, []byte(raw), 0o600); err != nil {
				t.Fatal(err)
			}
			root := filepath.Join(home, ".local", "share", "pfm", "install")
			if err := os.MkdirAll(root, 0o700); err != nil {
				t.Fatal(err)
			}
			ledger, _ := json.Marshal(map[string]any{
				"version": 1,
				"files":   []map[string]any{{"path": settings, "platform": "linux", "defaultOwned": true}},
			})
			if err := os.WriteFile(filepath.Join(root, "vscode-ownership.json"), ledger, 0o600); err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			warnings := printVSCodeDoctor(
				&out,
				home,
				"primary",
				&paths.MapEnv{},
				warningFilter{configPath: "/cfg/pfm.config.json"},
			)
			got := out.String()
			profileRow := "doctor: vscode settings=" + settings + " profile=PFM(relinquished) default=PFM"
			wantWarnings := 1
			want := profileRow + "\n" + "doctor: vscode settings=" + settings + plainFix + settingsHint
			if name == "operator" {
				fix := `rename or remove the "PFM" terminal profile in ` + settings + ", then run pfm install --yes --vscode"
				want = profileRow + " — " + fix + settingsHint +
					"doctor: vscode settings=" + settings + " CLAUDE_CONFIG_DIR missing — " + fix + settingsHint
				wantWarnings = 2
			}
			if got != want || warnings != wantWarnings {
				t.Fatalf("warnings=%d want %d; got %q\nwant %q", warnings, wantWarnings, got, want)
			}
		})
	}
}

// TestDoctorVSCodeWarningsCarryIDsAndHonourIgnoreWarnings drives the whole
// ignore path the doctor run takes (printIgnorableDoctor) over one jail
// host with a missing extension link (vscode-link) and a settings file whose
// CLAUDE_CONFIG_DIR is wrong (vscode-settings): with no config or an empty
// list every warning counts and ends with the hint naming its ID and the
// config path; an ignored ID prints its row as IGNORED and leaves the tally;
// an unknown ID is itself a warning and silences nothing.
func TestDoctorVSCodeWarningsCarryIDsAndHonourIgnoreWarnings(t *testing.T) {
	const configPath = "/cfg/pfm.config.json"
	linkRow := func(root string) string { return "doctor: vscode product=" + root + " link=MISSING" }
	settingsRow := func(path string) string {
		return "doctor: vscode settings=" + path + " CLAUDE_CONFIG_DIR=other, want primary"
	}
	hint := func(id, where string) string {
		return ` · don't want this? add "` + id + `" to doctor.ignoreWarnings in ` + where + "\n"
	}
	noPath := "the machine config (no config path resolved — set " + paths.EnvConfig + ")"
	for _, test := range []struct {
		name     string
		machine  config.Config
		warnings int
		want     func(root, settings string) []string
	}{
		{
			name:     "config absent",
			machine:  config.Config{},
			warnings: 2,
			want: func(root, settings string) []string {
				return []string{
					linkRow(root) + " — run pfm install --yes" + hint("vscode-link", noPath),
					settingsRow(settings) + " — run pfm install --yes --vscode" + hint("vscode-settings", noPath),
				}
			},
		},
		{
			name:     "empty list",
			machine:  config.Config{Path: configPath, Doctor: config.Doctor{IgnoreWarnings: []string{}}},
			warnings: 2,
			want: func(root, settings string) []string {
				return []string{
					linkRow(root) + " — run pfm install --yes" + hint("vscode-link", configPath),
					settingsRow(settings) + " — run pfm install --yes --vscode" + hint("vscode-settings", configPath),
				}
			},
		},
		{
			name:     "link ignored",
			machine:  config.Config{Path: configPath, Doctor: config.Doctor{IgnoreWarnings: []string{"vscode-link"}}},
			warnings: 1,
			want: func(root, settings string) []string {
				return []string{
					linkRow(root) + " IGNORED (doctor.ignoreWarnings)\n",
					settingsRow(settings) + " — run pfm install --yes --vscode" + hint("vscode-settings", configPath),
				}
			},
		},
		{
			name: "both ignored",
			machine: config.Config{
				Path:   configPath,
				Doctor: config.Doctor{IgnoreWarnings: []string{"vscode-settings", "vscode-link"}},
			},
			warnings: 0,
			want: func(root, settings string) []string {
				return []string{
					linkRow(root) + " IGNORED (doctor.ignoreWarnings)\n",
					settingsRow(settings) + " IGNORED (doctor.ignoreWarnings)\n",
				}
			},
		},
		{
			name:     "unknown id",
			machine:  config.Config{Path: configPath, Doctor: config.Doctor{IgnoreWarnings: []string{"vscode-lnk"}}},
			warnings: 3,
			want: func(root, settings string) []string {
				return []string{
					`doctor: config doctor.ignoreWarnings has unknown warning id "vscode-lnk" in ` + configPath +
						" — it silences nothing; known ids: agent-tool, disk-floor, git-push, herdr-lifetime, herdr-reload-rule, herdr-reload-rule-foreign, leak-terms, remote-control, theme-unowned, vscode-index, vscode-inspect, vscode-link, vscode-settings, vscode-unlinked\n",
					linkRow(root) + " — run pfm install --yes" + hint("vscode-link", configPath),
					settingsRow(settings) + " — run pfm install --yes --vscode" + hint("vscode-settings", configPath),
				}
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			home := t.TempDir()
			root := filepath.Join(home, "product")
			target := filepath.Join(root, "extensions", "professor")
			settings := filepath.Join(home, "settings.json")
			raw := `{"claudeCode.environmentVariables":[{"name":"CLAUDE_CONFIG_DIR","value":"other"}]}`
			if err := os.WriteFile(settings, []byte(raw), 0o600); err != nil {
				t.Fatal(err)
			}
			managed := filepath.Join(home, ".local", "share", "pfm", "install")
			if err := os.MkdirAll(managed, 0o700); err != nil {
				t.Fatal(err)
			}
			ledger, err := json.Marshal(map[string]any{
				"version":    1,
				"extensions": []string{target},
				"files": []map[string]any{
					{"path": settings, "platform": "linux", "envOwned": true, "envValue": "other"},
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(managed, "vscode-ownership.json"), ledger, 0o600); err != nil {
				t.Fatal(err)
			}

			var out bytes.Buffer
			filter, warnings := newWarningFilter(&out, test.machine)
			warnings += printIgnorableDoctor(&out, filter, home, "primary", &paths.MapEnv{})
			output := out.String()
			for _, line := range test.want(root, settings) {
				if !strings.Contains(output, line) {
					t.Fatalf("output lacks %q:\n%s", line, output)
				}
			}
			if warnings != test.warnings {
				t.Fatalf("warnings = %d, want %d:\n%s", warnings, test.warnings, output)
			}
		})
	}
}

// TestDoctorVSCodeWantsTheBestAccount: doctor's VS Code row wants the best
// account, so a full primary's directory reads as drift toward the account
// with room; an unreadable primary wants nothing, as the prompt hook then
// moves nothing.
func TestDoctorVSCodeWantsTheBestAccount(t *testing.T) {
	for _, tc := range []struct{ name, primaryMirror, wantRow string }{
		{name: "the best account", wantRow: "best"},
		{name: "an unreadable primary", primaryMirror: "not-a-number"},
	} {
		t.Run(tc.name, func(t *testing.T) { doctorVSCodeWant(t, tc.primaryMirror, tc.wantRow) })
	}
}

func doctorVSCodeWant(t *testing.T, primaryMirror, wantRow string) {
	runtime := buildCleanDoctorHome(t)
	home := runtime.Paths.Home
	primaryDir, roomDir := config.DefaultAccountDir(home, 1), config.DefaultAccountDir(home, 2)
	runtime.Config.Accounts = append(runtime.Config.Accounts, config.Account{ID: 2, ConfigDir: roomDir})
	now := time.Now()
	for id, used := range map[int]float64{1: 100, 2: 40} {
		used := used
		account, _ := runtime.Config.AccountByID(id)
		record := usagehook.CacheRecord{
			Usage: usagehook.Usage{FiveHour: usagehook.Window{
				Utilization: &used, ResetsAt: now.Add(2 * time.Hour).Format(time.RFC3339),
			}},
			ConfigDir: account.ConfigDir, FetchedAt: &now,
		}
		if err := usagehook.WriteCacheRecord(usagehook.CachePath(usagehook.DefaultCacheDir(), id), record); err != nil {
			t.Fatal(err)
		}
	}
	settings := filepath.Join(home, "vscode-user", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settings), 0o700); err != nil {
		t.Fatal(err)
	}
	env := `{"claudeCode.environmentVariables":[{"name":"CLAUDE_CONFIG_DIR","value":"` + primaryDir + `"}]}`
	if err := os.WriteFile(settings, []byte(env), 0o600); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(home, ".local", "share", "pfm", "install")
	ledger, _ := json.Marshal(map[string]any{"version": 1, "files": []map[string]any{
		{"path": settings, "platform": "linux", "envOwned": true, "envValue": primaryDir},
	}})
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "vscode-ownership.json"), ledger, 0o600); err != nil {
		t.Fatal(err)
	}
	if primaryMirror != "" {
		if err := os.WriteFile(filepath.Join(home, ".claude-primary"), []byte(primaryMirror), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var stdout, stderr bytes.Buffer
	runDoctor(nil, &stdout, &stderr, runtime)
	prefix := "doctor: vscode settings=" + settings + " CLAUDE_CONFIG_DIR="
	var want []string
	if wantRow != "" {
		want = []string{prefix + primaryDir + ", want " + roomDir}
	}
	var rows []string
	ranVSCode := false
	for _, line := range strings.Split(stdout.String(), "\n") {
		ranVSCode = ranVSCode || strings.HasPrefix(line, "doctor: vscode ")
		if strings.HasPrefix(line, prefix) {
			rows = append(rows, strings.SplitN(line, " — ", 2)[0])
		}
	}
	if !ranVSCode || strings.Join(rows, "\n") != strings.Join(want, "\n") {
		t.Fatalf("vscode rows ran=%v CLAUDE_CONFIG_DIR rows=%q, want %q\n%s", ranVSCode, rows, want, stdout.String())
	}
}
