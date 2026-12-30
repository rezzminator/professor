package run

import (
	"context"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/action"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

func ompMachine(t *testing.T) pfmconfig.Config {
	t.Helper()
	return pfmconfig.Config{
		OMP:         pfmconfig.OMP{Binary: engineBinary(t)},
		OMPAccounts: []pfmconfig.OMPAccount{{ID: 1, Home: filepath.Join(t.TempDir(), "agent")}},
	}
}

const (
	ompHeader = `{"type":"session","id":"019f0000-0000-7000-8000-00000000000a","cwd":"/fixture"}` + "\n"
	ompEnd    = `{"type":"agent_end","messages":[],"isTerminal":true,"yielded":true}` + "\n"
)

func ompMessage(text, stop, failure, cost string) string {
	return `{"type":"message_end","message":{"role":"assistant","provider":"lab","model":"large",` +
		`"content":[{"type":"thinking","thinking":"private"},{"type":"text","text":"` + text + `"}],` +
		`"usage":{"input":10,"output":3,"cacheRead":5,"cacheWrite":2,"cost":{"total":` + cost + `}},` +
		`"stopReason":"` + stop + `","errorMessage":"` + failure + `"}}` + "\n"
}

func TestRunOMP(t *testing.T) {
	headlessJail(t)
	t.Setenv("OMP_PROFILE", "other")
	t.Setenv("PI_SESSION_ID", "a-parent")
	runner := fakeEngine(deps.StartOutput{Stdout: ompHeader +
		`{"type":"message_end","message":{"role":"user","content":"hi"}}` + "\n" +
		ompMessage("half", "error", "overloaded", "0.25") + `{"type":"auto_retry_start","attempt":1}` + "\n" +
		ompMessage("done", "stop", "", "0.5") + ompEnd})
	machine := ompMachine(t)
	result := mustRun(t, Request{
		Config: machine, Engine: pfmengine.OMP, Model: "lab/large", Effort: "High",
		Prompt: "--tools is a word", NoSessionPersistence: true, Runner: runner,
	})
	start := onlyStart(t, runner)
	want := []string{
		machine.OMP.Binary,
		"-p",
		"--mode",
		"json",
		"--model",
		"lab/large",
		"--thinking",
		"high",
		"--no-session",
	}
	equal(t, "argv", start.Argv, want)
	prompt, err := io.ReadAll(start.Opts.Stdin)
	must(t, err)
	equal(t, "stdin", string(prompt), "--tools is a word")
	if !slices.Contains(start.Opts.Env, "PI_CODING_AGENT_DIR="+machine.OMPAccounts[0].Home) ||
		slices.Contains(
			start.Opts.Env,
			"OMP_PROFILE=other",
		) || slices.Contains(start.Opts.Env, "PI_SESSION_ID=a-parent") {
		t.Errorf("omp's environment does not name its account alone: %q", start.Opts.Env)
	}
	equal(t, "answer", result.Answer, "done")
	equal(t, "session", result.SessionID, "019f0000-0000-7000-8000-00000000000a")
	equal(t, "model", result.Model, "lab/large")
	equal(t, "usage", *result.Usage, TokenUsage{Input: 20, CachedInput: 10, CacheCreation: 4, Output: 6})
	equal(t, "cost", *result.TotalCostUSD, 0.75)
}

// With no model or effort asked for, omp's own settings choose both.
func TestRunOMPOnItsOwnSettings(t *testing.T) {
	headlessJail(t)
	runner := fakeEngine(deps.StartOutput{Stdout: ompHeader + ompMessage("ok", "stop", "", "0") + ompEnd})
	machine := ompMachine(t)
	mustRun(t, Request{Config: machine, Engine: pfmengine.OMP, Prompt: "hi", Runner: runner})
	equal(t, "argv", onlyStart(t, runner).Argv, []string{machine.OMP.Binary, "-p", "--mode", "json"})
}

func TestRunOMPNamesTheEnginesError(t *testing.T) {
	headlessJail(t)
	for _, test := range []struct {
		name, stdout, want string
		exit               error
	}{
		{
			name: "a turn that failed", stdout: ompHeader + ompMessage("", "error", "no credits", "0") + ompEnd,
			want: "omp ended its turn on an error: no credits",
		},
		{
			name: "a stream cut short", stdout: ompHeader + ompMessage("half", "stop", "", "0"),
			want: "missing terminal agent_end event in headless output from omp",
		},
		{
			name: "a run that goes on", want: "missing terminal agent_end event in headless output from omp",
			stdout: ompHeader + ompMessage("half", "stop", "", "0") + `{"type":"agent_end","isTerminal":false}` + "\n",
		},
		{name: "no answer", stdout: ompHeader + ompEnd, want: "om headless output contains no answer"},
	} {
		runner := fakeEngine(deps.StartOutput{Stdout: test.stdout})
		result, err := Run(context.Background(), Request{
			Config: ompMachine(t), Engine: pfmengine.OMP, Prompt: "hi", Runner: runner,
		})
		if err == nil || err.Error() != test.want || !result.IsError {
			t.Errorf("%s: %v (is error %v), want %q", test.name, err, result.IsError, test.want)
		}
	}
}

// A non-zero exit still tells what the events say of the error, the session and the cost.
func TestRunOMPReadsAFailedExit(t *testing.T) {
	headlessJail(t)
	stdout := ompHeader + ompMessage("", "error", "signed out", "0.5") + ompEnd
	runner := fakeEngine(deps.StartOutput{Stdout: stdout, ExitCode: 1})
	result, err := Run(context.Background(), Request{
		Config: ompMachine(t), Engine: pfmengine.OMP, Prompt: "hi", Runner: runner,
	})
	if err == nil || !result.IsError {
		t.Fatalf("a failed run reads %v, is error %v", err, result.IsError)
	}
	equal(t, "diagnostics", result.Diagnostics, []string{
		"stdout: " + strings.TrimSpace(stdout), "engine error: omp ended its turn on an error: signed out",
	})
	equal(t, "session", result.SessionID, "019f0000-0000-7000-8000-00000000000a")
	equal(t, "cost", *result.TotalCostUSD, 0.5)
}

func TestRunOMPRefusesWhatWouldChangeItsContext(t *testing.T) {
	headlessJail(t)
	text := "x"
	for _, test := range []struct {
		change func(*Request)
		want   string
	}{
		{func(r *Request) { r.SystemPrompt = &text }, "; drop --system"},
		{func(r *Request) { r.Tools = &text }, "; drop --tools"},
		{func(r *Request) { r.Schema = []byte(`{"type":"object"}`) }, "; drop --schema"},
		{func(r *Request) { r.SettingsSources = &text }, "; drop --setting-sources"},
		{func(r *Request) { r.StrictMCP = true }, "; drop --strict-mcp-config"},
		{func(r *Request) { r.Sealed, r.SystemPrompt = true, &text }, "; drop --sealed, --system"},
		{func(r *Request) { r.Args = []string{"--append-system-prompt", "x"} }, "; drop --append-system-prompt"},
		{func(r *Request) { r.Args = []string{"--skill=x"}; r.Native = true }, "; drop --skill"},
	} {
		request := Request{
			Config: ompMachine(
				t,
			),
			Engine:           pfmengine.OMP,
			Prompt:           "hi",
			AllowUnsupported: true,
			Runner:           &deps.FakeRunner{},
		}
		test.change(&request)
		_, err := Run(context.Background(), request)
		if want := action.ErrOMPOwnContext.Error() + test.want; errText(err) != want {
			t.Errorf("error %q, want %q", errText(err), want)
		}
	}
	request := Request{Config: ompMachine(t), Engine: pfmengine.OMP, Effort: "ultra", Runner: &deps.FakeRunner{}}
	_, err := Run(context.Background(), request)
	equal(t, "an unknown effort", errText(err),
		`unknown omp effort "ultra" (want off, minimal, low, medium, high, xhigh, max, persistent, auto)`)
}
