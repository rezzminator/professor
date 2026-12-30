package action

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/workbench"
)

const ompSessionFixture = "019f0000-0000-7000-8000-00000000000a"

func ompRequest(t *testing.T) HeadlessRequest {
	t.Helper()
	home := t.TempDir()
	machine := testMachineConfig(home)
	machine.OMPAccounts = []pfmconfig.OMPAccount{{ID: 1, Home: filepath.Join(home, ".omp", "agent")}}
	return HeadlessRequest{
		Engine: pfmengine.OMP, Name: "w1", CWD: filepath.Join(home, "work"), Home: home,
		PrimaryAccount: 1, Config: machine,
	}
}

// Each omp launch is exactly these words, and none of them puts anything into omp's context.
func TestPlanOMPCommandLine(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(*HeadlessRequest)
		want   []string
		binary string
	}{
		{name: "new", change: func(*HeadlessRequest) {}, want: []string{}},
		{
			name:   "under a given id",
			change: func(r *HeadlessRequest) { r.SessionID = ompSessionFixture },
			want:   []string{"--session-id", ompSessionFixture},
		},
		{
			name: "a prompt that reads as a flag",
			change: func(r *HeadlessRequest) {
				r.Model, r.Effort, r.Prompt = "lab/large", "XHigh", "--system-prompt 'x'\nnext line"
			},
			want: []string{"--model", "lab/large", "--thinking", "xhigh", "--", "--system-prompt 'x'\nnext line"},
		},
		{
			name: "resumed, its extension kept",
			change: func(r *HeadlessRequest) {
				r.ResumeSessionID, r.KeptArgs = ompSessionFixture, []string{"-e", "/x/omp.js"}
			},
			want: []string{"--resume", ompSessionFixture, "-e", "/x/omp.js"},
		},
		{
			name:   "in the home folder, which omp leaves unless told not to",
			change: func(r *HeadlessRequest) { r.CWD = r.Home },
			want:   []string{"--allow-home"},
		},
		{
			name:   "a configured binary",
			change: func(r *HeadlessRequest) { r.Config.OMP.Binary = "/opt/omp" },
			want:   []string{}, binary: "/opt/omp",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := ompRequest(t)
			test.change(&request)
			plan, err := PlanOMP(request)
			if err != nil {
				t.Fatal(err)
			}
			binary := test.binary
			if binary == "" {
				binary = "omp"
			}
			if !slices.Equal(plan.SeatRun.Args, test.want) || plan.SeatRun.Binary != binary || plan.Binary != binary ||
				plan.SeatRun.CWD != request.CWD || plan.Engine != pfmengine.OMP {
				t.Errorf("PlanOMP = %+v, want args %q of %s in %s", plan.SeatRun, test.want, binary, request.CWD)
			}
			home := request.Config.OMPAccounts[0].Home
			if got := lastEnvironmentValueNative(plan.SeatRun.Env, "PI_CODING_AGENT_DIR"); got != home {
				t.Errorf("PI_CODING_AGENT_DIR = %q, want the account's %q", got, home)
			}
			for _, name := range []string{"OMP_PROFILE", "PI_SESSION_ID", "OMP_BASH_SESSION"} {
				if !slices.Contains(plan.SeatRun.Unset, name) {
					t.Errorf("%s of the shell it was born in reaches the chat", name)
				}
			}
			if err := CheckOMPArgs(plan.SeatRun.Args); err != nil {
				t.Errorf("a planned command carries a context flag: %v", err)
			}
			for _, entry := range plan.SeatRun.Env {
				if name, _, _ := strings.Cut(entry, "="); strings.Contains(name, "PROMPT") {
					t.Errorf("the launch environment carries a prompt: %q", entry)
				}
			}
		})
	}
}

