package installer

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/servicemanager"
)

// openCodeChatEntry is the OpenCode entry an older pfm at bin wrote.
func openCodeChatEntry(bin string) string {
	return `{"type":"local","command":["` + bin + `","mcp","serve","--stdio","--family","chat"],"enabled":true}`
}

// TestInstallClearsTheRetiredChatServer: over a home an older pfm wired its chat
// server into, install and uninstall both leave no file, link, table or entry of
// it, stop its service, keep what the user wrote, and have nothing left to do on
// a second run.
func TestInstallClearsTheRetiredChatServer(t *testing.T) {
	t.Parallel()
	const manual = "[mcp_servers.other]\ncommand = \"operator\"\n"
	for _, kind := range []servicemanager.Kind{servicemanager.KindSystemd, servicemanager.KindLaunchd} {
		for name, mode := range map[string]Mode{"install": ModeApply, "uninstall": ModeUninstall} {
			t.Run(string(kind)+"/"+name, func(t *testing.T) {
				t.Parallel()
				home := t.TempDir()
				codex, second := filepath.Join(home, ".codex"), filepath.Join(home, "codex-2")
				openCode, managed := OpenCodeConfigPath(home), managedRootForHome(home)
				writeFixture(t, filepath.Join(codex, "config.toml"), manual+codexOldFence(home))
				writeFixture(t, filepath.Join(second, "config.toml"), codexChatTable(home)+"\n"+manual)
				entry := openCodeChatEntry(filepath.Join(home, ".local", "bin", "pfm"))
				writeFixture(t, openCode,
					`{"mcp":{"chat-professor":`+entry+`,"mine":{"type":"local","command":["operator"]}}}`)
				writeFixture(t, filepath.Join(managed, mcpOwnershipName),
					`{"opencodeRegistrations":{"`+openCode+`":{"chat-professor":`+entry+`}}}`)
				staged := filepath.Join(managed, "systemd", retiredChatUnit)
				unit := filepath.Join(home, ".config", "systemd", "user", retiredChatUnit)
				stop := "systemctl --user disable --now " + retiredChatUnit
				if kind == servicemanager.KindSystemd {
					symlinkFixture(t, staged, unit)
					symlinkFixture(t, unit, filepath.Join(filepath.Dir(unit), "default.target.wants", retiredChatUnit))
				} else {
					staged = filepath.Join(managed, "launchd", retiredChatAgent+".plist")
					writeFixture(
						t,
						filepath.Join(home, "Library", "LaunchAgents", retiredChatAgent+".plist"),
						"<plist/>",
					)
					stop = "launchctl bootout gui/" + strconv.Itoa(os.Getuid()) + "/" + retiredChatAgent
				}
				writeFixture(t, staged, "staged by an older pfm\n")
				runner := &fakeRunner{manager: true, nameSyncIdle: true}
				var output strings.Builder
				run := func() []string {
					t.Helper()
					output.Reset()
					if _, err := Run(context.Background(), Options{
						scheduler: schedulerFor(kind), ConfigPath: testConfigPath(t), Mode: mode, Home: home,
						CodexHomes: []string{codex, second}, OpenCodeConfigPath: openCode,
						Runner: runner, Stdout: &output, Sleep: func(time.Duration) {},
					}); err != nil {
						t.Fatalf("%v\n%s", err, output.String())
					}
					return outputLines(
						output.String(),
						"chat-professor",
						retiredChatUnit,
						retiredChatAgent,
						mcpOwnershipName,
						"  change  rewrite "+filepath.Join(codex, "config.toml"),
						"  change  rewrite "+filepath.Join(second, "config.toml"),
						"  change  rewrite "+openCode,
					)
				}
				if first := run(); len(first) == 0 {
					t.Fatalf("install named nothing it took away:\n%s", output.String())
				}
				if !slices.Contains(runner.calls, stop) {
					t.Errorf("calls lack %q:\n%s", stop, strings.Join(runner.calls, "\n"))
				}
				if left := retiredChatTraces(t, home); len(left) != 0 {
					t.Errorf("left behind: %q", left)
				}
				var servers string
				if mode == ModeApply {
					servers = codexCrosschatFence(home)
				}
				for _, account := range []string{codex, second} {
					got := readFixture(t, filepath.Join(account, "config.toml"))
					if !strings.Contains(got, manual) ||
						strings.Count(got, "[mcp_servers.") != 1+strings.Count(servers, "[mcp_servers.") ||
						!strings.HasSuffix(got, servers) {
						t.Errorf("%s =\n%s\nwant the user's table and pfm's %q", account, got, servers)
					}
				}
				document, err := decodeJSONCObject([]byte(readFixture(t, openCode)))
				must(t, err)
				mine := map[string]any{"mine": map[string]any{"type": "local", "command": []any{"operator"}}}
				if !sameJSONValue(document["mcp"], mine) {
					t.Errorf("OpenCode servers = %v, want the user's alone", document["mcp"])
				}
				if again := run(); len(again) != 0 {
					t.Errorf("a second run still did %q", again)
				}
			})
		}
	}
}

