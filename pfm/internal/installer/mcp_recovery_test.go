package installer

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

func TestInstallYieldsItsFenceToAManualCrosschatTable(t *testing.T) {
	repo := t.TempDir()
	writeFixture(t, engineSyncPolicySource(repo), engineSyncTemplate)
	home := t.TempDir()
	path := filepath.Join(home, ".codex", "config.toml")
	manual := "[mcp_servers.crosschat]\nurl = \"http://127.0.0.1:1/lane-m-foreign\"\n"
	writeFixture(t, path, codexCrosschatFence(home)+manual)
	options := Options{
		ConfigPath: testConfigPath(t),
		SourceRepo: repo, Mode: ModeDryRun, Home: home, Runner: &fakeRunner{nameSyncIdle: true},
	}
	var output bytes.Buffer
	options.Stdout = &output
	if _, err := Run(context.Background(), options); err != nil {
		t.Fatalf("dry run: %v\n%s", err, output.String())
	}
	if got := readFixture(t, path); got != codexCrosschatFence(home)+manual {
		t.Fatalf("dry run changed config: %q", got)
	}
	options.Mode = ModeApply
	output.Reset()
	if _, err := Run(context.Background(), options); err != nil {
		t.Fatalf("apply: %v\n%s", err, output.String())
	}
	if !strings.Contains(output.String(), "preserve conflicting manual MCP client crosschat in "+path) {
		t.Fatalf("missing preserve report:\n%s", output.String())
	}
	got := readFixture(t, path)
	if !strings.Contains(got, manual) || strings.Contains(got, codexCrosschatTable(home)) {
		t.Fatalf("manual crosschat table was not kept without pfm's own beside it:\n%s", got)
	}
	var document map[string]any
	if _, err := toml.Decode(got, &document); err != nil {
		t.Fatalf("repaired config is not TOML: %v", err)
	}
	output.Reset()
	if _, err := Run(context.Background(), options); err != nil {
		t.Fatalf("second apply: %v\n%s", err, output.String())
	}
	for _, line := range strings.Split(output.String(), "\n") {
		if strings.Contains(line, "change") && strings.Contains(line, path) {
			t.Fatalf("second apply rewrote Codex config:\n%s", output.String())
		}
	}
}

func TestInstallRejectsUnrelatedCodexTOMLDuplicate(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, ".codex", "config.toml")
	broken := "model = 'first'\nmodel = 'second'\n" + codexCrosschatFence(home)
	writeFixture(t, path, broken)
	_, err := Run(context.Background(), Options{
		ConfigPath: testConfigPath(t),
		Mode:       ModeDryRun, Home: home, Runner: &fakeRunner{nameSyncIdle: true},
	})
	if err == nil || !strings.Contains(err.Error(), "toml:") || !strings.Contains(err.Error(), "model") {
		t.Fatalf("error=%v, want unrelated TOML parse refusal", err)
	}
	if got := readFixture(t, path); got != broken {
		t.Fatalf("refused install changed config: %q", got)
	}
}

func TestMCPPreservesManualSecondaryCodexClient(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	account := filepath.Join(home, "secondary-codex")
	path := filepath.Join(account, "config.toml")
	original := "model = \"personal\"\n[mcp_servers.chat]\ncommand = \"manual-chat\"\n"
	writeFixture(t, path, original)
	e := engine{
		options: Options{Home: home, CodexHomes: []string{account}, Stdout: io.Discard},
		apply:   true,
		stamp:   "fixture",
	}
	if err := e.writeMCPCodeConfig(harvesterServer{}); err != nil {
		t.Fatal(err)
	}
	want := original + codexCrosschatFence(home)
	if got := readFixture(t, path); got != want {
		t.Fatalf("%s =\n%s\nwant the manual chat table kept byte-identical\n%s", path, got, want)
	}
}

// codexHostShape is the broken host config the one-fence repair starts from:
// a hand-written remote gateway, an orphan END and an empty fence at the end.
const codexHostShape = `[mcp_servers.external-remote]
url = "https://gateway.example.invalid/mcp"

[desktop]
dock-icon-preference = "app-default"

[hooks.state]
# END pfm mcp_servers — installer-owned

[features.code_mode]
default_exec_yield_time_ms = 3600000
# BEGIN pfm mcp_servers — installer-owned
# END pfm mcp_servers — installer-owned
`

const codexHostShapeKept = `[mcp_servers.external-remote]
url = "https://gateway.example.invalid/mcp"

[desktop]
dock-icon-preference = "app-default"

[hooks.state]

[features.code_mode]
default_exec_yield_time_ms = 3600000
`

