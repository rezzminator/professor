package action

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
	"github.com/rezzminator/professor/pfm/internal/compose"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/professor"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/workbench"
)

// The adopter's settings envs ride ahead of pfm's own, which win a shared name.
func TestWorkbenchPersonaEnvs(t *testing.T) {
	launch := openCodeLaunch{HerdrPlugin: "/fixture/herdr.mjs"}
	launch.Persona.Envs = map[string]string{"TEAM_MODE": "strict", "OPENCODE_CONFIG_CONTENT": "/adopter/value"}
	assignments, err := launch.assignments()
	want := []string{"TEAM_MODE=strict", `OPENCODE_CONFIG_CONTENT={"plugin":["file:///fixture/herdr.mjs"]}`}
	if err != nil || !reflect.DeepEqual(assignments, want) {
		t.Errorf("OpenCode assignments = %q, %v; want %q", assignments, err, want)
	}
}

func actionWorkbenchFixture(t *testing.T, manifest string) (Request, string) {
	t.Helper()
	root := jailAction(t)
	project := filepath.Join(root, "acme")
	dir := filepath.Join(project, "docs", "scribe")
	for path, body := range map[string]string{
		professor.BaselinePath(project):               "{}",
		paths.WorkbenchManifest(dir):                  manifest,
		filepath.Join(dir, ".professor", "scribe.md"): "You are scribe.",
		filepath.Join(dir, "CLAUDE.md"):               "Scribe.\n",
	} {
		if err := atomicfile.Write(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	request := stressRequests(filepath.Join(root, "home"))[0]
	request.Row = compose.Row{
		Kind:      compose.Agent,
		ID:        "44444444-4444-4444-8444-444444444444",
		CWD:       dir,
		Workbench: dir,
	}
	return request, dir
}

func TestLaunchPersonaEffort(t *testing.T) {
	for _, test := range []struct {
		name, manifest, wantEffort, quotedEffort string
		engines                                  []pfmengine.ID
		mode                                     workbench.Mode
		refused                                  map[pfmengine.ID]bool
	}{
		{
			name: "unknown Claude effort", manifest: `{"prompt":"scribe.md","effort":"turbo"}`,
			engines: []pfmengine.ID{pfmengine.Claude}, mode: workbench.New,
			refused: map[pfmengine.ID]bool{pfmengine.Claude: true}, quotedEffort: `"turbo"`,
		},
		{
			name:     "Codex-only effort refused for Claude",
			manifest: `{"prompt":"scribe.md","effort":"minimal","engines":["claude","codex"]}`,
			engines:  []pfmengine.ID{pfmengine.Claude, pfmengine.Codex}, mode: workbench.New,
			refused: map[pfmengine.ID]bool{pfmengine.Claude: true}, wantEffort: "minimal",
		},
		{
			name:     "unknown Codex effort",
			manifest: `{"prompt":"scribe.md","effort":"turbo","engines":["claude","codex"]}`,
			engines:  []pfmengine.ID{pfmengine.Codex}, mode: workbench.Resume,
			refused: map[pfmengine.ID]bool{pfmengine.Codex: true},
		},
		{
			name:     "mixed case lowered",
			manifest: `{"prompt":"scribe.md","effort":"XHigh","engines":["claude","codex"]}`,
			engines:  []pfmengine.ID{pfmengine.Claude, pfmengine.Codex}, mode: workbench.New,
			wantEffort: "xhigh",
		},
		{
			name:     "unknown OpenCode effort",
			manifest: `{"prompt":"scribe.md","effort":"turbo","engines":["opencode"]}`,
			engines:  []pfmengine.ID{pfmengine.OpenCode}, mode: workbench.New,
			refused: map[pfmengine.ID]bool{pfmengine.OpenCode: true},
		},
		{
			name: "OpenCode effort lowered", manifest: `{"prompt":"scribe.md","effort":"High","engines":["opencode"]}`,
			engines: []pfmengine.ID{pfmengine.OpenCode}, mode: workbench.New, wantEffort: "high",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, dir := actionWorkbenchFixture(t, test.manifest)
			for _, engine := range test.engines {
				t.Run(string(engine), func(t *testing.T) {
					persona, warnings, err := LaunchPersona(dir, "", engine, test.mode)
					if err != nil || !persona.Applies() {
						t.Fatalf("LaunchPersona = %#v, %v; want the persona", persona, err)
					}
					if test.refused[engine] {
						if persona.Effort != "" || len(warnings) != 1 ||
							!strings.HasPrefix(warnings[0], "workbench "+dir+": ") ||
							!strings.Contains(warnings[0], test.quotedEffort) ||
							!strings.HasSuffix(warnings[0], "; launching the persona on the default effort") {
							t.Fatalf("effort %q warnings %q; want the default effort and why", persona.Effort, warnings)
						}
						return
					}
					if persona.Effort != test.wantEffort || len(warnings) != 0 {
						t.Fatalf("effort %q warnings %q; want %q", persona.Effort, warnings, test.wantEffort)
					}
				})
			}
		})
	}
}

func TestLaunchPersonaDoors(t *testing.T) {
	const persona = `{"prompt":"scribe.md","effort":"xhigh"}`
	for _, test := range []struct {
		name, manifest, settings string
		engine                   pfmengine.ID
		mode                     workbench.Mode
		applies                  bool
		envs                     map[string]string
		// {bench} and {settings} stand for the manifest's and the settings file's paths.
		warnings []string
		refusal  string
	}{
		{
			name: "broken persona opens without it", manifest: `{"prompt":""}`,
			engine: pfmengine.Claude, mode: workbench.Resume,
			warnings: []string{`workbench persona not applied ({bench}: "prompt" is required); launching without it`},
		},
		{
			name: "settings envs beside a broken persona", manifest: `{"prompt":""}`,
			settings: `{"envs":{"TEAM_MODE":"strict"}}`, engine: pfmengine.Claude, mode: workbench.Resume,
			envs:     map[string]string{"TEAM_MODE": "strict"},
			warnings: []string{`workbench persona not applied ({bench}: "prompt" is required); launching without it`},
		},
		{
			name: "faulty settings beside a persona", manifest: persona,
			settings: `{"envs":{"team_mode":"strict"}}`, engine: pfmengine.Claude, mode: workbench.Resume, applies: true,
			warnings: []string{`config {settings}: envs name "team_mode" must be upper snake: A-Z, 0-9 and _, ` +
				"starting with a letter; launching without that file"},
		},
		{name: "allowed", manifest: persona, engine: pfmengine.Claude, mode: workbench.New, applies: true},
		{name: "disabled resume", manifest: persona, engine: pfmengine.Codex, mode: workbench.Resume},
		{
			name: "disabled new chat", manifest: `{"prompt":"scribe.md","engines":["codex"]}`,
			engine: pfmengine.Claude, mode: workbench.New,
			refusal: `does not enable claude: add "claude" to "engines" in {bench}`,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			request, dir := actionWorkbenchFixture(t, test.manifest)
			settings := pfmconfig.PathIn(filepath.Dir(filepath.Dir(dir)))
			if test.settings != "" {
				if err := atomicfile.Write(settings, []byte(test.settings), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			named := strings.NewReplacer("{bench}", paths.WorkbenchManifest(dir), "{settings}", settings)
			got, warnings, err := LaunchPersona(dir, request.Home, test.engine, test.mode)
			if test.refusal != "" {
				if want := "workbench " + dir + " " + named.Replace(test.refusal); err == nil || err.Error() != want {
					t.Fatalf("refusal = %v, want %q", err, want)
				}
				return
			}
			if err != nil || got.Applies() != test.applies || !maps.Equal(got.Envs, test.envs) ||
				(test.applies && got.Effort != "xhigh") {
				t.Fatalf("persona = %#v, %v; want applies=%t envs=%v", got, err, test.applies, test.envs)
			}
			for index, warning := range test.warnings {
				test.warnings[index] = named.Replace(warning)
			}
			if !slices.Equal(warnings, test.warnings) {
				t.Fatalf("warnings = %q, want %q", warnings, test.warnings)
			}
		})
	}
}

// A mirror that will not build is said, and the chat launches on the mirror as it stands.
func TestPersonaMirror(t *testing.T) {
	_, dir := actionWorkbenchFixture(t, `{"prompt":"scribe.md","engines":["claude","codex"]}`)
	persona, err := workbench.ForLaunch(dir, "", pfmengine.Codex, workbench.Resume)
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	record, built := testjail.FakeEngineSyncRunner(t, testjail.CleanMirrorReply, 0)
	if warnings := PersonaMirror(persona, pfmengine.Codex, home, built); len(warnings) != 0 ||
		!testjail.MirrorBuilt(t, record, "codex", dir) {
		t.Fatalf("built mirror warned %q or never ran", warnings)
	}
	_, broken := testjail.FakeEngineSyncRunner(t, testjail.FailedMirrorReply, 1)
	mirrorErr := workbench.EnsureMirror(persona.Bench, pfmengine.Codex, home, broken)
	if mirrorErr == nil {
		t.Fatal("mirror fixture did not fail")
	}
	want := []string{mirrorErr.Error() + "; launching on the mirror as it stands"}
	if warnings := PersonaMirror(persona, pfmengine.Codex, home, broken); !slices.Equal(warnings, want) {
		t.Fatalf("failed mirror warned %q, want %q", warnings, want)
	}
}

// The seat plugin carries the persona, so a chat whose plugin cannot be staged is refused.
func TestPlanOpenCodeRefusesAnUnstagedPersonaPlugin(t *testing.T) {
	request, dir := actionWorkbenchFixture(t, `{"prompt":"scribe.md","engines":["opencode"]}`)
	if err := os.MkdirAll(paths.OpenCodeWorkbenchPlugin(request.Home), 0o700); err != nil {
		t.Fatal(err)
	}
	if plan, err := planOpenCodeIn(dir, request.Home, ""); err == nil {
		t.Fatalf("a persona chat without its plugin was planned: %s", plan.Run)
	}
}

// planOpenCodeIn plans the OpenCode chat id in dir, a fresh one for "".
func planOpenCodeIn(dir, home, id string) (HeadlessPlan, error) {
	machine := testMachineConfig(home)
	machine.OpenCodeAccounts = []pfmconfig.OpenCodeAccount{{ID: 1, Home: home}}
	return PlanOpenCode(HeadlessRequest{
		Name: "scribe", CWD: dir, Home: home, ResumeSessionID: id, PrimaryAccount: 1, Config: machine,
	})
}

func TestPlanOpenCodeFleetPrompt(t *testing.T) {
	wants := map[string]string{
		"clone recorded":      "env -u CLAUDE_CODE_SESSION_ID -u CLAUDECODE -u CLAUDE_CODE_CHILD_SESSION -u CLAUDE_CONFIG_DIR -u PFM_CLAUDE_CONFIG_DIR_DEFAULT -u CLAUDE_PROJECT_DIR -u ENABLE_PROMPT_CACHING_1H -u FORCE_PROMPT_CACHING_5M -u CLAUDE_CODE_PROMPT_CACHE_TTL -u CLAUDE_CODE_SUBAGENT_PROMPT_CACHE_TTL -u CACHE_LIVE_CONTROL_MAIN_TTL -u CACHE_LIVE_CONTROL_AGENTS_TTL -u CLAUDE_CODE_SIMPLE_SYSTEM_PROMPT -u ANTHROPIC_BASE_URL -u ANTHROPIC_AUTH_TOKEN -u ANTHROPIC_API_KEY -u ANTHROPIC_MODEL -u ANTHROPIC_SMALL_FAST_MODEL -u CLAUDE_CODE_AUTO_COMPACT_WINDOW -u CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC -u CLAUDE_CODE_DISABLE_NONSTREAMING_FALLBACK -u CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY -u CODEX_THREAD_ID -u SSH_CONNECTION -u SSH_CLIENT -u CLAUDE_CODE_SSE_PORT -u PFM_OPENCODE_MODEL -u PFM_OPENCODE_VARIANT -u PFM_OPENCODE_POLICY -u PFM_OPENCODE_SYSTEM_FILE -u PFM_OPENCODE_FLEET_FILE OPENCODE_CONFIG_CONTENT='{\"instructions\":[\"{root}/001/acme/docs/scribe/.professor/scribe.md\"],\"plugin\":[\"file://{root}/001/home/.local/state/pfm/opencode-workbench-plugin.mjs\",\"file://{root}/001/home/.local/state/pfm/opencode-herdr-plugin.mjs\"]}' PFM_OPENCODE_FLEET_FILE='{root}/002/clone/pfm/harness-prompts/generated/opencode.md' PFM_OPENCODE_SYSTEM_FILE='{root}/001/acme/docs/scribe/.professor/scribe.md' opencode '{root}/001/acme/docs/scribe'",
		"no clone recorded":   "env -u CLAUDE_CODE_SESSION_ID -u CLAUDECODE -u CLAUDE_CODE_CHILD_SESSION -u CLAUDE_CONFIG_DIR -u PFM_CLAUDE_CONFIG_DIR_DEFAULT -u CLAUDE_PROJECT_DIR -u ENABLE_PROMPT_CACHING_1H -u FORCE_PROMPT_CACHING_5M -u CLAUDE_CODE_PROMPT_CACHE_TTL -u CLAUDE_CODE_SUBAGENT_PROMPT_CACHE_TTL -u CACHE_LIVE_CONTROL_MAIN_TTL -u CACHE_LIVE_CONTROL_AGENTS_TTL -u CLAUDE_CODE_SIMPLE_SYSTEM_PROMPT -u ANTHROPIC_BASE_URL -u ANTHROPIC_AUTH_TOKEN -u ANTHROPIC_API_KEY -u ANTHROPIC_MODEL -u ANTHROPIC_SMALL_FAST_MODEL -u CLAUDE_CODE_AUTO_COMPACT_WINDOW -u CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC -u CLAUDE_CODE_DISABLE_NONSTREAMING_FALLBACK -u CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY -u CODEX_THREAD_ID -u SSH_CONNECTION -u SSH_CLIENT -u CLAUDE_CODE_SSE_PORT -u PFM_OPENCODE_MODEL -u PFM_OPENCODE_VARIANT -u PFM_OPENCODE_POLICY -u PFM_OPENCODE_SYSTEM_FILE -u PFM_OPENCODE_FLEET_FILE OPENCODE_CONFIG_CONTENT='{\"instructions\":[\"{root}/001/acme/docs/scribe/.professor/scribe.md\"],\"plugin\":[\"file://{root}/001/home/.local/state/pfm/opencode-workbench-plugin.mjs\",\"file://{root}/001/home/.local/state/pfm/opencode-herdr-plugin.mjs\"]}' PFM_OPENCODE_SYSTEM_FILE='{root}/001/acme/docs/scribe/.professor/scribe.md' opencode '{root}/001/acme/docs/scribe'",
		"recorded clone gone": "env -u CLAUDE_CODE_SESSION_ID -u CLAUDECODE -u CLAUDE_CODE_CHILD_SESSION -u CLAUDE_CONFIG_DIR -u PFM_CLAUDE_CONFIG_DIR_DEFAULT -u CLAUDE_PROJECT_DIR -u ENABLE_PROMPT_CACHING_1H -u FORCE_PROMPT_CACHING_5M -u CLAUDE_CODE_PROMPT_CACHE_TTL -u CLAUDE_CODE_SUBAGENT_PROMPT_CACHE_TTL -u CACHE_LIVE_CONTROL_MAIN_TTL -u CACHE_LIVE_CONTROL_AGENTS_TTL -u CLAUDE_CODE_SIMPLE_SYSTEM_PROMPT -u ANTHROPIC_BASE_URL -u ANTHROPIC_AUTH_TOKEN -u ANTHROPIC_API_KEY -u ANTHROPIC_MODEL -u ANTHROPIC_SMALL_FAST_MODEL -u CLAUDE_CODE_AUTO_COMPACT_WINDOW -u CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC -u CLAUDE_CODE_DISABLE_NONSTREAMING_FALLBACK -u CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY -u CODEX_THREAD_ID -u SSH_CONNECTION -u SSH_CLIENT -u CLAUDE_CODE_SSE_PORT -u PFM_OPENCODE_MODEL -u PFM_OPENCODE_VARIANT -u PFM_OPENCODE_POLICY -u PFM_OPENCODE_SYSTEM_FILE -u PFM_OPENCODE_FLEET_FILE OPENCODE_CONFIG_CONTENT='{\"instructions\":[\"{root}/001/acme/docs/scribe/.professor/scribe.md\"],\"plugin\":[\"file://{root}/001/home/.local/state/pfm/opencode-workbench-plugin.mjs\",\"file://{root}/001/home/.local/state/pfm/opencode-herdr-plugin.mjs\"]}' PFM_OPENCODE_SYSTEM_FILE='{root}/001/acme/docs/scribe/.professor/scribe.md' opencode '{root}/001/acme/docs/scribe'",
		"marker unreadable":   "resolve the fleet prompt an OpenCode workbench launch replaces: resolve generated harness prompt: read source repository marker {root}/001/home/.local/share/pfm/install/source-repo: read {root}/001/home/.local/share/pfm/install/source-repo: is a directory",
	}
	for _, marker := range []string{"clone recorded", "no clone recorded", "recorded clone gone", "marker unreadable"} {
		t.Run(marker, func(t *testing.T) {
			request, dir := actionWorkbenchFixture(t, `{"prompt":"scribe.md","engines":["opencode"]}`)
			clone := filepath.Join(t.TempDir(), "clone")
			switch marker {
			case "clone recorded", "recorded clone gone":
				if err := os.MkdirAll(clone, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := paths.WriteSourceRepoMarker(request.Home, clone); err != nil {
					t.Fatal(err)
				}
				if marker == "recorded clone gone" {
					if err := os.Remove(clone); err != nil {
						t.Fatal(err)
					}
				}
			case "marker unreadable":
				if err := os.MkdirAll(paths.SourceRepoPath(request.Home), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			plan, err := planOpenCodeIn(dir, request.Home, "")
			got := plan.Run
			if err != nil {
				got = err.Error()
			}
			if got := rooted(t, got); got != wants[marker] {
				t.Errorf("run or refusal = %q, want %q", got, wants[marker])
			}
		})
	}
}

// TestPlanOpenCodeHerdrPlugin: every pfm OpenCode chat loads the Herdr
// reporter plugin staged with the absolute pfm binary, a chat without a
// persona included.
func TestPlanOpenCodeHerdrPlugin(t *testing.T) {
	for _, test := range []struct {
		name, manifest string
		id             string
		want           string
	}{
		{"persona chat", `{"prompt":"scribe.md","engines":["opencode"]}`, "", "env -u CLAUDE_CODE_SESSION_ID -u CLAUDECODE -u CLAUDE_CODE_CHILD_SESSION -u CLAUDE_CONFIG_DIR -u PFM_CLAUDE_CONFIG_DIR_DEFAULT -u CLAUDE_PROJECT_DIR -u ENABLE_PROMPT_CACHING_1H -u FORCE_PROMPT_CACHING_5M -u CLAUDE_CODE_PROMPT_CACHE_TTL -u CLAUDE_CODE_SUBAGENT_PROMPT_CACHE_TTL -u CACHE_LIVE_CONTROL_MAIN_TTL -u CACHE_LIVE_CONTROL_AGENTS_TTL -u CLAUDE_CODE_SIMPLE_SYSTEM_PROMPT -u ANTHROPIC_BASE_URL -u ANTHROPIC_AUTH_TOKEN -u ANTHROPIC_API_KEY -u ANTHROPIC_MODEL -u ANTHROPIC_SMALL_FAST_MODEL -u CLAUDE_CODE_AUTO_COMPACT_WINDOW -u CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC -u CLAUDE_CODE_DISABLE_NONSTREAMING_FALLBACK -u CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY -u CODEX_THREAD_ID -u SSH_CONNECTION -u SSH_CLIENT -u CLAUDE_CODE_SSE_PORT -u PFM_OPENCODE_MODEL -u PFM_OPENCODE_VARIANT -u PFM_OPENCODE_POLICY -u PFM_OPENCODE_SYSTEM_FILE -u PFM_OPENCODE_FLEET_FILE OPENCODE_CONFIG_CONTENT='{\"instructions\":[\"{root}/001/acme/docs/scribe/.professor/scribe.md\"],\"plugin\":[\"file://{root}/001/home/.local/state/pfm/opencode-workbench-plugin.mjs\",\"file://{root}/001/home/.local/state/pfm/opencode-herdr-plugin.mjs\"]}' PFM_OPENCODE_SYSTEM_FILE='{root}/001/acme/docs/scribe/.professor/scribe.md' opencode '{root}/001/acme/docs/scribe'\nconst PFM_BINARY = \"{root}/001/home/.local/bin/pfm\""},
		{"no persona, fresh, outside a workbench", `{"prompt":"scribe.md"}`, "", "env -u CLAUDE_CODE_SESSION_ID -u CLAUDECODE -u CLAUDE_CODE_CHILD_SESSION -u CLAUDE_CONFIG_DIR -u PFM_CLAUDE_CONFIG_DIR_DEFAULT -u CLAUDE_PROJECT_DIR -u ENABLE_PROMPT_CACHING_1H -u FORCE_PROMPT_CACHING_5M -u CLAUDE_CODE_PROMPT_CACHE_TTL -u CLAUDE_CODE_SUBAGENT_PROMPT_CACHE_TTL -u CACHE_LIVE_CONTROL_MAIN_TTL -u CACHE_LIVE_CONTROL_AGENTS_TTL -u CLAUDE_CODE_SIMPLE_SYSTEM_PROMPT -u ANTHROPIC_BASE_URL -u ANTHROPIC_AUTH_TOKEN -u ANTHROPIC_API_KEY -u ANTHROPIC_MODEL -u ANTHROPIC_SMALL_FAST_MODEL -u CLAUDE_CODE_AUTO_COMPACT_WINDOW -u CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC -u CLAUDE_CODE_DISABLE_NONSTREAMING_FALLBACK -u CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY -u CODEX_THREAD_ID -u SSH_CONNECTION -u SSH_CLIENT -u CLAUDE_CODE_SSE_PORT -u PFM_OPENCODE_MODEL -u PFM_OPENCODE_VARIANT -u PFM_OPENCODE_POLICY -u PFM_OPENCODE_SYSTEM_FILE -u PFM_OPENCODE_FLEET_FILE OPENCODE_CONFIG_CONTENT='{\"plugin\":[\"file://{root}/001/home/.local/state/pfm/opencode-herdr-plugin.mjs\"]}' opencode '{root}/001/acme'\nconst PFM_BINARY = \"{root}/001/home/.local/bin/pfm\""},
		{"no persona, resume", `{"prompt":"scribe.md","engines":["claude"]}`, "44444444-4444-4444-8444-444444444444", "printf '%s\\n' '═══ RESUME of 44444444-4444-4444-8444-444444444444 — verify before trusting this pane ═══' '    History loaded? Check the session list above the composer before' '    treating this seat as continuing its prior work.'; env -u CLAUDE_CODE_SESSION_ID -u CLAUDECODE -u CLAUDE_CODE_CHILD_SESSION -u CLAUDE_CONFIG_DIR -u PFM_CLAUDE_CONFIG_DIR_DEFAULT -u CLAUDE_PROJECT_DIR -u ENABLE_PROMPT_CACHING_1H -u FORCE_PROMPT_CACHING_5M -u CLAUDE_CODE_PROMPT_CACHE_TTL -u CLAUDE_CODE_SUBAGENT_PROMPT_CACHE_TTL -u CACHE_LIVE_CONTROL_MAIN_TTL -u CACHE_LIVE_CONTROL_AGENTS_TTL -u CLAUDE_CODE_SIMPLE_SYSTEM_PROMPT -u ANTHROPIC_BASE_URL -u ANTHROPIC_AUTH_TOKEN -u ANTHROPIC_API_KEY -u ANTHROPIC_MODEL -u ANTHROPIC_SMALL_FAST_MODEL -u CLAUDE_CODE_AUTO_COMPACT_WINDOW -u CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC -u CLAUDE_CODE_DISABLE_NONSTREAMING_FALLBACK -u CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY -u CODEX_THREAD_ID -u SSH_CONNECTION -u SSH_CLIENT -u CLAUDE_CODE_SSE_PORT -u PFM_OPENCODE_MODEL -u PFM_OPENCODE_VARIANT -u PFM_OPENCODE_POLICY -u PFM_OPENCODE_SYSTEM_FILE -u PFM_OPENCODE_FLEET_FILE OPENCODE_CONFIG_CONTENT='{\"plugin\":[\"file://{root}/001/home/.local/state/pfm/opencode-herdr-plugin.mjs\"]}' opencode --session '44444444-4444-4444-8444-444444444444' '{root}/001/acme/docs/scribe'\nconst PFM_BINARY = \"{root}/001/home/.local/bin/pfm\""},
		// The reporter is optional: a staging failure launches the chat
		// without it.
		{"staging fails", `{"prompt":"scribe.md","engines":["claude"]}`, "44444444-4444-4444-8444-444444444444", "printf '%s\\n' '═══ RESUME of 44444444-4444-4444-8444-444444444444 — verify before trusting this pane ═══' '    History loaded? Check the session list above the composer before' '    treating this seat as continuing its prior work.'; env -u CLAUDE_CODE_SESSION_ID -u CLAUDECODE -u CLAUDE_CODE_CHILD_SESSION -u CLAUDE_CONFIG_DIR -u PFM_CLAUDE_CONFIG_DIR_DEFAULT -u CLAUDE_PROJECT_DIR -u ENABLE_PROMPT_CACHING_1H -u FORCE_PROMPT_CACHING_5M -u CLAUDE_CODE_PROMPT_CACHE_TTL -u CLAUDE_CODE_SUBAGENT_PROMPT_CACHE_TTL -u CACHE_LIVE_CONTROL_MAIN_TTL -u CACHE_LIVE_CONTROL_AGENTS_TTL -u CLAUDE_CODE_SIMPLE_SYSTEM_PROMPT -u ANTHROPIC_BASE_URL -u ANTHROPIC_AUTH_TOKEN -u ANTHROPIC_API_KEY -u ANTHROPIC_MODEL -u ANTHROPIC_SMALL_FAST_MODEL -u CLAUDE_CODE_AUTO_COMPACT_WINDOW -u CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC -u CLAUDE_CODE_DISABLE_NONSTREAMING_FALLBACK -u CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY -u CODEX_THREAD_ID -u SSH_CONNECTION -u SSH_CLIENT -u CLAUDE_CODE_SSE_PORT -u PFM_OPENCODE_MODEL -u PFM_OPENCODE_VARIANT -u PFM_OPENCODE_POLICY -u PFM_OPENCODE_SYSTEM_FILE -u PFM_OPENCODE_FLEET_FILE opencode --session '44444444-4444-4444-8444-444444444444' '{root}/001/acme/docs/scribe'\nread {root}/001/home/.local/state/pfm/opencode-herdr-plugin.mjs: is a directory"},
	} {
		t.Run(test.name, func(t *testing.T) {
			request, dir := actionWorkbenchFixture(t, test.manifest)
			if test.name == "staging fails" {
				if err := os.MkdirAll(paths.OpenCodeHerdrPlugin(request.Home), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			if strings.Contains(test.name, "outside a workbench") {
				dir = filepath.Dir(filepath.Dir(dir))
			}
			plan, err := planOpenCodeIn(dir, request.Home, test.id)
			if err != nil {
				t.Fatal(err)
			}
			staged, stageErr := os.ReadFile(paths.OpenCodeHerdrPlugin(request.Home))
			binaryLine := fmt.Sprint(stageErr)
			for _, line := range strings.Split(string(staged), "\n") {
				if strings.HasPrefix(line, "const PFM_BINARY") {
					binaryLine = line
				}
			}
			if got := rooted(t, plan.Run+"\n"+binaryLine); got != test.want {
				t.Errorf("run and staged binary = %q, want %q", got, test.want)
			}
		})
	}
}