func TestPlanOMPRefuses(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(*HeadlessRequest)
		want   string
	}{
		{
			"a prompt channel", func(r *HeadlessRequest) { r.PromptChannel = "You are Professor." },
			ErrOMPOwnContext.Error(),
		},
		{
			"an unknown effort", func(r *HeadlessRequest) { r.Effort = "ultra" },
			`unknown omp effort "ultra" (want off, minimal, low, medium, high, xhigh, max, persistent, auto)`,
		},
		{
			"an account outside the roster", func(r *HeadlessRequest) { r.PrimaryAccount = 9 },
			"requested omp account 9 is not in the configured roster",
		},
		{
			"a context flag", func(r *HeadlessRequest) { r.KeptArgs = []string{"--tools=read"} },
			ErrOMPOwnContext.Error() + "; drop --tools",
		},
		{"a NUL", func(r *HeadlessRequest) { r.ResumeSessionID = "a\x00b" }, errActionNUL.Error()},
	} {
		request := ompRequest(t)
		test.change(&request)
		if _, err := PlanOMP(request); err == nil || err.Error() != test.want {
			t.Errorf("%s: error %v, want %q", test.name, err, test.want)
		}
	}
}

func TestCheckOMPArgsRefusesEveryContextFlag(t *testing.T) {
	for _, flag := range []string{
		"--system-prompt", "--system-prompt-template", "--append-system-prompt", "--skill", "--skills", "--tools",
		"--output-schema",
	} {
		for _, args := range [][]string{{"--model", "m", flag, "x"}, {flag + "=x"}} {
			want := ErrOMPOwnContext.Error() + "; drop " + flag
			if err := CheckOMPArgs(args); !errors.Is(err, ErrOMPOwnContext) || err.Error() != want {
				t.Errorf("CheckOMPArgs(%q) = %v, want %q", args, err, want)
			}
		}
		if err := CheckOMPArgs([]string{"--", flag}); err != nil {
			t.Errorf("a prompt spelled %s was refused: %v", flag, err)
		}
	}
}

func TestOMPKeptChoices(t *testing.T) {
	model, effort, kept, dropped, err := OMPKeptChoices([]string{
		"--session-id", ompSessionFixture, "--model=lab/large", "--thinking", "high", "-e", "/x/omp.js", "--allow-home",
		"--no-lsp", "--", "--model", "prompt",
	})
	wantDropped := []string{"saved launch flag --no-lsp is not one a relaunch keeps; dropped"}
	if err != nil || model != "lab/large" || effort != "high" || !slices.Equal(kept, []string{"-e", "/x/omp.js"}) ||
		!slices.Equal(dropped, wantDropped) {
		t.Errorf("kept %q %q %q, dropped %q, %v", model, effort, kept, dropped, err)
	}
}

// omp ends every process that still carries its shell's tag, so no chat born there may.
func TestWithoutOMPToolShell(t *testing.T) {
	shell := []string{
		"HOME=/h", "OMPCODE=1", "OMP_BASH_SESSION=a@1", "PI_SESSION_ID=a", "CI=true", "GIT_EDITOR=true",
		"PI_CACHE_RETENTION=short",
	}
	if got := WithoutOMPToolShell(shell); !slices.Equal(got, []string{"HOME=/h"}) {
		t.Errorf("an omp shell's environment leaves %q", got)
	}
	runner := []string{"HOME=/h", "CI=true", "PI_CACHE_RETENTION=short"}
	if got := WithoutOMPToolShell(runner); !slices.Equal(got, runner) {
		t.Errorf("a CI runner's own environment became %q", got)
	}
}

// A new omp chat in a workbench is refused; one already there resumes on omp's own context.
func TestLaunchPersonaRefusesOMPInAWorkbench(t *testing.T) {
	_, bench := actionWorkbenchFixture(t, `{"prompt":"scribe.md"}`)
	_, _, err := LaunchPersona(bench, t.TempDir(), pfmengine.OMP, workbench.New)
	if !errors.Is(err, workbench.ErrNoPersona) {
		t.Errorf("a new omp chat in a workbench: %v", err)
	}
	persona, _, err := LaunchPersona(bench, t.TempDir(), pfmengine.OMP, workbench.Resume)
	if err != nil || persona.Applies() {
		t.Errorf("a resumed omp chat in a workbench: %+v, %v", persona, err)
	}
}