func codexMCPEngine(home, account string) engine {
	return engine{
		options: Options{Home: home, CodexHomes: []string{account}, Stdout: io.Discard},
		apply:   true,
		stamp:   "fixture",
	}
}

// codexOldFence is the fence of a pfm that still served chat tools itself.
func codexOldFence(home string) string {
	return mcpFenceBegin + "\n" + codexChatTable(home) + codexCrosschatTable(home) + mcpFenceEnd + "\n"
}

func codexChatTable(home string) string {
	return "[mcp_servers.chat-professor]\ncommand = \"" + home + "/.local/bin/pfm\"\n" +
		"args = [\"mcp\", \"serve\", \"--stdio\", \"--family\", \"chat\"]\n"
}

func codexCrosschatTable(home string) string {
	return "[mcp_servers.crosschat]\ncommand = \"" + home + "/.local/share/crosschat/bin/crosschat\"\n" +
		"args = [\"mcp\", \"--engine\", \"codex\"]\n" +
		"env_vars = [\"CROSSCHAT_STATE\", \"CROSSCHAT_HOME\", \"XDG_STATE_HOME\", \"XDG_CONFIG_HOME\", \"PLUGIN_LOG_DIR\", \"CODEX_HOME\"]\n"
}

// codexCrosschatFence is what install writes at the end of a Codex home's config.
func codexCrosschatFence(home string) string {
	return mcpFenceBegin + "\n" + codexCrosschatTable(home) + mcpFenceEnd + "\n"
}

// TestMCPRepairsABrokenCodexFence pins the host repair: the orphan END and
// the empty fence go, every other line stays
// byte-identical, and one crosschat fence lands at the end. A second pass
// changes nothing and reports the wiring ok.
func TestMCPRepairsABrokenCodexFence(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	account := filepath.Join(home, ".codex")
	path := filepath.Join(account, "config.toml")
	writeFixture(t, path, codexHostShape)
	e := codexMCPEngine(home, account)
	if err := e.writeMCPCodeConfig(harvesterServer{}); err != nil {
		t.Fatal(err)
	}
	want := codexHostShapeKept + codexCrosschatFence(home)
	if got := readFixture(t, path); got != want {
		t.Fatalf("repaired Codex config:\n%s\nwant:\n%s", got, want)
	}
	var second strings.Builder
	e.options.Stdout = &second
	if err := e.writeMCPCodeConfig(harvesterServer{}); err != nil {
		t.Fatal(err)
	}
	if got := readFixture(t, path); got != want {
		t.Fatalf("second install changed the Codex config:\n%s", got)
	}
	if !strings.Contains(second.String(), "ok      "+path+" wiring") {
		t.Fatalf("second install did not report %s wiring ok:\n%s", path, second.String())
	}
}

// TestMCPReclaimsAnOrphanedCodexFence pins the fence whose END line
// was deleted by hand: the bodies pfm wrote are still byte-exact pfm shape, so
// install removes them and writes one fenced crosschat table (no manual-conflict
// skip), and uninstall over the same orphan leaves none.
func TestMCPReclaimsAnOrphanedCodexProfessorBody(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	account := filepath.Join(home, ".codex")
	path := filepath.Join(account, "config.toml")
	head := "model = \"personal\"\n"
	tail := "[desktop]\ndock-icon-preference = \"app-default\"\n"
	orphan := head + strings.TrimSuffix(codexOldFence(home), mcpFenceEnd+"\n") + "\n" + tail
	writeFixture(t, path, orphan)
	var out strings.Builder
	e := codexMCPEngine(home, account)
	e.options.Stdout = &out
	if err := e.writeMCPCodeConfig(harvesterServer{}); err != nil {
		t.Fatal(err)
	}
	if want := head + tail + codexCrosschatFence(home); readFixture(t, path) != want {
		t.Fatalf("installed Codex config:\n%s\nwant:\n%s", readFixture(t, path), want)
	}
	if strings.Contains(out.String(), "preserve conflicting manual MCP client") {
		t.Fatalf("install called pfm's orphaned body a manual conflict:\n%s", out.String())
	}
	writeFixture(t, path, orphan)
	if err := e.removeMCPCodeConfig(); err != nil {
		t.Fatal(err)
	}
	if got := readFixture(t, path); got != head+tail {
		t.Fatalf("uninstall left:\n%s\nwant:\n%s", got, head+tail)
	}
}

