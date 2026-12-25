package doctor

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// harnessChild plays the `claude` child of one capture run: it reads the argv
// and StartOptions the run launched it with and writes the child's streams
// through them. The error it returns is the child's nonzero exit.
type harnessChild func(argv []string, opts deps.StartOptions) error

// harnessChildRunner is the FakeRunner whose Start plays a harnessChild before
// answering with the process that child exited as.
type harnessChildRunner struct {
	*deps.FakeRunner
	child harnessChild
}

func (runner harnessChildRunner) Start(
	ctx context.Context,
	argv []string,
	opts deps.StartOptions,
) (deps.Process, error) {
	process, err := runner.FakeRunner.Start(ctx, argv, opts)
	if err != nil {
		return nil, err
	}
	return exitedHarnessProcess{Process: process, exit: runner.child(argv, opts)}, nil
}

type exitedHarnessProcess struct {
	deps.Process
	exit error
}

func (process exitedHarnessProcess) Wait() error { return process.exit }

var errHarnessChildExit = errors.New("exit status 1")

// writeFakeHarnessClaude stages the `claude` the capture regression tests in
// this file run: the never-run executable standing at the CLI's path, which nothing
// executes, and the runner whose scripted `claude --version` answers 2.1.270
// and whose Start plays the child. No network endpoint other than pfm's own
// loopback sink is reachable.
func writeFakeHarnessClaude(t *testing.T, child harnessChild) (string, deps.Runner) {
	t.Helper()
	path := neverRunClaude(t)
	fake := &deps.FakeRunner{}
	fake.Script([]string{path, "--version"}, deps.RunResult{Stdout: []byte("2.1.270 (Claude Code)\n")}, nil)
	return path, harnessChildRunner{FakeRunner: fake, child: child}
}

