package chat

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/sessiontier"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

const (
	staleCompactWindow   = "CLAUDE_CODE_AUTO_COMPACT_WINDOW=100000"
	currentCompactWindow = "250000"
	currentLoginHelper   = "/fixture/current-login"
)

func currentClaude(home string) string    { return filepath.Join(home, "current-claude") }
func fixtureAccount(home string) string   { return filepath.Join(home, "account-1") }
func fixtureCodexHome(home string) string { return filepath.Join(home, "codex-1") }

// staleClaudeRun is a recipe saved before the machine config of currentMachine:
// an older binary, no account layer in --settings, an old compact window.
func staleClaudeRun(home string, args ...string) fleetdb.SeatRun {
	return fleetdb.SeatRun{
		Binary: "/fixture/claude", CWD: home,
		Args: append(args, "--settings", `{"env":{"FIXTURE":"stale"}}`),
		Env:  []string{"CLAUDE_CONFIG_DIR=" + fixtureAccount(home), staleCompactWindow, "FIXTURE=stale"},
	}
}

// currentMachine is the machine config every restore of these tests renders from.
func currentMachine(t *testing.T, home string) config.Config {
	t.Helper()
	binary := currentClaude(home)
	if err := testjail.WriteExecutableNeverRun(binary, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{fixtureAccount(home), fixtureCodexHome(home)} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	body, err := json.Marshal(map[string]any{
		"version": config.Version,
		"accounts": []any{map[string]any{
			"id": 1, "configDir": fixtureAccount(home),
			"claude": map[string]any{"settings": map[string]any{"apiKeyHelper": currentLoginHelper}},
		}},
		"claude": map[string]any{
			"binary": binary, "remoteControl": false, "costLedger": true, "systemPrompt": "production",
			"settings": map[string]any{
				"env": map[string]string{"CLAUDE_CODE_AUTO_COMPACT_WINDOW": currentCompactWindow},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, "current.config.json")
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	machine, err := config.Load(path, home, nil, fixtureCodexHome(home))
	if err != nil {
		t.Fatal(err)
	}
	machine.Codex = config.CodexPrefs{Binary: filepath.Join(home, "current-codex")}
	machine.CodexAccounts = []config.CodexAccount{{ID: 1, Home: fixtureCodexHome(home)}}
	machine.OpenCode.Binary = filepath.Join(home, "current-opencode")
	machine.OpenCodeAccounts = []config.OpenCodeAccount{{ID: 1}}
	return machine
}

// assertCurrentClaude fails unless run is rendered from currentMachine: its
// binary, its account layer and its env, nothing of staleClaudeRun's.
func assertCurrentClaude(t *testing.T, run fleetdb.SeatRun, home string) claudelaunch.Parsed {
	t.Helper()
	parsed, err := claudelaunch.Parse(append([]string{run.Binary}, run.Args...))
	if err != nil {
		t.Fatalf("restored argv %q: %v", run.Args, err)
	}
	if run.Binary != currentClaude(home) || !run.CostLedger || !run.EnvDelta ||
		parsed.Settings["apiKeyHelper"] != currentLoginHelper ||
		parsed.SettingsEnv["CLAUDE_CODE_AUTO_COMPACT_WINDOW"] != currentCompactWindow ||
		parsed.SettingsEnv["FIXTURE"] != "" ||
		claudelaunch.ConfigDirFromEnv(run.Env) != fixtureAccount(home) ||
		slices.Contains(run.Env, staleCompactWindow) || slices.Contains(run.Env, "FIXTURE=stale") {
		t.Fatalf("restored on the stale recipe, want %s with login helper %s and window %s: %+v",
			currentClaude(home), currentLoginHelper, currentCompactWindow, run)
	}
	return parsed
}

// restoredSession holds no transcript anyone could find, and no store proves
// that, so nativeLaunch resumes it.
const restoredSession = "019f0000-0000-7000-8000-000000000001"

func restoredLaunch(t *testing.T, engine pfmengine.ID, stale fleetdb.SeatRun, edits ...func(*config.Runtime)) (
	run fleetdb.SeatRun, home, warned string,
) {
	t.Helper()
	testjail.Fleet(t)
	values, err := paths.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	home = values.Home
	runtime := config.Runtime{Paths: values, Config: currentMachine(t, home)}
	for _, edit := range edits {
		edit(&runtime)
	}
	switch engine {
	case pfmengine.Claude:
		seedClaudeChat(t, filepath.Dir(home), restoredSession)
		stale.Env = append(stale.Env, staleClaudeRun(home).Env...)
	case pfmengine.Codex:
		rollout := filepath.Join(fixtureCodexHome(home), "sessions", "2030", "01", "02",
			"rollout-2030-01-02T03-04-05-"+restoredSession+".jsonl")
		if err := os.MkdirAll(filepath.Dir(rollout), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(rollout, []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		stale.Env = append(stale.Env, "CODEX_HOME="+fixtureCodexHome(home), "FIXTURE=stale")
	}
	stale.Binary, stale.CWD = "/fixture/stale", home
	var stderr strings.Builder
	run, fresh, err := nativeLaunch(
		context.Background(),
		runtime,
		stale,
		fleetdb.Seat{
			SeatID:    "keeper-seat",
			Name:      "keeper",
			Engine:    string(engine),
			SessionID: restoredSession,
		},
		&stderr,
	)
	if err != nil || fresh {
		t.Fatalf("restored run %+v fresh=%t: %v", run, fresh, err)
	}
	return run, home, stderr.String()
}

// A Claude restore takes from the saved recipe only what the person chose at
// launch; everything the config decides comes from the config, never with more
// permission than the chat had, and the birth identity and prompt are never
// resent.
func TestRestoredClaudeKeepsOnlyTheLaunchChoices(t *testing.T) {
	bypass := []string{"--allow-dangerously-skip-permissions", "--dangerously-skip-permissions"}
	auto := []string{"--allow-dangerously-skip-permissions", "--permission-mode", "auto"}
	for _, tc := range []struct {
		name            string
		args, own       []string // own: what stands before pfm's --settings, after the resume
		model, effort   string
		permissionFlags []string
		config          string // its claude.permissionMode, "" the bypass default
		now             sessiontier.Record
		warned          string
	}{
		{name: "nothing chosen", args: []string{"--resume", "old-id"}},
		{
			name: "model and effort", args: []string{"--model=opus", "--effort", "max", "--session-id", "birth-id"},
			model: "opus", effort: "max",
		},
		{
			name: "a prompt after boolean flags", args: append(slices.Clone(bypass), "PRIVATE PROMPT"),
			permissionFlags: bypass,
		},
		{
			name: "flags pfm never renders",
			args: []string{
				"--add-dir", "/a", "/b", "--append-system-prompt", "- be brief", "--verbose", "PRIVATE PROMPT",
				"--disallowedTools", "Bash", "-n", "old name", "--fork-session",
			},
			own: []string{
				"--add-dir", "/a", "/b", "--append-system-prompt", "- be brief", "--verbose", "--disallowedTools", "Bash",
			},
		},
		{
			name: "saved without bypass, config bypass", args: auto, permissionFlags: auto,
		},
		{
			name: "saved with bypass, config prompts", args: bypass, config: config.PermissionPrompt,
		},
		{
			name: "saved with bypass, config auto", args: bypass, config: config.PermissionAuto, permissionFlags: auto,
		},
		{
			name: "a typed permission mode stays",
			args: []string{"--permission-mode", "plan"}, permissionFlags: []string{"--permission-mode", "plan"},
		},
		{
			name: "a tier switched to in the chat", args: []string{"--model", "opus", "--effort", "max"},
			now:   sessiontier.Record{Model: "claude-sonnet-5-5", Level: "low"},
			model: "claude-sonnet-5-5", effort: "low",
		},
		{
			name: "an unknown flag", args: []string{"--mystery", "value", "--model", "opus"}, model: "opus",
			warned: `pfm WARN: chat "keeper": saved launch flag --mystery is not one a relaunch keeps; dropped` + "\n",
		},
		{
			name: "a flag missing its value", args: []string{"--model", "opus", "--mcp-config"}, model: "opus",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run, home, warned := restoredLaunch(
				t,
				pfmengine.Claude,
				fleetdb.SeatRun{Args: tc.args},
				func(runtime *config.Runtime) {
					if tc.config != "" {
						runtime.Config.Claude.PermissionMode = tc.config
						runtime.Config.Accounts[0].Claude.PermissionMode = tc.config
					}
					if err := sessiontier.WriteRecord(runtime.Paths.SIDDir, restoredSession, tc.now); err != nil {
						t.Fatal(err)
					}
				},
			)
			parsed := assertCurrentClaude(t, run, home)
			settings := slices.Index(run.Args, "--settings")
			wantHead := append([]string{"--resume", restoredSession}, tc.own...)
			var permissions []string
			for index, word := range run.Args[settings:] {
				if slices.Contains(bypass, word) {
					permissions = append(permissions, word)
				}
				if word == "--permission-mode" {
					permissions = append(permissions, word, run.Args[settings+index+1])
				}
			}
			if !slices.Equal(run.Args[:settings], wantHead) || parsed.Model != tc.model || parsed.Effort != tc.effort ||
				!slices.Equal(permissions, tc.permissionFlags) || warned != tc.warned {
				t.Fatalf(
					"restored argv=%q stderr=%q; want it to open %q, model %q, effort %q, permissions %q, stderr %q",
					run.Args,
					warned,
					wantHead,
					tc.model,
					tc.effort,
					tc.permissionFlags,
					tc.warned,
				)
			}
		})
	}
}

// A role or --harness-prompt file is the chat's persona and stays; the fleet
// prompt an older clone rendered is the config's and goes.
func TestRestoredClaudeKeepsItsOwnPromptFile(t *testing.T) {
	dir := t.TempDir()
	own := filepath.Join(dir, "own-prompt.md")
	fleet := paths.GeneratedHarnessPromptIn(dir, pfmengine.Claude)
	if err := os.MkdirAll(filepath.Dir(fleet), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{own, fleet} {
		if err := os.WriteFile(path, []byte("prompt"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for path, want := range map[string]string{own: own, fleet: ""} {
		run, home, _ := restoredLaunch(
			t,
			pfmengine.Claude,
			fleetdb.SeatRun{Args: []string{"--system-prompt-file", path}},
		)
		if parsed := assertCurrentClaude(t, run, home); parsed.PromptFile != want {
			t.Fatalf("saved prompt file %s restored as %q, want %q", path, parsed.PromptFile, want)
		}
	}
}

func TestRestoredCodexAndOpenCodeKeepOnlyTheLaunchChoices(t *testing.T) {
	resume := []string{"resume", restoredSession}
	posture := []string{"--no-daemon", "--sandbox", "workspace-write"}
	instructions := "developer_instructions=\"\"\"\nKeep \\\\ and \\\"\\\"\\\" as written.\"\"\""
	for _, tc := range []struct {
		name       string
		engine     pfmengine.ID
		args, env  []string
		want       []string
		wantEnv    []string
		wantWarned string
	}{
		{
			name: "codex tier and role", engine: pfmengine.Codex,
			args: []string{
				"--no-daemon", "--dangerously-bypass-approvals-and-sandbox", "--model", "gpt-9-fixture",
				"-c", `model_reasoning_effort="high"`, "-c", instructions, "resume", "old", "PRIVATE PROMPT",
			},
			want: slices.Concat(posture, []string{
				"--model", "gpt-9-fixture", "-c", `model_reasoning_effort="high"`, "-c", instructions,
			}, resume),
		},
		{
			name: "codex old posture", engine: pfmengine.Codex, args: []string{"--full-auto", "PRIVATE PROMPT"},
			want: slices.Concat(posture, resume),
		},
		{
			name: "codex prompt that reads as a flag", engine: pfmengine.Codex, args: []string{"--", "--help me"},
			want: slices.Concat(posture, resume),
		},
		{
			name: "codex unknown flag", engine: pfmengine.Codex, args: []string{"--mystery", "value", "-c", "a=b"},
			want: slices.Concat(posture, resume),
			wantWarned: `pfm WARN: chat "keeper": saved launch flag --mystery is not one a relaunch keeps; dropped` + "\n" +
				`pfm WARN: chat "keeper": saved launch flag -c a is not one a relaunch keeps; dropped` + "\n",
		},
		{
			name: "opencode tier and policy", engine: pfmengine.OpenCode,
			args: []string{"--session", "old", "{home}", "--prompt", "PRIVATE PROMPT", "--model", "lab/one"},
			env: []string{
				"PFM_OPENCODE_MODEL=lab/one", "PFM_OPENCODE_VARIANT=high", "PFM_OPENCODE_POLICY=Keep the role.",
				"OPENCODE_CONFIG_CONTENT={\"stale\":true}",
			},
			want: []string{"--session", restoredSession, "{home}", "--model", "lab/one"},
			wantEnv: []string{
				"PFM_OPENCODE_MODEL=lab/one", "PFM_OPENCODE_VARIANT=high", "PFM_OPENCODE_POLICY=Keep the role.",
			},
		},
		{
			name: "opencode nothing chosen", engine: pfmengine.OpenCode, args: []string{"{home}"},
			want: []string{"--session", restoredSession, "{home}"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run, home, warned := restoredLaunch(t, tc.engine,
				fleetdb.SeatRun{Args: tc.args, Env: append(slices.Clone(tc.env), "FIXTURE=stale")})
			want := slices.Clone(tc.want)
			for index := range want {
				want[index] = strings.ReplaceAll(want[index], "{home}", home)
			}
			binary := filepath.Join(home, "current-codex")
			if tc.engine == pfmengine.OpenCode {
				binary = filepath.Join(home, "current-opencode")
			}
			var chosen []string
			for _, entry := range run.Env {
				if strings.HasPrefix(entry, "PFM_OPENCODE_") {
					chosen = append(chosen, entry)
				}
			}
			if run.Binary != binary || !slices.Equal(run.Args, want) || !slices.Equal(chosen, tc.wantEnv) ||
				slices.Contains(
					run.Env,
					"FIXTURE=stale",
				) || slices.Contains(run.Env, `OPENCODE_CONFIG_CONTENT={"stale":true}`) ||
				warned != tc.wantWarned {
				t.Fatalf("restored %+v stderr=%q; want binary %s, args %q, choices %q, stderr %q",
					run, warned, binary, want, tc.wantEnv, tc.wantWarned)
			}
			if tc.engine == pfmengine.Codex && !slices.Contains(run.Env, "CODEX_HOME="+fixtureCodexHome(home)) {
				t.Fatalf("restored codex env %q lost its account", run.Env)
			}
		})
	}
}

// Beside the choices, a Claude restore keeps the cache the chat last ran with,
// on a machine that configures no accounts the directory it ran on, and, where
// neither the config nor PATH leads to a claude, the one beside its last.
func TestRestoredClaudeKeepsWhatTheMachineDoesNotName(t *testing.T) {
	for _, tc := range []struct {
		cache  string
		beside bool
	}{{"1h", false}, {"5m", true}} {
		home := t.TempDir()
		machine := currentMachine(t, home)
		machine.Accounts = nil
		saved := staleClaudeRun(home, "--resume", "old-id")
		saved.Env = append(saved.Env, "CACHE_LIVE_CONTROL_MAIN_TTL="+tc.cache)
		binary := currentClaude(home)
		if tc.beside {
			t.Setenv("PATH", t.TempDir())
			machine.Claude.Binary = ""
			binary = filepath.Join(t.TempDir(), "claude")
			if err := testjail.WriteExecutableNeverRun(binary, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
				t.Fatal(err)
			}
			saved.Binary = binary
		}
		run, _, err := nativeLaunch(
			context.Background(),
			config.Runtime{Paths: paths.Values{Home: home}, Config: machine},
			saved,
			fleetdb.Seat{
				SeatID:    "keeper-seat",
				Name:      "keeper",
				Engine:    string(pfmengine.Claude),
				SessionID: restoredSession,
			},
			io.Discard,
		)
		if err != nil || run.Binary != binary || !slices.Contains(run.Env, "CACHE_LIVE_CONTROL_MAIN_TTL="+tc.cache) ||
			claudelaunch.ConfigDirFromEnv(run.Env) != fixtureAccount(home) {
			t.Fatalf("restored %s with env %q, %v; want %s on %s with cache %s",
				run.Binary, run.Env, err, binary, fixtureAccount(home), tc.cache)
		}
	}
}