// TestMCPKeepsANearCodexTable pins that a table outside a fence that differs
// from the body install writes (an extra key, or a sub-table of its own) is not
// pfm's: install keeps it byte-identical, and yields its own crosschat table to
// a user's crosschat one alone.
func TestMCPKeepsANearCodexTable(t *testing.T) {
	t.Parallel()
	extraKey := "startup_timeout_sec = 30\n"
	subTable := func(name string) string {
		return "\n[mcp_servers." + name + ".http_headers]\nX-Team = \"research\"\n"
	}
	for _, row := range []struct {
		name   string
		table  func(home string) string
		yields bool
	}{
		{"crosschat with an extra key", func(home string) string { return codexCrosschatTable(home) + extraKey }, true},
		{"crosschat with a sub-table", func(home string) string { return codexCrosschatTable(home) + subTable("crosschat") }, true},
		{"chat-professor with an extra key", func(home string) string { return codexChatTable(home) + extraKey }, false},
		{"chat-professor with a sub-table", func(home string) string { return codexChatTable(home) + subTable("chat-professor") }, false},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			home := t.TempDir()
			account := filepath.Join(home, ".codex")
			path := filepath.Join(account, "config.toml")
			original := row.table(home)
			writeFixture(t, path, original)
			var out strings.Builder
			e := codexMCPEngine(home, account)
			e.options.Stdout = &out
			if err := e.writeMCPCodeConfig(harvesterServer{}); err != nil {
				t.Fatal(err)
			}
			want := original
			if !row.yields {
				want += codexCrosschatFence(home)
			}
			if got := readFixture(t, path); got != want {
				t.Fatalf("Codex config %s:\n%s\nwant the near table kept byte-identical:\n%s", path, got, want)
			}
			yielded := strings.Contains(out.String(), "preserve conflicting manual MCP client crosschat in "+path)
			if yielded != row.yields {
				t.Fatalf("install yielded = %t, want %t:\n%s", yielded, row.yields, out.String())
			}
		})
	}
}