// retiredChatTraces lists every file under home, backups aside, whose name or
// content names the retired chat server or its service.
func retiredChatTraces(t *testing.T, home string) []string {
	t.Helper()
	var traces []string
	must(t, filepath.WalkDir(home, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || strings.Contains(path, ".pre-professor-") {
			return err
		}
		content := ""
		if entry.Type().IsRegular() {
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			content = string(raw)
		}
		for _, name := range []string{retiredChatServer, retiredChatUnit, retiredChatAgent} {
			if strings.Contains(filepath.Base(path), name) || strings.Contains(content, name) {
				traces = append(traces, strings.TrimPrefix(path, home))
				break
			}
		}
		return nil
	}))
	return traces
}

// TestRetireOpenCodeChatServer: only an entry pfm wrote goes, told by its exact
// shape or by the ledger; a file that cannot be read is an error and stays.
func TestRetireOpenCodeChatServer(t *testing.T) {
	t.Parallel()
	const users = `{"type":"local","command":["operator"]}`
	old := openCodeChatEntry("/old/pfm")
	config := func(entry string) string { return "{\n  // mine\n  \"mcp\": {\"chat-professor\": " + entry + "}\n}\n" }
	const without = "{\n  // mine\n  \"mcp\": {}\n}\n"
	ledger := func(key, entry string) string {
		return `{"` + key + `":{"{config}":{"chat-professor":` + entry + `}}}`
	}
	for _, row := range []struct{ name, config, ledger, want, wantErr string }{
		{name: "pfm's shape without a ledger", config: config(openCodeChatEntry("{home}/.local/bin/pfm")), want: without},
		{name: "an older binary's, recorded", config: config(old), ledger: ledger("opencodeRegistrations", old), want: without},
		{name: "an older binary's, pending", config: config(old), ledger: ledger("opencodePending", old), want: without},
		{name: "an older binary's, not recorded", config: config(old), want: config(old)},
		{name: "the user's own", config: config(users), ledger: ledger("opencodeRegistrations", old), want: config(users)},
		{name: "no servers", config: "{}\n", ledger: "{}", want: "{}\n"},
		{name: "no config", ledger: "{}"},
		{
			name: "malformed config", config: "{", ledger: "{}", want: "{",
			wantErr: "plan OpenCode MCP config {config}: ",
		},
		{
			name: "malformed ledger", config: config(old), ledger: "{", want: config(old),
			wantErr: "decode MCP ownership {ledger}: unexpected end of JSON input",
		},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			home := t.TempDir()
			path, record := OpenCodeConfigPath(home), filepath.Join(managedRootForHome(home), mcpOwnershipName)
			expand := strings.NewReplacer("{home}", home, "{config}", path, "{ledger}", record).Replace
			if row.config != "" {
				writeFixture(t, path, expand(row.config))
			}
			if row.ledger != "" {
				writeFixture(t, record, expand(row.ledger))
			}
			e := launcherInstaller(home, &fakeRunner{}, true)
			e.options.OpenCodeConfigPath = path
			err := e.retireOpenCodeChatServer()
			if row.wantErr == "" && err != nil ||
				row.wantErr != "" && (err == nil || !strings.HasPrefix(err.Error(), expand(row.wantErr))) {
				t.Fatalf("error = %v, want %q", err, expand(row.wantErr))
			}
			got, _ := os.ReadFile(path)
			if string(got) != expand(row.want) {
				t.Fatalf("%s =\n%s\nwant\n%s", path, got, expand(row.want))
			}
			if _, err := os.Lstat(record); (err == nil) != (row.wantErr != "") {
				t.Fatalf("ledger left = %t, want it kept only on an error", err == nil)
			}
		})
	}
}
