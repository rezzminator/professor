package chatrouter

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/cmdparse"
	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

func TestSplitOwnArgsKeepsWhatCrosschatDoesNotSet(t *testing.T) {
	for _, test := range []struct {
		args          []string
		kept          []string
		model, effort string
	}{
		{
			args: []string{"--session-id", "s-1", "--settings", "{}", "--name", "w1", "-n", "w1", "--verbose"},
			kept: []string{"--settings", "{}", "--verbose"},
		},
		{args: []string{"--model", "opus", "--effort", "high", "--verbose"}, kept: []string{"--verbose"}, model: "opus", effort: "high"},
		{
			args: []string{"-c", `model_reasoning_effort="low"`, "-c", "tui=1", "--model", "gpt"},
			kept: []string{"-c", "tui=1"}, model: "gpt", effort: "low",
		},
		{
			args: []string{"--model", "lab/large", "--thinking", "auto", "--allow-home"},
			kept: []string{"--allow-home"}, model: "lab/large", effort: "auto",
		},
		{args: []string{"--remote-control", "--model"}, kept: []string{"--remote-control"}},
		{},
	} {
		kept, model, effort := splitOwnArgs(test.args)
		if !slices.Equal(kept, test.kept) || model != test.model || effort != test.effort {
			t.Errorf("splitOwnArgs(%q) = %q, %q, %q; want %q, %q, %q",
				test.args, kept, model, effort, test.kept, test.model, test.effort)
		}
	}
}

