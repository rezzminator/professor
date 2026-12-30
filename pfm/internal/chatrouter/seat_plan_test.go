package chatrouter

import (
	"cmp"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// A chat crosschat starts by its own settings gets the launch line of the account whose home it names, and what its
// caller asked for in crosschat's words stands.
func TestPlanSeat(t *testing.T) {
	const session = "a1000000-1111-4111-8111-111111111111"
	fleet := []string{
		"--settings", "{settings}", "--allow-dangerously-skip-permissions", "--dangerously-skip-permissions",
	}
	named := append([]string{"--remote-control", "w1"}, fleet...)
	claude := func(change func(*SeatRecipe)) SeatRecipe {
		recipe := SeatRecipe{Engine: pfmengine.Claude, Binary: "claude", Terminal: "tmux"}
		change(&recipe)
		return recipe
	}
	unnamed := claude(func(*SeatRecipe) {})
	codex := SeatRecipe{Engine: pfmengine.Codex, Binary: "codex", Terminal: "tmux"}
	born := []string{"--session-id", session}
	for _, test := range []struct {
		name    string
		engine  pfmengine.ID // Claude when empty
		args    []string
		given   map[string]string // what crosschat gave the chat, {home} standing for the home directory
		env     map[string]string // what its terminal holds beside that
		primary int               // 1 when 0
		role    string            // the agent file at this path under the home, holding "ROLE"
		prompt  string            // the systemPrompt policy
		want    []string
		wantEnv []string
		recipe  SeatRecipe
		wantErr string
	}{
		{
			name: "the account whose home crosschat names", args: append(born, "-n", "w1", "--", "--hi"),
			given: map[string]string{"CLAUDE_CONFIG_DIR": "{home}/.cc/2"},
			want:  slices.Concat(named, born, []string{"-n", "w1", "--", "--hi"}),
			wantEnv: []string{
				"CLAUDE_CONFIG_DIR={home}/.cc/2", "CACHE_LIVE_CONTROL_MAIN_TTL=1h", "PFM_COST_LEDGER=failed",
			},
			recipe: claude(func(recipe *SeatRecipe) { recipe.Name = "w1" }),
		},
		{
			name: "no home: the primary, not the one its terminal inherited", args: born, primary: 2,
			env:  map[string]string{"CLAUDE_CONFIG_DIR": "{home}/.cc/1", "ENABLE_PROMPT_CACHING_1H": "1"},
			want: slices.Concat(fleet, born),
			wantEnv: []string{
				"CLAUDE_CONFIG_DIR={home}/.cc/2", "CACHE_LIVE_CONTROL_MAIN_TTL=1h", "PFM_COST_LEDGER=failed",
			},
			recipe: unnamed,
		},
		{
			name: "a home of no account", args: append(born, "--model", "opus"),
			given: map[string]string{"CLAUDE_CONFIG_DIR": "{home}/other", "K": "V"},
			want:  append(slices.Clone(born), "--model", "opus"), wantEnv: []string{"K=V", "CLAUDE_CONFIG_DIR={home}/other"},
			recipe: unnamed,
		},
		{
			name: "a five-minute cache, a variable, a model and an effort",
			args: slices.Concat(born, []string{"--model", "opus", "--effort", "HIGH", "--add-dir", "/x", "--", "--model"}),
			given: map[string]string{
				"CLAUDE_CONFIG_DIR": "{home}/.cc/1", "FORCE_PROMPT_CACHING_5M": "1", "ENABLE_PROMPT_CACHING_1H": "0",
				"PFM_COST_LEDGER": "mine",
			},
			want: slices.Concat(
				fleet, []string{"--model", "opus", "--effort", "high"}, born, []string{"--add-dir", "/x", "--", "--model"},
			),
			wantEnv: []string{
				"CLAUDE_CONFIG_DIR={home}/.cc/1", "CACHE_LIVE_CONTROL_MAIN_TTL=5m", "ENABLE_PROMPT_CACHING_1H=0",
				"FORCE_PROMPT_CACHING_5M=1", "PFM_COST_LEDGER=mine",
			},
			recipe: unnamed,
		},
		{
			name: "a registered role", args: append(born, "--agent", "scout"), role: ".claude/agents/scout.md",
			prompt: pfmconfig.SystemPromptProfessor,
			want: slices.Concat(
				fleet[:2], []string{"--system-prompt-file", "{home}/sid/role-prompt-" + session + ".md"}, fleet[2:], born,
			),
			wantEnv: []string{
				"CLAUDE_CONFIG_DIR={home}/.cc/1", "CACHE_LIVE_CONTROL_MAIN_TTL=1h", "PFM_COST_LEDGER=failed",
			},
			recipe: unnamed,
		},
		{
			name: "a role on an account without the fleet prompt is Claude's own", args: append(born, "--agent", "scout"),
			want: slices.Concat(fleet, born, []string{"--agent", "scout"}),
			wantEnv: []string{
				"CLAUDE_CONFIG_DIR={home}/.cc/1", "CACHE_LIVE_CONTROL_MAIN_TTL=1h", "PFM_COST_LEDGER=failed",
			},
			recipe: unnamed,
		},
		{
			name: "a new Codex chat", engine: pfmengine.Codex, args: []string{"-C", "/w", "--no-daemon", "--", "hi"},
			want: []string{
				"--dangerously-bypass-approvals-and-sandbox", "-C", "/w", "--no-daemon", "--", "hi",
			},
			wantEnv: []string{"CODEX_HOME={home}/.codex"}, recipe: codex,
		},
		{
			name: "one turn of a sandboxed Codex chat", engine: pfmengine.Codex,
			args: []string{
				"exec", "resume", session, "--json", "-m", "gpt-x", "-c", "model_reasoning_effort=high", "--sandbox=read-only",
			},
			given: map[string]string{"CODEX_HOME": "{home}/.codex"},
			want: []string{
				"exec", "resume", session, "--model", "gpt-x", "-c", `model_reasoning_effort="high"`,
				"--json", "--sandbox=read-only",
			},
			wantEnv: []string{"CODEX_HOME={home}/.codex"}, recipe: codex,
		},
		{
			name: "a new omp chat", engine: pfmengine.OMP, env: map[string]string{"CROSSCHAT_NAME": "w1"},
			args: []string{
				"--session-id", session, "--model", "lab/large", "--thinking", "HIGH", "-e", "/x/omp.js", "--", "--tools",
			},
			want: []string{
				"--model", "lab/large", "--thinking", "high", "--session-id", session, "-e", "/x/omp.js", "--", "--tools",
			},
			wantEnv: []string{"PI_CODING_AGENT_DIR={home}/.omp/agent"},
			recipe:  SeatRecipe{Engine: pfmengine.OMP, Binary: "omp", Name: "w1", Terminal: "tmux"},
		},
		{
			name: "an omp chat given a cache length", engine: pfmengine.OMP, args: []string{"--session-id", session},
			given: map[string]string{"PI_CACHE_RETENTION": "short"},
			want:  []string{"--session-id", session},
			wantEnv: []string{
				"PI_CODING_AGENT_DIR={home}/.omp/agent", "PI_CACHE_RETENTION=short",
			},
			recipe: SeatRecipe{Engine: pfmengine.OMP, Binary: "omp", Terminal: "tmux"},
		},
		{
			name: "an omp chat whose terminal inherited one", engine: pfmengine.OMP, args: []string{"--session-id", session},
			env:     map[string]string{"PI_CACHE_RETENTION": "short"},
			want:    []string{"--session-id", session},
			wantEnv: []string{"PI_CODING_AGENT_DIR={home}/.omp/agent"},
			recipe:  SeatRecipe{Engine: pfmengine.OMP, Binary: "omp", Terminal: "tmux"},
		},
		{
			name: "one turn of an omp chat", engine: pfmengine.OMP,
			args:    []string{"-p", "--mode", "json", "--resume", session, "--thinking", "low", "--", "hi"},
			want:    []string{"-p", "--thinking", "low", "--mode", "json", "--resume", session, "--", "hi"},
			wantEnv: []string{"PI_CODING_AGENT_DIR={home}/.omp/agent"},
			recipe:  SeatRecipe{Engine: pfmengine.OMP, Binary: "omp", Terminal: "tmux"},
		},
		{
			name: "a system prompt for omp", engine: pfmengine.OMP, args: []string{"--append-system-prompt=x"},
			wantErr: "omp keeps its own context: it takes no role, workbench persona or system prompt from Professor; " +
				"drop --append-system-prompt",
		},
		{
			name: "a role for omp", engine: pfmengine.OMP, args: []string{"--agent", "scout"},
			wantErr: "--agent-role is not supported for omp: omp keeps its own context: " +
				"it takes no role, workbench persona or system prompt from Professor",
		},
		{
			name: "a role nobody registered", engine: pfmengine.Codex, args: []string{"--agent=ghost"},
			wantErr: "agent role: no cx role \"ghost\" found\n  searched {dir}/.codex/agents: directory not found\n" +
				"  searched {home}/.codex/agents: directory not found\navailable roles: none found",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			rig := bearing(t)
			home := rig.verbs.Runtime.Paths.Home
			full := func(text string) string { return strings.ReplaceAll(text, "{home}", home) }
			plain := func(text string) string {
				return strings.NewReplacer(home, "{home}", rig.dir, "{dir}").Replace(text)
			}
			rig.verbs.Runtime.Config.Claude.SystemPrompt = cmp.Or(test.prompt, pfmconfig.SystemPromptProduction)
			if test.prompt != "" {
				for path, body := range map[string]string{
					paths.SourceRepoPath(home): home, paths.GeneratedHarnessPromptIn(home, pfmengine.Claude): "FLEET",
				} {
					if err := atomicfile.Write(path, []byte(body), 0o600); err != nil {
						t.Fatal(err)
					}
				}
			}
			if test.role != "" {
				if err := atomicfile.Write(
					filepath.Join(home, test.role),
					[]byte("---\nname: x\n---\nROLE"),
					0o600,
				); err != nil {
					t.Fatal(err)
				}
			}
			values := map[string]string{envCrosschatGiven: strings.Join(slices.Sorted(maps.Keys(test.given)), ",")}
			for _, set := range []map[string]string{test.env, test.given} {
				for name, value := range set {
					values[name] = full(value)
				}
			}
			rig.verbs.Env = &paths.MapEnv{Values: values}
			start := SeatStart{
				Engine:    test.engine,
				Session:   session,
				Directory: rig.dir,
				Args:      test.args,
				Primary:   max(test.primary, 1),
			}
			if start.Engine == "" {
				start.Engine = pfmengine.Claude
			}
			plan, err := rig.verbs.PlanSeat(start)
			if got := plain(errText(err)); got != test.wantErr {
				t.Fatalf("PlanSeat error = %q, want %q", got, test.wantErr)
			}
			if err != nil {
				return
			}
			for index, word := range plan.Args {
				if index > 0 && plan.Args[index-1] == "--settings" && json.Valid([]byte(word)) {
					word = "{settings}"
				}
				plan.Args[index] = plain(word)
			}
			env := []string{}
			for _, entry := range plan.Env {
				if name, _, _ := strings.Cut(
					entry,
					"=",
				); name != "PATH" &&
					name != "CLAUDE_CODE_SHELL" { // this machine's own
					env = append(env, plain(entry))
				}
			}
			plan.Recipe.Unset, plan.Recipe.CostLedger = nil, false
			if !slices.Equal(plan.Args, test.want) || !slices.Equal(env, test.wantEnv) ||
				!reflect.DeepEqual(plan.Recipe, test.recipe) {
				t.Errorf("PlanSeat = args %q\nenv %q\nrecipe %+v\nwant args %q\nenv %q\nrecipe %+v",
					plan.Args, env, plan.Recipe, test.want, test.wantEnv, test.recipe)
			}
			if test.prompt == "" {
				return
			}
			body, err := os.ReadFile(filepath.Join(home, "sid", "role-prompt-"+session+".md"))
			if want := "<!-- pfm agent-role: scout -->\nFLEET\n\n---\n\nROLE"; err != nil || string(body) != want {
				t.Errorf("the role's prompt is %q, %v; want %q", body, err, want)
			}
		})
	}
}