func TestRetirementPreservesSecondaryPersonalAgentLink(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	second := filepath.Join(home, "secondary")
	personal := filepath.Join(home, "personal-agent.md")
	writeFixture(t, personal, "---\nname: personal\n---\nPrivate agent\n")
	path := filepath.Join(second, "agents", "frr.md")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(personal, path); err != nil {
		t.Fatal(err)
	}
	e := engine{
		options: Options{Home: home, CodexHomes: []string{}, Stdout: io.Discard},
		apply:   true,
	}
	if err := e.retireRenamedGlobalAgents(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(path); err != nil {
		t.Fatalf("unrelated secondary personal agent link removed: %v", err)
	}
}

func TestMCPConfigSymlinkSurvivesInstallAndRemoval(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	config := filepath.Join(home, "secondary", "config.toml")
	target := filepath.Join(home, "personal.toml")
	writeFixture(t, target, "model = \"personal\"\n")
	if err := os.MkdirAll(filepath.Dir(config), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, config); err != nil {
		t.Fatal(err)
	}
	e := engine{
		options: Options{Home: home, CodexHomes: []string{filepath.Dir(config)}, Stdout: io.Discard},
		apply:   true,
		stamp:   "fixture",
	}
	if err := e.writeMCPCodeConfig(harvesterServer{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(readFixture(t, target), "mcp_servers.crosschat") {
		t.Fatal("physical target was not wired")
	}
	if err := e.removeMCPCodeConfig(); err != nil {
		t.Fatal(err)
	}
	if got, err := os.Readlink(config); err != nil || got != target {
		t.Fatalf("link=%q err=%v", got, err)
	}
	if strings.Contains(readFixture(t, target), "mcp_servers.crosschat") {
		t.Fatal("owned registration survived removal")
	}
}

func TestMCPWriteReportsPreimageState(t *testing.T) {
	for _, tc := range []struct {
		name      string
		directory bool
		original  string
		wantError string
	}{
		{name: "unreadable", directory: true, wantError: "read MCP config"},
		{name: "changed", original: "old", wantError: "changed while planning install"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.json")
			if tc.directory {
				if err := os.Mkdir(path, 0o700); err != nil {
					t.Fatal(err)
				}
			} else {
				writeFixture(t, path, "client edit")
			}
			inst := &engine{stamp: "fixture"}
			err := inst.writeMCPFile(path, []byte(tc.original), []byte("pfm"), true)
			if err == nil || !strings.Contains(err.Error(), tc.wantError) || !strings.Contains(err.Error(), path) {
				t.Fatalf("write error=%v; want %q with path %s", err, tc.wantError, path)
			}
			if tc.directory {
				var readError *os.PathError
				if !errors.As(err, &readError) || readError.Op != "read" || readError.Path != path {
					t.Fatalf("write error lost the underlying read failure: %v", err)
				}
			} else if got := readFixture(t, path); got != "client edit" {
				t.Fatalf("changed config overwritten: %q", got)
			}
		})
	}
}

// Pause backup publication at its native-lock validation boundary. This
// controls the same lock lifetime without relying on an unsafe FIFO read.
func TestClaudeMCPLockProtectsSlowBackup(t *testing.T) {
	for _, state := range []string{"refresh", "missing", "replaced", "modified", "restored"} {
		t.Run(state, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), ".claude.json")
			lock := path + ".lock"
			fake := clock.NewFake(time.Now())
			testwait.ProcessClock(t, fake)
			writeFixture(t, path, "original")
			inst := &engine{stamp: "fixture"}
			err := withClaudeMCPLocks([]string{path}, func(check func() error) error {
				calls := 0
				return inst.writeMCPFileIf(path, []byte("original"), []byte("pfm"), true, func() error {
					calls++
					if calls == 2 {
						before, err := os.Stat(lock)
						if err != nil {
							return err
						}
						switch state {
						case "refresh":
							testwait.Until(t, "the lock refresher armed its ticker", func() (bool, string) {
								return fake.Pending() > 0, fake.String()
							})
							fake.Advance(5 * time.Second)
							testwait.Until(t, "native lock mtime refreshed during slow backup", func() (bool, string) {
								now, err := os.Stat(lock)
								if err != nil {
									t.Fatal(err)
								}
								return now.ModTime().After(before.ModTime()), "lock mtime " + now.ModTime().String()
							})
							if err := os.Mkdir(lock, 0o700); !errors.Is(err, os.ErrExist) {
								t.Fatalf("native writer acquired refreshed lock: %v", err)
							}
						case "missing", "replaced":
							if err := os.Remove(lock); err != nil {
								return err
							}
							if state == "replaced" {
								writeFixture(t, filepath.Join(lock, "native-owner"), "keep")
							}
						case "modified", "restored":
							if err := os.Chtimes(
								lock,
								before.ModTime().Add(time.Minute),
								before.ModTime().Add(time.Minute),
							); err != nil {
								return err
							}
							if state == "restored" {
								testwait.Until(t, "the lock refresher armed its ticker", func() (bool, string) {
									return fake.Pending() > 0, fake.String()
								})
								fake.Advance(5 * time.Second)
								testwait.Until(
									t,
									"the refresher met the modified lock and stopped",
									func() (bool, string) {
										return fake.Pending() == 0, fake.String()
									},
								)
								if err := os.Chtimes(lock, before.ModTime(), before.ModTime()); err != nil {
									return err
								}
							}
						}
					}
					return check()
				})
			})
			if state == "refresh" {
				if err != nil || readFixture(t, path) != "pfm" {
					t.Fatalf("refreshed save failed: %v", err)
				}
				if _, err := os.Lstat(lock); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("lock not released: %v", err)
				}
			} else {
				if got := readFixture(t, path); got != "original" {
					t.Fatalf("lost native lock still published registry: %s; error=%v", got, err)
				}
				if err == nil || !strings.Contains(err.Error(), lock) {
					t.Fatalf("lock loss not reported: %v", err)
				}
				if state == "replaced" && readFixture(t, filepath.Join(lock, "native-owner")) != "keep" {
					t.Fatal("replacement lock not preserved")
				}
			}
		})
	}
}

// A concurrent edit while the backup is being published must survive the save.
func TestMCPWritePreservesAnEditDuringBackup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	writeFixture(t, path, "original")
	inst := &engine{stamp: "fixture"}
	calls := 0
	err := inst.writeMCPFileIf(path, []byte("original"), []byte("pfm"), true, func() error {
		calls++
		if calls == 2 {
			writeFixture(t, path, "client edit")
		}
		return nil
	})
	if got := readFixture(t, newestBackup(path)); got != "original" {
		t.Fatalf("backup = %q", got)
	}
	if err == nil || !strings.Contains(err.Error(), "changed while planning install") {
		t.Fatalf("late MCP edit was not rejected: %v", err)
	}
	if got := readFixture(t, path); got != "client edit" {
		t.Fatalf("client edit overwritten: %q", got)
	}
}