// The launch line is pfm's whole plan less what crosschat sets on a chat itself, and hands the launcher the names it
// needs; a request its engine does not take is a usage error, a machine that cannot start it another.
func TestLaunch(t *testing.T) {
	fiveMinutes := false
	claudeArgs := []string{
		"--remote-control", "w1", "--settings", "{settings}", "--allow-dangerously-skip-permissions",
		"--dangerously-skip-permissions",
	}
	claudeEnv := func(account, cache string) []string {
		return []string{
			"CLAUDE_CONFIG_DIR={home}/.cc/" + account, "CACHE_LIVE_CONTROL_MAIN_TTL=" + cache, "PFM_COST_LEDGER=failed",
		}
	}
	claudeRecipe := func(change func(*SeatRecipe)) SeatRecipe {
		recipe := SeatRecipe{Engine: pfmengine.Claude, Binary: "claude", Name: "w1", Terminal: "tmux"}
		change(&recipe)
		return recipe
	}
	same := func(*SeatRecipe) {}
	for _, test := range []struct {
		name          string
		input         LaunchInput
		breaks        func(t *testing.T, rig *birthRig)
		home          string
		model, effort string
		args, env     []string
		recipe        SeatRecipe
		wantErr       string
		usage         bool
	}{
		{
			name: "claude", input: LaunchInput{Name: "w1"}, home: "{home}/.cc/1", args: claudeArgs,
			env: claudeEnv("1", "1h"), recipe: claudeRecipe(same),
		},
		{
			name: "the second account, a five-minute cache, model and effort", home: "{home}/.cc/2", model: "opus", effort: "high",
			input: LaunchInput{Name: "w1", Account: 2, Cache1H: &fiveMinutes, Model: "opus", Effort: "HIGH"},
			args:  claudeArgs, env: claudeEnv("2", "5m"), recipe: claudeRecipe(same),
		},
		{
			name: "a prompt of its own, a parent, a space",
			input: LaunchInput{
				Name: "w1", Automatic: true, PromptChannel: "{home}/role.md", Parent: "s-p", BranchOf: "s-b", Space: "glass",
			},
			home: "{home}/.cc/1", env: claudeEnv("1", "1h"),
			args: slices.Insert(slices.Clone(claudeArgs), 4, "--system-prompt-file", "{home}/role.md"),
			recipe: claudeRecipe(func(recipe *SeatRecipe) {
				recipe.Automatic, recipe.Parent, recipe.BranchOf, recipe.Space = true, "s-p", "s-b", "glass"
			}),
		},
		{
			name: "without a name", home: "{home}/.cc/1", env: claudeEnv("1", "1h"), args: claudeArgs[2:],
			recipe: claudeRecipe(func(recipe *SeatRecipe) { recipe.Name = "" }),
		},
		{
			name: "codex", input: LaunchInput{Engine: pfmengine.Codex, Name: "w1", Effort: "high"},
			home: "{home}/.codex", effort: "high", env: []string{"CODEX_HOME={home}/.codex"},
			recipe: SeatRecipe{Engine: pfmengine.Codex, Binary: "codex", Name: "w1", Terminal: "tmux"},
		},
		{
			name: "omp, nothing of pfm's on its line", home: "{home}/.omp/agent", model: "lab/large", effort: "xhigh",
			input:  LaunchInput{Engine: pfmengine.OMP, Name: "w1", Model: "lab/large", Effort: "XHigh"},
			env:    []string{"PI_CODING_AGENT_DIR={home}/.omp/agent"},
			recipe: SeatRecipe{Engine: pfmengine.OMP, Binary: "omp", Name: "w1", Terminal: "tmux"},
		},
		{
			name: "omp on a five-minute cache", home: "{home}/.omp/agent",
			input:  LaunchInput{Engine: pfmengine.OMP, Name: "w1", Cache1H: &fiveMinutes},
			env:    []string{"PI_CODING_AGENT_DIR={home}/.omp/agent", "PI_CACHE_RETENTION=short"},
			recipe: SeatRecipe{Engine: pfmengine.OMP, Binary: "omp", Name: "w1", Terminal: "tmux"},
		},
		{
			name: "a prompt channel for omp", usage: true,
			input:   LaunchInput{Engine: pfmengine.OMP, Name: "w1", PromptChannel: "{home}/role.md"},
			wantErr: "omp keeps its own context: it takes no role, workbench persona or system prompt from Professor",
		},
		{
			name: "an effort Claude has not", input: LaunchInput{Name: "w1", Effort: "galactic"}, usage: true,
			wantErr: `unknown Claude effort "galactic" (want low, medium, high, xhigh or max)`,
		},
		{
			name: "an account outside the roster", input: LaunchInput{Name: "w1", Account: 9}, usage: true,
			wantErr: "primary account 9 is not in the configured roster",
		},
		{
			name: "codex logged out", input: LaunchInput{Engine: pfmengine.Codex, Name: "w1"},
			breaks: func(t *testing.T, rig *birthRig) {
				if err := os.Remove(filepath.Join(rig.verbs.Runtime.Paths.Home, ".codex", "auth.json")); err != nil {
					t.Fatal(err)
				}
			},
			wantErr: "Codex account 1: {home}/.codex/auth.json must contain tokens.access_token with tokens.account_id, " +
				"or OPENAI_API_KEY — run codex login",
		},
		{
			name: "no engine on this machine", input: LaunchInput{Name: "w1"},
			breaks: func(_ *testing.T, rig *birthRig) {
				host := &deps.FakeRunner{}
				host.ScriptLookPath("claude", "", errors.New("not found"))
				rig.verbs.Runner = host
			},
			wantErr: `engine binary "claude" is not reachable from this process's PATH: not found — a systemd user service ` +
				"starts with systemd's default PATH; pin an absolute <engine>.binary in the machine config or extend the unit's " +
				"Environment=PATH",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			rig := bearing(t)
			if test.breaks != nil {
				test.breaks(t, rig)
			}
			home := rig.verbs.Runtime.Paths.Home
			input := test.input
			input.Directory, input.Terminal = rig.dir, "tmux"
			if input.PromptChannel != "" { // a prompt file that is gone is left out
				input.PromptChannel = strings.ReplaceAll(input.PromptChannel, "{home}", home)
				if err := os.WriteFile(input.PromptChannel, []byte("role"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if input.Engine == "" {
				input.Engine = pfmengine.Claude
			}
			if input.Account == 0 {
				input.Account = 1
			}
			launch, err := rig.verbs.launch(input)
			plain := func(text string) string { return strings.ReplaceAll(text, home, "{home}") }
			if message := plain(
				errText(err),
			); message != test.wantErr ||
				errors.As(err, new(UsageError)) != test.usage {
				t.Fatalf(
					"launch error = %q (usage %v), want %q (usage %v)",
					message,
					!test.usage,
					test.wantErr,
					test.usage,
				)
			}
			if err != nil {
				return
			}
			var env []string
			var recipe SeatRecipe
			var names []string
			for _, entry := range launch.Env {
				name, value, _ := strings.Cut(entry, "=")
				switch name {
				case EnvSeatRecipe:
					if recipe, err = DecodeSeatRecipe(value); err != nil {
						t.Fatal(err)
					}
					continue
				case "PATH", "CLAUDE_CODE_SHELL": // this machine's own
				default:
					env = append(env, plain(entry))
				}
				names = append(names, name)
			}
			args := slices.Clone(launch.Args)
			for index := range args {
				args[index] = plain(args[index])
			}
			if at := slices.Index(args, "--settings"); at >= 0 {
				if !json.Valid([]byte(args[at+1])) {
					t.Errorf("--settings %q is no JSON", args[at+1])
				}
				args[at+1] = "{settings}"
			}
			if test.input.Engine == pfmengine.Codex {
				args = nil // TestCodexArgs holds them
			}
			if !slices.Equal(recipe.Env, names) {
				t.Errorf("the recipe names %q of the environment, want %q", recipe.Env, names)
			}
			recipe.Env, recipe.Unset, recipe.CostLedger = nil, nil, false
			if plain(launch.Home) != test.home || launch.Model != test.model || launch.Effort != test.effort ||
				!slices.Equal(
					args,
					test.args,
				) || !slices.Equal(env, test.env) || !reflect.DeepEqual(recipe, test.recipe) {
				t.Fatalf("launch = home %s, model %q, effort %q\nargs %q\nenv %q\nrecipe %+v\n"+
					"want home %s, model %q, effort %q\nargs %q\nenv %q\nrecipe %+v",
					plain(launch.Home), launch.Model, launch.Effort, args, env, recipe,
					test.home, test.model, test.effort, test.args, test.env, test.recipe)
			}
			script, err := os.ReadFile(launch.Bin)
			if err != nil {
				t.Fatal(err)
			}
			self, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			line := "exec " + cmdparse.Quote(self) + ` internal seat-engine "$@"`
			want := "#!/bin/sh\ncase \"${TMUX_PANE:+${SHELL##*/}}\" in\nzsh) exec \"$SHELL\" -c " + cmdparse.Quote(
				line,
			) +
				" seat-engine \"$@\" ;;\nesac\n" + line + "\n"
			if string(script) != want {
				t.Fatalf("the seat launcher is %q, want %q", script, want)
			}
		})
	}
}