// neverRunClaude writes the executable the capture resolves as its `claude`
// and hands to the faked Start seam: a path, so no PATH lookup of `sh` and no
// real process.
func neverRunClaude(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "claude")
	if err := testjail.WriteExecutableNeverRun(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestHarnessCaptureReportsBypassWhenTheCLIAnswersWithoutHittingTheSink pins
// change C: a CLI that answers with a real, priced result and never contacts
// pfm's capture sink must be named CANNOT CAPTURE, never a generic
// CHECK FAILED — the doctor row that reports this never gets to guess whether
// the OAuth-only routing spent real money.
func TestHarnessCaptureReportsBypassWhenTheCLIAnswersWithoutHittingTheSink(t *testing.T) {
	binary, runner := writeFakeHarnessClaude(t, func(_ []string, opts deps.StartOptions) error {
		_, err := io.WriteString(
			opts.Stdout,
			`{"stop_reason":"end_turn","usage":{"input_tokens":12,"output_tokens":4},"result":"hi"}`+"\n",
		)
		return err
	})
	machine := config.Config{}
	machine.Claude.Binary = binary

	captured, err := driveHarnessCapture(t,
		t.Context(), t.TempDir(), machine, "sonnet", "", Dependencies{Runner: runner},
	)
	if !errors.Is(err, errHarnessBypassedSink) {
		t.Fatalf("captureHarnessPrompt error = %v, want errHarnessBypassedSink", err)
	}
	if captured.Prompt != "" {
		t.Fatalf("bypass capture carries a prompt body: %+v", captured)
	}

	line, warn := harnessPromptVerdict(strings.Repeat("0", 64), "fixture-baseline.md", captured.Prompt, err)
	if !warn || !strings.Contains(line, "CANNOT CAPTURE") {
		t.Fatalf("verdict = (%q, %v), want a CANNOT CAPTURE warning", line, warn)
	}
}

// TestHarnessCaptureRunsTheCLIInAThrowawayConfigDir pins change B: the
// capture launches with a fresh, per-capture CLAUDE_CONFIG_DIR — never the
// caller's real one — and removes it once the capture returns.
func TestHarnessCaptureRunsTheCLIInAThrowawayConfigDir(t *testing.T) {
	record := filepath.Join(t.TempDir(), "config-dir-seen.txt")
	binary, runner := writeFakeHarnessClaude(t, func(_ []string, opts deps.StartOptions) error {
		configDir, _ := childEnvValue(opts.Env, "CLAUDE_CONFIG_DIR")
		if err := os.WriteFile(record, []byte(configDir), 0o600); err != nil {
			return err
		}
		return errHarnessChildExit
	})
	machine := config.Config{}
	machine.Claude.Binary = binary

	home := t.TempDir()
	if _, err := driveHarnessCapture(t,
		t.Context(), home, machine, "sonnet", "", Dependencies{Runner: runner},
	); err == nil {
		t.Fatal("fake CLI never reaches the sink, want a capture error")
	}

	raw, err := os.ReadFile(record)
	if err != nil {
		t.Fatalf("fake CLI did not record CLAUDE_CONFIG_DIR: %v", err)
	}
	seen := strings.TrimSpace(string(raw))
	if seen == "" {
		t.Fatal("CLAUDE_CONFIG_DIR was empty — capture did not pin a throwaway config dir")
	}
	if seen == filepath.Join(home, ".claude") {
		t.Fatalf("CLAUDE_CONFIG_DIR = %q, want a fresh temp dir, not the real home config", seen)
	}
	if info, statErr := os.Stat(seen); statErr == nil {
		t.Fatalf(
			"throwaway CLAUDE_CONFIG_DIR %q still exists after capture (mode %s) — it must be removed",
			seen,
			info.Mode(),
		)
	} else if !os.IsNotExist(statErr) {
		t.Fatalf("stat throwaway CLAUDE_CONFIG_DIR %q: %v", seen, statErr)
	}
}

// TestHarnessCaptureNeverLoadsTheCallersProjectSettings pins the probe's own
// cwd: the CLI loads `.claude/settings.json` in its cwd as project settings,
// and their env block beats the probe's process env — run from a home whose
// user settings set ANTHROPIC_BASE_URL, the dummy key went to that URL and the
// capture failed with a 401. The fake CLI reports what a real one would load.
func TestHarnessCaptureNeverLoadsTheCallersProjectSettings(t *testing.T) {
	caller := t.TempDir()
	if err := os.MkdirAll(filepath.Join(caller, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	settings := `{"env":{"ANTHROPIC_BASE_URL":"http://127.0.0.1:1"}}`
	if err := os.WriteFile(filepath.Join(caller, ".claude", "settings.json"), []byte(settings), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(caller)
	record := filepath.Join(t.TempDir(), "project-settings-seen.txt")
	binary, runner := writeFakeHarnessClaude(t, func(_ []string, opts deps.StartOptions) error {
		seen := "none"
		if _, err := os.Stat(filepath.Join(opts.Dir, ".claude", "settings.json")); err == nil {
			seen = "loaded"
		}
		cwd, err := filepath.EvalSymlinks(opts.Dir)
		if err != nil {
			return err
		}
		if err := os.WriteFile(record, []byte(seen+" "+cwd), 0o600); err != nil {
			return err
		}
		return errHarnessChildExit
	})
	machine := config.Config{}
	machine.Claude.Binary = binary

	if _, err := driveHarnessCapture(t,
		t.Context(), t.TempDir(), machine, "sonnet", "", Dependencies{Runner: runner},
	); err == nil {
		t.Fatal("fake CLI never reaches the sink, want a capture error")
	}

	raw, err := os.ReadFile(record)
	if err != nil {
		t.Fatalf("fake CLI did not record its cwd: %v", err)
	}
	seen, cwd, _ := strings.Cut(string(raw), " ")
	if seen != "none" {
		t.Fatalf("capture ran in %q and its project settings would load, want a cwd of its own", cwd)
	}
}

func TestHarnessCaptureUsesRegistryProbeEnvironment(t *testing.T) {
	path := filepath.Join(t.TempDir(), "environment")
	t.Setenv("CLAUDE_CODE_USE_BEDROCK", "1")
	binary, runner := writeFakeHarnessClaude(t, func(_ []string, opts deps.StartOptions) error {
		seen := "clean"
		if _, set := childEnvValue(opts.Env, "CLAUDE_CODE_USE_BEDROCK"); set {
			seen = "leaked"
		}
		file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		defer func() { _ = file.Close() }()
		if _, err := file.WriteString(seen + "\n"); err != nil {
			return err
		}
		return errHarnessChildExit
	})
	machine := config.Config{}
	machine.Claude.Binary = binary
	_, _ = driveHarnessCapture(t,
		t.Context(), t.TempDir(), machine, "sonnet", "", Dependencies{Runner: runner},
	)
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(got)) != "clean" {
		t.Fatalf("probe environment = %q, want registry hygiene", got)
	}
}

// TestDoctorVerboseKeepsTheHarnessRunOutput pins change A: --verbose keeps
// the harness run's own stdout/stderr under /tmp/{project}/doctor/ — today
// that evidence is discarded and a timeout renders as bare prose no one can
// act on. The doctor captures every model into one verbose directory, so each
// model's evidence carries its alias and a later capture never overwrites an
// earlier one's; a failed row points at its own model's file.
func TestDoctorVerboseKeepsTheHarnessRunOutput(t *testing.T) {
	binary, runner := writeFakeHarnessClaude(t, func(argv []string, opts deps.StartOptions) error {
		_, err := fmt.Fprintf(opts.Stderr, "diagnostic-stderr-line %s\n", strings.Join(argv[1:], " "))
		if err != nil {
			return err
		}
		return errHarnessChildExit
	})
	machine := config.Config{}
	machine.Claude.Binary = binary

	verboseDir := t.TempDir()
	var got strings.Builder
	for _, alias := range []string{"sonnet", "opus"} {
		_, err := driveHarnessCapture(t,
			t.Context(), t.TempDir(), machine, alias, verboseDir, Dependencies{Runner: runner},
		)
		raw, readErr := os.ReadFile(filepath.Join(verboseDir, "harness-prompt-"+alias+".stderr"))
		fmt.Fprintf(&got, "%v\n%s%v\n", err, raw, readErr)
		for _, name := range []string{"harness-prompt-" + alias + ".stdout", "sink-hits-" + alias + ".txt"} {
			if _, err := os.Stat(filepath.Join(verboseDir, name)); err != nil {
				t.Errorf("%s not written: %v", name, err)
			}
		}
	}
	if got, want := rooted(
		got.String(),
		filepath.Dir(verboseDir),
	), "no API request reached the capture sink — see {root}/002/harness-prompt-sonnet.stderr (--verbose)\ncc headless run failed: exit status 1; stderr tail \"-builder\\\":\\\"name-only\\\",\\\"anthropic-skills:morning\\\":\\\"name-only\\\",\\\"anthropic-skills:pdf\\\":\\\"name-only\\\",\\\"anthropic-skills:pptx\\\":\\\"name-only\\\",\\\"anthropic-skills:skill-creator\\\":\\\"name-only\\\",\\\"anthropic-skills:xlsx\\\":\\\"name-only\\\",\\\"claude-api\\\":\\\"name-only\\\",\\\"claude-approvals\\\":\\\"name-only\\\",\\\"code-review\\\":\\\"name-only\\\",\\\"design:codebase\\\":\\\"name-only\\\",\\\"design:test-suite\\\":\\\"name-only\\\",\\\"design:ui-runbook\\\":\\\"name-only\\\",\\\"eval-builder\\\":\\\"name-only\\\",\\\"fewer-permission-prompts\\\":\\\"name-only\\\",\\\"h:gh\\\":\\\"name-only\\\",\\\"imagine\\\":\\\"name-only\\\",\\\"init\\\":\\\"name-only\\\",\\\"interaction-faults\\\":\\\"name-only\\\",\\\"keybindings-help\\\":\\\"name-only\\\",\\\"law:markdown\\\":\\\"name-only\\\",\\\"live-audit\\\":\\\"name-only\\\",\\\"loop\\\":\\\"name-only\\\",\\\"pfm:init\\\":\\\"name-only\\\",\\\"pfm:space\\\":\\\"name-only\\\",\\\"run\\\":\\\"name-only\\\",\\\"schedule\\\":\\\"name-only\\\",\\\"security-review\\\":\\\"name-only\\\",\\\"ship-local\\\":\\\"name-only\\\",\\\"simplify\\\":\\\"name-only\\\",\\\"steward\\\":\\\"name-only\\\",\\\"update-config\\\":\\\"name-only\\\",\\\"workflow-authoring\\\":\\\"name-only\\\"},\\\"skipAutoPermissionPrompt\\\":true,\\\"skipDangerousModePermissionPrompt\\\":true,\\\"skipWorkflowUsageWarning\\\":true,\\\"tui\\\":\\\"fullscreen\\\"}\"\ndiagnostic-stderr-line -p --model sonnet x --output-format json --strict-mcp-config --mcp-config {\"mcpServers\":{}} --max-turns 1 --exclude-dynamic-system-prompt-sections --settings {\"cleanupPeriodDays\":36500,\"env\":{\"ANTHROPIC_SMALL_FAST_MODEL\":\"claude-haiku-5-5\",\"CLAUDE_CODE_AUTO_COMPACT_WINDOW\":\"100000\",\"CLAUDE_CODE_DISABLE_BG_EXIT_HANDOFF\":\"1\",\"CLAUDE_CODE_DISABLE_FEEDBACK_SURVEY\":\"1\",\"CLAUDE_CODE_ENABLE_FUNCTION_HOOKS\":\"1\",\"CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS\":\"0\",\"CLAUDE_CODE_MAX_CONCURRENT_SUBAGENTS\":\"60\",\"CLAUDE_CODE_MAX_SUBAGENT_SPAWN_DEPTH\":\"8\",\"CLAUDE_CODE_MAX_WEB_SEARCHES_PER_SESSION\":\"9007199254740991\",\"CLAUDE_CODE_NATIVE_CURSOR\":\"1\",\"CLAUDE_CODE_RETRY_WATCHDOG\":\"1\",\"CLAUDE_CODE_STOP_HOOK_BLOCK_CAP\":\"2\",\"CLAUDE_CODE_TMUX_TRUECOLOR\":\"1\",\"CLAUDE_DISABLE_ADOPT\":\"1\",\"ENABLE_TOOL_SEARCH\":\"true\",\"GOD_SPEED_COLOR\":\"claude\"},\"outputStyle\":\"default\",\"showThinkingSummaries\":true,\"skillOverrides\":{\"anthropic-skills:android-widget-builder\":\"name-only\",\"anthropic-skills:built-in-browser\":\"name-only\",\"anthropic-skills:chrome-browser\":\"name-only\",\"anthropic-skills:computer-use\":\"name-only\",\"anthropic-skills:deep-research\":\"name-only\",\"anthropic-skills:docs\":\"name-only\",\"anthropic-skills:docx\":\"name-only\",\"anthropic-skills:google-workspace\":\"name-only\",\"anthropic-skills:import-memory\":\"name-only\",\"anthropic-skills:iphone-widget-builder\":\"name-only\",\"anthropic-skills:morning\":\"name-only\",\"anthropic-skills:pdf\":\"name-only\",\"anthropic-skills:pptx\":\"name-only\",\"anthropic-skills:skill-creator\":\"name-only\",\"anthropic-skills:xlsx\":\"name-only\",\"claude-api\":\"name-only\",\"claude-approvals\":\"name-only\",\"code-review\":\"name-only\",\"design:codebase\":\"name-only\",\"design:test-suite\":\"name-only\",\"design:ui-runbook\":\"name-only\",\"eval-builder\":\"name-only\",\"fewer-permission-prompts\":\"name-only\",\"h:gh\":\"name-only\",\"imagine\":\"name-only\",\"init\":\"name-only\",\"interaction-faults\":\"name-only\",\"keybindings-help\":\"name-only\",\"law:markdown\":\"name-only\",\"live-audit\":\"name-only\",\"loop\":\"name-only\",\"pfm:init\":\"name-only\",\"pfm:space\":\"name-only\",\"run\":\"name-only\",\"schedule\":\"name-only\",\"security-review\":\"name-only\",\"ship-local\":\"name-only\",\"simplify\":\"name-only\",\"steward\":\"name-only\",\"update-config\":\"name-only\",\"workflow-authoring\":\"name-only\"},\"skipAutoPermissionPrompt\":true,\"skipDangerousModePermissionPrompt\":true,\"skipWorkflowUsageWarning\":true,\"tui\":\"fullscreen\"}\n<nil>\nno API request reached the capture sink — see {root}/002/harness-prompt-opus.stderr (--verbose)\ncc headless run failed: exit status 1; stderr tail \"-builder\\\":\\\"name-only\\\",\\\"anthropic-skills:morning\\\":\\\"name-only\\\",\\\"anthropic-skills:pdf\\\":\\\"name-only\\\",\\\"anthropic-skills:pptx\\\":\\\"name-only\\\",\\\"anthropic-skills:skill-creator\\\":\\\"name-only\\\",\\\"anthropic-skills:xlsx\\\":\\\"name-only\\\",\\\"claude-api\\\":\\\"name-only\\\",\\\"claude-approvals\\\":\\\"name-only\\\",\\\"code-review\\\":\\\"name-only\\\",\\\"design:codebase\\\":\\\"name-only\\\",\\\"design:test-suite\\\":\\\"name-only\\\",\\\"design:ui-runbook\\\":\\\"name-only\\\",\\\"eval-builder\\\":\\\"name-only\\\",\\\"fewer-permission-prompts\\\":\\\"name-only\\\",\\\"h:gh\\\":\\\"name-only\\\",\\\"imagine\\\":\\\"name-only\\\",\\\"init\\\":\\\"name-only\\\",\\\"interaction-faults\\\":\\\"name-only\\\",\\\"keybindings-help\\\":\\\"name-only\\\",\\\"law:markdown\\\":\\\"name-only\\\",\\\"live-audit\\\":\\\"name-only\\\",\\\"loop\\\":\\\"name-only\\\",\\\"pfm:init\\\":\\\"name-only\\\",\\\"pfm:space\\\":\\\"name-only\\\",\\\"run\\\":\\\"name-only\\\",\\\"schedule\\\":\\\"name-only\\\",\\\"security-review\\\":\\\"name-only\\\",\\\"ship-local\\\":\\\"name-only\\\",\\\"simplify\\\":\\\"name-only\\\",\\\"steward\\\":\\\"name-only\\\",\\\"update-config\\\":\\\"name-only\\\",\\\"workflow-authoring\\\":\\\"name-only\\\"},\\\"skipAutoPermissionPrompt\\\":true,\\\"skipDangerousModePermissionPrompt\\\":true,\\\"skipWorkflowUsageWarning\\\":true,\\\"tui\\\":\\\"fullscreen\\\"}\"\ndiagnostic-stderr-line -p --model opus x --output-format json --strict-mcp-config --mcp-config {\"mcpServers\":{}} --max-turns 1 --exclude-dynamic-system-prompt-sections --settings {\"cleanupPeriodDays\":36500,\"env\":{\"ANTHROPIC_SMALL_FAST_MODEL\":\"claude-haiku-5-5\",\"CLAUDE_CODE_AUTO_COMPACT_WINDOW\":\"100000\",\"CLAUDE_CODE_DISABLE_BG_EXIT_HANDOFF\":\"1\",\"CLAUDE_CODE_DISABLE_FEEDBACK_SURVEY\":\"1\",\"CLAUDE_CODE_ENABLE_FUNCTION_HOOKS\":\"1\",\"CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS\":\"0\",\"CLAUDE_CODE_MAX_CONCURRENT_SUBAGENTS\":\"60\",\"CLAUDE_CODE_MAX_SUBAGENT_SPAWN_DEPTH\":\"8\",\"CLAUDE_CODE_MAX_WEB_SEARCHES_PER_SESSION\":\"9007199254740991\",\"CLAUDE_CODE_NATIVE_CURSOR\":\"1\",\"CLAUDE_CODE_RETRY_WATCHDOG\":\"1\",\"CLAUDE_CODE_STOP_HOOK_BLOCK_CAP\":\"2\",\"CLAUDE_CODE_TMUX_TRUECOLOR\":\"1\",\"CLAUDE_DISABLE_ADOPT\":\"1\",\"ENABLE_TOOL_SEARCH\":\"true\",\"GOD_SPEED_COLOR\":\"claude\"},\"outputStyle\":\"default\",\"showThinkingSummaries\":true,\"skillOverrides\":{\"anthropic-skills:android-widget-builder\":\"name-only\",\"anthropic-skills:built-in-browser\":\"name-only\",\"anthropic-skills:chrome-browser\":\"name-only\",\"anthropic-skills:computer-use\":\"name-only\",\"anthropic-skills:deep-research\":\"name-only\",\"anthropic-skills:docs\":\"name-only\",\"anthropic-skills:docx\":\"name-only\",\"anthropic-skills:google-workspace\":\"name-only\",\"anthropic-skills:import-memory\":\"name-only\",\"anthropic-skills:iphone-widget-builder\":\"name-only\",\"anthropic-skills:morning\":\"name-only\",\"anthropic-skills:pdf\":\"name-only\",\"anthropic-skills:pptx\":\"name-only\",\"anthropic-skills:skill-creator\":\"name-only\",\"anthropic-skills:xlsx\":\"name-only\",\"claude-api\":\"name-only\",\"claude-approvals\":\"name-only\",\"code-review\":\"name-only\",\"design:codebase\":\"name-only\",\"design:test-suite\":\"name-only\",\"design:ui-runbook\":\"name-only\",\"eval-builder\":\"name-only\",\"fewer-permission-prompts\":\"name-only\",\"h:gh\":\"name-only\",\"imagine\":\"name-only\",\"init\":\"name-only\",\"interaction-faults\":\"name-only\",\"keybindings-help\":\"name-only\",\"law:markdown\":\"name-only\",\"live-audit\":\"name-only\",\"loop\":\"name-only\",\"pfm:init\":\"name-only\",\"pfm:space\":\"name-only\",\"run\":\"name-only\",\"schedule\":\"name-only\",\"security-review\":\"name-only\",\"ship-local\":\"name-only\",\"simplify\":\"name-only\",\"steward\":\"name-only\",\"update-config\":\"name-only\",\"workflow-authoring\":\"name-only\"},\"skipAutoPermissionPrompt\":true,\"skipDangerousModePermissionPrompt\":true,\"skipWorkflowUsageWarning\":true,\"tui\":\"fullscreen\"}\n<nil>\n"; got != want {
		t.Errorf("capture errors and kept stderr = %q, want %q", got, want)
	}
}

// TestHarnessCaptureEnvStripsTheFleetHygieneList pins the capture's strip set
// to the fleet's one list plus ANTHROPIC_API_KEY: every inherited value of a
// listed name is dropped (the pinned sink values replace some of them), the
// nonessential-traffic switch is pinned on so remote feature flags hold their
// shipped defaults instead of switching the prompt between captures, and a
// name the list does not carry passes through.
func TestHarnessCaptureEnvStripsTheFleetHygieneList(t *testing.T) {
	const inherited = "inherited-sentinel"
	names := claudelaunch.Hygiene()
	environ := []string{"KEEP_ME=1"}
	for _, name := range names {
		environ = append(environ, name+"="+inherited)
	}
	got := claudelaunch.ProbeEnv(environ, "http://127.0.0.1:1", "/fixture/config")
	present := map[string]bool{}
	for _, entry := range got {
		name, value, _ := strings.Cut(entry, "=")
		present[name] = true
		if value == inherited {
			t.Errorf("capture env kept inherited %s", entry)
		}
	}
	if !present["KEEP_ME"] {
		t.Errorf("capture env %q dropped KEEP_ME, a name outside the strip list", got)
	}
	if !slices.Contains(got, "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1") {
		t.Errorf("capture env %q lacks CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1: remote flags pick the prompt", got)
	}
	for _, name := range []string{
		"CLAUDE_CODE_DISABLE_NONSTREAMING_FALLBACK",
		"CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY",
	} {
		if present[name] {
			t.Errorf("capture env %q carries %s", got, name)
		}
	}
}

// TestHarnessCaptureNamesAScratchDirItCouldNotRemove pins the capture's
// cleanup: a throwaway config dir that os.RemoveAll could not remove is named
// with its path and error on the doctor row and counts a warning, while the
// capture's own verdict still prints.
func TestHarnessCaptureNamesAScratchDirItCouldNotRemove(t *testing.T) {
	var left string
	previous := harnessRemoveAll
	harnessRemoveAll = func(path string) error {
		left = path
		return errors.New("fixture remove failure")
	}
	t.Cleanup(func() {
		harnessRemoveAll = previous
		if left != "" {
			_ = os.RemoveAll(left)
		}
	})
	binary := neverRunClaude(t)
	machine := config.Config{}
	machine.Claude.Binary = binary
	captured, err := driveHarnessCapture(t,
		t.Context(), t.TempDir(), machine, "sonnet", "", Dependencies{Runner: harnessCaptureHTTPRunner{binary: binary}},
	)
	configDir := strings.HasPrefix(filepath.Base(left), paths.SIDHarnessConfigDirPrefix)
	sum := sha256.Sum256([]byte(normalizeHarnessPrompt(captured.Prompt)))
	line, warn := harnessPromptVerdict(hex.EncodeToString(sum[:]), "fixture.md", captured.Prompt, err)
	if got, want := fmt.Sprintf(
		"%t %t %s",
		configDir,
		warn,
		rooted(line, left),
	), "true true doctor: harness-prompt: matches baseline fixture.md\ndoctor: harness-prompt scratch dir {root} not removed: fixture remove failure"; got != want {
		t.Errorf("config dir, warning, verdict = %q, want %q", got, want)
	}
}

// driveHarnessCapture runs captureHarnessPrompt on a fake clock the test steps
// through the capture's sink grace once the capture's own work is done.
func driveHarnessCapture(
	t *testing.T,
	ctx context.Context,
	home string,
	machine config.Config,
	model, verboseDir string,
	dependencies Dependencies,
) (HarnessCapture, error) {
	t.Helper()
	fake := clock.NewFake(time.Now())
	dependencies.Clock = fake
	var captured HarnessCapture
	var err error
	testwait.Drive(t, "the harness capture to return", fake, func() {
		captured, err = captureHarnessPrompt(ctx, home, machine, model, verboseDir, dependencies)
	})
	return captured, err
}

func TestHarnessCaptureVersionUsesWaitDelay(t *testing.T) {
	binary := neverRunClaude(t)
	fake := &deps.FakeRunner{}
	fake.Script([]string{binary, "--version"}, deps.RunResult{Stdout: []byte("2.1.fixture\n")}, nil)
	machine := config.Config{}
	machine.Claude.Binary = binary
	_, _ = driveHarnessCapture(t,
		t.Context(), t.TempDir(), machine, "sonnet", "", Dependencies{Runner: fake},
	)
	calls := fake.Calls()
	if len(calls) == 0 {
		t.Fatal("capture made no version call")
	}
	if got := calls[0].Opts.WaitDelay; got != 500*time.Millisecond {
		t.Fatalf("version RunOptions.WaitDelay = %s, want 500ms", got)
	}
}

func TestHarnessCaptureReturnsDecodedResultWithEvidenceWriteError(t *testing.T) {
	verboseDir := t.TempDir()
	if err := os.Mkdir(filepath.Join(verboseDir, "sink-hits-sonnet.txt"), 0o700); err != nil {
		t.Fatalf("make sink evidence directory: %v", err)
	}
	binary := neverRunClaude(t)
	runner := harnessCaptureHTTPRunner{binary: binary}
	machine := config.Config{}
	machine.Claude.Binary = binary
	captured, err := driveHarnessCapture(t,
		t.Context(), t.TempDir(), machine, "sonnet", verboseDir, Dependencies{Runner: runner},
	)
	if err == nil || !strings.Contains(err.Error(), "sink hit evidence") {
		t.Fatalf("capture error = %v, want sink evidence write error", err)
	}
	if captured.ResolvedModel != "fixture-model" || captured.Prompt == "" {
		t.Fatalf("capture = %+v, want decoded result preserved with evidence error", captured)
	}
}

type harnessCaptureHTTPRunner struct {
	binary string
}

func (runner harnessCaptureHTTPRunner) Run(
	_ context.Context,
	argv []string,
	_ deps.RunOptions,
) (deps.RunResult, error) {
	if len(argv) == 2 && argv[0] == runner.binary && argv[1] == "--version" {
		return deps.RunResult{Stdout: []byte("2.1.fixture\n")}, nil
	}
	return deps.RunResult{ExitCode: -1}, fmt.Errorf("unexpected Run argv %q", argv)
}

func (runner harnessCaptureHTTPRunner) LookPath(name string) (string, error) {
	return name, nil
}

func (runner harnessCaptureHTTPRunner) Start(
	_ context.Context,
	_ []string,
	options deps.StartOptions,
) (deps.Process, error) {
	for _, entry := range options.Env {
		if strings.HasPrefix(entry, "ANTHROPIC_BASE_URL=") {
			response, err := http.Post(
				strings.TrimPrefix(entry, "ANTHROPIC_BASE_URL=")+"/v1/messages",
				"application/json",
				strings.NewReader(
					`{"model":"fixture-model","system":[{"text":"captured fixture prompt"}]}`,
				),
			)
			if err != nil {
				return nil, err
			}
			_ = response.Body.Close()
			return harnessCaptureHTTPProcess{}, nil
		}
	}
	return nil, errors.New("capture runner missing ANTHROPIC_BASE_URL")
}

type harnessCaptureHTTPProcess struct{}

func (harnessCaptureHTTPProcess) Pid() int       { return 1 }
func (harnessCaptureHTTPProcess) Wait() error    { return nil }
func (harnessCaptureHTTPProcess) Release() error { return nil }
func (harnessCaptureHTTPProcess) StdinPipe() (io.WriteCloser, error) {
	return nil, errors.New("stdin pipe unavailable")
}

func (harnessCaptureHTTPProcess) StdoutPipe() (io.ReadCloser, error) {
	return nil, errors.New("stdout pipe unavailable")
}
func (harnessCaptureHTTPProcess) Kill() error                      { return nil }
func (harnessCaptureHTTPProcess) KillGroup() error                 { return nil }
func (harnessCaptureHTTPProcess) SignalGroup(syscall.Signal) error { return nil }

func TestVerboseHarnessCapturePreservesReviewEvidence(t *testing.T) {
	for _, blocked := range []bool{false, true} {
		t.Run(fmt.Sprint(blocked), func(t *testing.T) {
			binary := neverRunClaude(t)
			machine := config.Config{}
			machine.Claude.Binary = binary
			dir := t.TempDir()
			path := filepath.Join(dir, "harness-prompt-sonnet.request.json")
			if blocked {
				if err := os.Mkdir(path, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			captured, err := driveHarnessCapture(t,
				t.Context(),
				t.TempDir(),
				machine,
				"sonnet",
				dir,
				Dependencies{Runner: harnessCaptureHTTPRunner{binary: binary}},
			)
			if blocked {
				// The capture is still judged; the unwritten evidence is a line beside its verdict.
				sum := sha256.Sum256([]byte(normalizeHarnessPrompt(captured.Prompt)))
				line, warn := harnessPromptVerdict(hex.EncodeToString(sum[:]), "fixture.md", captured.Prompt, err)
				want := "doctor: harness-prompt: matches baseline fixture.md\n" +
					"doctor: harness-prompt --verbose request evidence not written: " +
					"write verbose output harness-prompt-sonnet.request.json: open " + path + ": is a directory"
				if line != want || !warn {
					t.Fatalf("verdict = (%q, %v), want (%q, true)", line, warn, want)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			decoded, err := decodeHarnessCapture(raw)
			if err != nil {
				t.Fatal(err)
			}
			if decoded.Prompt != captured.Prompt || decoded.ResolvedModel != captured.ResolvedModel {
				t.Fatalf("review evidence differs: %+v vs %+v", decoded, captured)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm() != 0o600 {
				t.Fatalf("capture permission=%o", info.Mode().Perm())
			}
		})
	}
}
