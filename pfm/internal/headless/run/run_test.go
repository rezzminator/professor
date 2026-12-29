package run

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

const answerSchema = `{"type":"object","properties":{"answer":{"type":"string"}},"required":["answer"]}`

func TestRunUsesRosterBinaryAndSanitizesParentIdentity(t *testing.T) {
	headlessJail(t)
	parent := t.TempDir()
	wrong, right := engineBinary(t), engineBinary(t)
	first, second := filepath.Join(parent, "cc-1"), filepath.Join(parent, "cc-2")
	machine := claudeMachine(wrong, first)
	fixtureDirs(second)
	machine.Accounts = append(
		machine.Accounts,
		pfmconfig.Account{ID: 2, ConfigDir: second, Claude: &pfmconfig.ClaudePrefs{Binary: right}},
	)
	runner := fakeEngine(deps.StartOutput{
		Stdout: `{"result":"selected","usage":{"input_tokens":2,"output_tokens":1},"total_cost_usd":null}` + "\n",
	})
	result := mustRun(t, Request{
		Config: machine, Engine: pfmengine.Claude, Account: 2, Prompt: "hello", Runner: runner, Env: hostEnv(
			"CLAUDE_CODE_SESSION_ID=parent-session", "CLAUDECODE=1", "CLAUDE_CODE_CHILD_SESSION=1",
			"CLAUDE_CONFIG_DIR=parent-config", "CODEX_THREAD_ID=parent-thread",
			"ANTHROPIC_BASE_URL=http://proxy.test", "ANTHROPIC_AUTH_TOKEN=token-test"),
	})
	equal(t, "answer", result.Answer, "selected")
	start := onlyStart(t, runner)
	equal(t, "launched binary", start.Argv[0], right)
	for name, want := range map[string]string{
		"CLAUDE_CONFIG_DIR": second, "ANTHROPIC_BASE_URL": "http://proxy.test", "ANTHROPIC_AUTH_TOKEN": "token-test",
	} {
		equal(t, name, lastEnvironmentValue(start.Opts.Env, name), want)
	}
	for _, name := range []string{"CLAUDE_CODE_SESSION_ID", "CLAUDECODE", "CLAUDE_CODE_CHILD_SESSION", "CODEX_THREAD_ID"} {
		if envHas(start.Opts.Env, name) {
			t.Errorf("parent identity leaked through %s: %q", name, lastEnvironmentValue(start.Opts.Env, name))
		}
	}
}

func TestRunStripsAmbientProviderSecretsButPreservesExplicitOverrides(t *testing.T) {
	headlessJail(t)
	ambientNames := []string{
		"ANTHROPIC_API_KEY",
		"OPENAI_API_KEY",
		"OPENAI_BASE_URL",
		"CLAUDE_CODE_SIMPLE_SYSTEM_PROMPT",
		"OTHER_OVERLAY",
	}
	for _, name := range ambientNames {
		t.Setenv(name, "ambient")
	}
	configDir := filepath.Join(t.TempDir(), "cc")
	machine := claudeMachine(engineBinary(t), configDir)
	machine.Accounts = append(machine.Accounts, pfmconfig.Account{
		ID: 2, ConfigDir: filepath.Join(t.TempDir(), "other"), Claude: &pfmconfig.ClaudePrefs{
			Settings: map[string]any{"env": map[string]any{"OTHER_OVERLAY": "other"}},
		},
	})
	run := func(prompt string, environment []string) []string {
		runner := fakeEngine(deps.StartOutput{Stdout: `{"result":"ok"}` + "\n"})
		result := mustRun(
			t,
			Request{Config: machine, Engine: pfmengine.Claude, Prompt: prompt, Env: environment, Runner: runner},
		)
		equal(t, prompt+" answer", result.Answer, "ok")
		return onlyStart(t, runner).Opts.Env
	}
	ambient := run("ambient", nil)
	equal(t, "ambient CLAUDE_CONFIG_DIR", lastEnvironmentValue(ambient, "CLAUDE_CONFIG_DIR"), configDir)
	for _, name := range ambientNames {
		equal(t, "ambient "+name, lastEnvironmentValue(ambient, name), "")
	}
	explicit := run("explicit", []string{
		"ANTHROPIC_API_KEY=explicit-anthropic",
		"OPENAI_API_KEY=explicit-openai",
		"OPENAI_BASE_URL=http://explicit-openai",
		"CLAUDE_CODE_SIMPLE_SYSTEM_PROMPT=0",
		"CLAUDE_CODE_SIMPLE_SYSTEM_PROMPT=1",
	})
	for name, want := range map[string]string{
		"ANTHROPIC_API_KEY": "explicit-anthropic", "OPENAI_API_KEY": "explicit-openai",
		"OPENAI_BASE_URL": "http://explicit-openai", "CLAUDE_CODE_SIMPLE_SYSTEM_PROMPT": "1",
	} {
		equal(t, "explicit "+name, lastEnvironmentValue(explicit, name), want)
	}
}

func TestResolveWithoutAccountUsesExplicitEngineHome(t *testing.T) {
	configDir := t.TempDir()
	headlessJail(t)
	resolved, err := Resolve(Request{
		Config: pfmconfig.Config{Claude: pfmconfig.ClaudePrefs{Binary: engineBinary(t)}}, Engine: pfmengine.Claude,
		WithoutAccount: true, Env: hostEnv("CLAUDE_CONFIG_DIR=" + configDir),
	})
	must(t, err)
	equal(t, "config dir", resolved.ConfigDir, configDir)
}

func TestRunNormalizesClaudeAndCodexWithNullCost(t *testing.T) {
	headlessJail(t)
	schema := json.RawMessage(answerSchema)
	for _, row := range []struct {
		engine       pfmengine.ID
		stdout, want string
	}{
		{
			pfmengine.Claude,
			`{"engine":"cc","result":"hello","structured_output":{"answer":"hello"},"usage":{"prompt_tokens":4,"cache_read_input_tokens":2,"completion_tokens":3},"total_cost_usd":null}` + "\n",
			"hello",
		},
		{
			pfmengine.Codex,
			`{"type":"thread.started","engine":"cx"}` + "\n" +
				`{"type":"item.completed","item":{"type":"agent_message","text":"{\"answer\":\"hello\"}"}}` + "\n" +
				`{"type":"turn.completed","usage":{"input_tokens":4,"cached_input_tokens":2,"output_tokens":3}}` + "\n",
			`{"answer":"hello"}`,
		},
	} {
		t.Run(string(row.engine), func(t *testing.T) {
			result := mustRun(t, Request{
				Config: machineFor(t, row.engine), Engine: row.engine, Prompt: "hello", Schema: schema,
				Runner: fakeEngine(deps.StartOutput{Stdout: row.stdout}),
			})
			equal(t, "answer", result.Answer, row.want)
			equal(t, "engine", result.Engine, row.engine)
			equal(t, "usage", result.Usage, &TokenUsage{Input: 4, CachedInput: 2, Output: 3})
			equal(t, "absent cost", result.TotalCostUSD, (*float64)(nil))
			must(t, validateInstance(schema, result.StructuredOutput))
		})
	}
}

// A Codex error event before completion is a recovered diagnostic; after it, the run failed.
func TestCodexDiagnosticsAroundCompletion(t *testing.T) {
	headlessJail(t)
	run := func(stdout string) (Result, error) {
		return Run(context.Background(), Request{
			Config: machineFor(t, pfmengine.Codex), Engine: pfmengine.Codex, Prompt: "hello",
			Runner: fakeEngine(deps.StartOutput{Stdout: stdout}),
		})
	}
	result, err := run(`{"type":"error","message":"Reconnecting... 2/5"}` + "\n" + codexAnswer("recovered answer"))
	must(t, err)
	equal(t, "answer", result.Answer, "recovered answer")
	equal(t, "diagnostics", result.Diagnostics, []string{"Reconnecting... 2/5"})
	result, err = run(codexAnswer("answer") + `{"type":"error","message":"late failure"}` + "\n")
	equal(t, "late diagnostic error", errText(err), "missing terminal success event in headless output from Codex")
	equal(t, "late diagnostic is an error", result.IsError, true)
}

func TestRunReportsMalformedAbsentAndEngineErrorOutputs(t *testing.T) {
	headlessJail(t)
	cases := []struct {
		name       string
		engine     pfmengine.ID
		stdout     string
		withSchema bool
		want       string
	}{
		{"Claude malformed JSON", pfmengine.Claude, "not json\n", false, "parse Claude JSON envelope"},
		{
			"Claude engine error",
			pfmengine.Claude,
			`{"is_error":true,"result":"no"}` + "\n",
			false,
			"envelope reported an error",
		},
		{"Claude missing structured output", pfmengine.Claude, `{"result":"plain"}` + "\n", true, "structured_output"},
		{"Codex malformed JSONL", pfmengine.Codex, "not json\n", false, "missing terminal"},
		{
			"Codex missing terminal",
			pfmengine.Codex,
			`{"type":"item","item":{"type":"agent_message","text":"plain"}}` + "\n",
			false,
			"missing terminal",
		},
		{
			"Codex started agent message",
			pfmengine.Codex,
			`{"type":"item.started","item":{"type":"agent_message","text":"started"}}` + "\n" + `{"type":"turn.completed"}` + "\n",
			false,
			"",
		},
		{"Codex terminal without answer", pfmengine.Codex, `{"type":"turn.completed"}` + "\n", false, ""},
		{"Codex engine error", pfmengine.Codex, `{"type":"turn.failed"}` + "\n", false, "event turn.failed"},
	}
	for _, row := range cases {
		t.Run(row.name, func(t *testing.T) {
			request := Request{
				Config: machineFor(t, row.engine), Engine: row.engine, Prompt: "hello",
				Runner: fakeEngine(deps.StartOutput{Stdout: row.stdout}),
			}
			if row.withSchema {
				request.Schema = json.RawMessage(answerSchema)
			}
			result, err := Run(context.Background(), request)
			if err == nil || !strings.Contains(err.Error(), row.want) {
				t.Fatalf("error = %v, want substring %q", err, row.want)
			}
			equal(t, "error state", result.IsError, true)
			// output pfm could not read is shown, never dropped
			if row.name == "Claude malformed JSON" {
				equal(t, "diagnostics", result.Diagnostics, []string{"stdout: not json"})
			}
		})
	}
}

// scratchGone checks a sealed run's cwd: a temporary child of base, removed afterwards.
func scratchGone(t *testing.T, pwd, base string) {
	t.Helper()
	if !insideTempBase(t, pwd, base) {
		t.Errorf("sealed cwd = %q, want a temporary child of %q", pwd, base)
	}
	if _, err := os.Stat(pwd); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("sealed scratch cwd was not removed: stat err=%v", err)
	}
}

func TestSealedClaudeOwnsScratchAndEmptyInheritedControls(t *testing.T) {
	headlessJail(t)
	base, requestedCWD := t.TempDir(), t.TempDir()
	system, systemSeen := "replacement system", ""
	runner := fakeEngine(deps.StartOutput{
		Stdout: `{"result":"sealed"}` + "\n",
		AtStart: func(argv []string, _ deps.StartOptions) {
			if index := slices.Index(argv, "--system-prompt-file"); index >= 0 && index+1 < len(argv) {
				systemSeen = captured(t, argv[index+1])
			}
		},
	})
	result := mustRun(t, Request{
		Config: claudeMachine(engineBinary(t), filepath.Join(base, "account-config")), Engine: pfmengine.Claude,
		Prompt: "hello", CWD: requestedCWD, TempDir: base, SystemPrompt: &system, Sealed: true, Runner: runner,
		Env: hostEnv("CLAUDE_CONFIG_DIR=parent-config", "CLAUDECODE=parent"),
	})
	equal(t, "answer", result.Answer, "sealed")
	start := onlyStart(t, runner)
	scratchGone(t, start.Opts.Dir, base)
	if filepath.Clean(start.Opts.Dir) == filepath.Clean(requestedCWD) {
		t.Errorf("sealed run used the requested cwd %q", requestedCWD)
	}
	args := start.Argv[1:]
	for _, flag := range []string{"--tools", "--setting-sources"} {
		if !containsPair(args, flag, "") {
			t.Errorf("sealed args missing %s=\"\": %#v", flag, args)
		}
	}
	for _, flag := range []string{"--system-prompt-file", "--strict-mcp-config", "--no-session-persistence", "--safe-mode"} {
		if !slices.Contains(args, flag) {
			t.Errorf("sealed args missing %s: %#v", flag, args)
		}
	}
	equal(t, "sealed system prompt", systemSeen, system)
}

func TestCodexIsolationCapabilityErrorsHappenBeforeLaunch(t *testing.T) {
	headlessJail(t)
	for _, row := range []struct {
		name        string
		mutate      func(*Request)
		unsupported string
	}{
		{"tools", func(request *Request) { request.Tools = stringPtr("none") }, "--tools"},
		{"settings", func(request *Request) { request.SettingsSources = stringPtr("") }, "--setting-sources"},
		{"strict MCP", func(request *Request) { request.StrictMCP = true }, "--strict-mcp-config"},
		{
			"sealed", func(request *Request) { request.Sealed, request.SystemPrompt = true, stringPtr("system") },
			"--sealed (full isolation), --tools, --setting-sources, --strict-mcp-config",
		},
	} {
		t.Run(row.name, func(t *testing.T) {
			runner := fakeEngine(deps.StartOutput{})
			request := Request{
				Config: machineFor(t, pfmengine.Codex),
				Engine: pfmengine.Codex,
				Prompt: "hello",
				Env:    hostEnv(),
				Runner: runner,
			}
			row.mutate(&request)
			_, err := Run(context.Background(), request)
			equal(
				t,
				"error",
				fmt.Sprint(err),
				"headless runs with Codex cannot guarantee tools or settings isolation: unsupported "+
					row.unsupported+"; use --allow-unsupported to continue without these controls",
			)
			equal(t, "engine starts", len(runner.Starts()), 0)
		})
	}
}

func TestCodexAllowUnsupportedKeepsSupportedControlsAndReportsDiagnostics(t *testing.T) {
	headlessJail(t)
	runner := fakeEngine(deps.StartOutput{Stdout: codexAnswer(`{"ok":true}`)})
	request := Request{
		Config: machineFor(t, pfmengine.Codex), Engine: pfmengine.Codex, Prompt: "hello",
		SystemPrompt: stringPtr("supported system"),
		Schema:       json.RawMessage(`{"type":"object","required":["ok"],"properties":{"ok":{"type":"boolean"}}}`),
		Tools:        stringPtr("none"), SettingsSources: stringPtr(""), StrictMCP: true, NoSessionPersistence: true,
		AllowUnsupported: true, Env: hostEnv(), Runner: runner,
	}
	result := mustRun(t, request)
	must(t, validateInstance(request.Schema, result.StructuredOutput))
	args := regexp.MustCompile(`model_instructions_file=\S+|--output-schema \S+`).
		ReplaceAllString(strings.Join(onlyStart(t, runner).Argv[1:], " "), "{file}")
	equal(t, "diagnostics and argv", strings.Join(result.Diagnostics, "\n")+"\n"+args,
		"unsupported control not applied for Codex: --tools\n"+
			"unsupported control not applied for Codex: --setting-sources\n"+
			"unsupported control not applied for Codex: --strict-mcp-config\n"+
			"exec -c {file} --json {file} --ephemeral --skip-git-repo-check --color never")
}

func TestCodexSealedAllowUnsupportedKeepsScratchAndWarnings(t *testing.T) {
	headlessJail(t)
	base := t.TempDir()
	runner := fakeEngine(deps.StartOutput{Stdout: codexAnswer("sealed")})
	result := mustRun(t, Request{
		Config: codexMachine(engineBinary(t), filepath.Join(base, "cx")), Engine: pfmengine.Codex,
		Prompt: "hello", TempDir: base, SystemPrompt: stringPtr("sealed replacement"), Sealed: true,
		AllowUnsupported: true, Args: []string{"-c", "openai_base_url=http://proxy"}, Env: hostEnv(), Runner: runner,
	})
	start := onlyStart(t, runner)
	scratchGone(t, start.Opts.Dir, base)
	args := start.Argv[1:]
	for _, want := range []string{"--ephemeral", "--ignore-user-config", "--ignore-rules"} {
		if !slices.Contains(args, want) {
			t.Errorf("sealed Codex argv missing %q: %#v", want, args)
		}
	}
	if !containsPair(args, "-c", "openai_base_url=http://proxy") {
		t.Errorf("sealed Codex opt-in did not preserve native proxy argument: %#v", args)
	}
	for _, forbidden := range []string{"--tools", "--setting-sources", "--strict-mcp-config"} {
		if slices.Contains(args, forbidden) {
			t.Errorf("sealed unsupported control reached Codex argv: %q in %#v", forbidden, args)
		}
	}
	if !slices.Contains(result.Diagnostics, "unsupported control not applied for Codex: --sealed (full isolation)") {
		t.Errorf("sealed warning missing: %#v", result.Diagnostics)
	}
}

func TestSchemaFileIsRemovedAfterCodexRun(t *testing.T) {
	headlessJail(t)
	runner := fakeEngine(deps.StartOutput{Stdout: codexAnswer(`{"answer":"ok"}`)})
	mustRun(t, Request{
		Config: machineFor(t, pfmengine.Codex), Engine: pfmengine.Codex,
		Prompt: "hello", Schema: json.RawMessage(`{"type":"object"}`), Env: hostEnv(), Runner: runner,
	})
	args := onlyStart(t, runner).Argv[1:]
	index := slices.Index(args, "--output-schema")
	if index < 0 || index+1 >= len(args) {
		t.Fatalf("output schema path missing from args: %#v", args)
	}
	if _, err := os.Stat(args[index+1]); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("temporary schema %q was not removed: stat err=%v", args[index+1], err)
	}
}

func TestArgumentsAllowFutureFlagsAndValidateSchemaBeforeLaunch(t *testing.T) {
	headlessJail(t)
	args, err := arguments(Request{
		Engine: pfmengine.Claude,
		Args:   []string{"--new-future-flag", "value"},
		Schema: json.RawMessage(`{"type":"string"}`),
	})
	must(t, err)
	if !containsPair(args, "--new-future-flag", "value") || !containsPair(args, "--json-schema", `{"type":"string"}`) {
		t.Fatalf("future args rejected or reordered, or the schema not passed losslessly: %#v", args)
	}
	// The account's claude.settings rides the run's --settings, under a caller's own.
	machine := claudeMachine("claude", filepath.Join(t.TempDir(), "overlaid"))
	machine.Accounts[0].Claude = &pfmconfig.ClaudePrefs{
		Settings: map[string]any{"env": map[string]any{"OWN_OVERLAY": "own", "MODEL": "account"}},
	}
	for _, row := range []struct {
		args  []string
		model string
	}{{nil, "account"}, {[]string{"--settings", `{"env":{"MODEL":"caller"}}`}, "caller"}} {
		args, err := arguments(Request{Engine: pfmengine.Claude, Config: machine, Account: 1, Args: row.args})
		must(t, err)
		index := slices.Index(args, "--settings")
		var payload struct {
			Env map[string]string `json:"env"`
		}
		if index < 0 || index+1 >= len(args) || json.Unmarshal([]byte(args[index+1]), &payload) != nil ||
			payload.Env["OWN_OVERLAY"] != "own" || payload.Env["MODEL"] != row.model {
			t.Errorf("args = %q, want one --settings with OWN_OVERLAY=own and MODEL=%s", args, row.model)
		}
	}
	_, err = Resolve(
		Request{Config: machineFor(t, pfmengine.Claude), Engine: pfmengine.Claude, Schema: json.RawMessage(`not-json`)},
	)
	equal(
		t,
		"invalid schema",
		errText(err),
		"invalid output schema: invalid character 'o' in literal null (expecting 'u')",
	)
}

func TestRunCodexLoginSelection(t *testing.T) {
	for _, withoutAccount := range []bool{false, true} {
		t.Run(fmt.Sprint("without account ", withoutAccount), func(t *testing.T) {
			headlessJail(t)
			home := t.TempDir()
			runner := fakeEngine(deps.StartOutput{})
			request := Request{
				Engine: pfmengine.Codex, Native: true, Prompt: "hello", Runner: runner, WithoutAccount: withoutAccount,
				Config: pfmconfig.Config{Codex: pfmconfig.CodexPrefs{Binary: engineBinary(t)}},
				Env:    hostEnv("CODEX_HOME=" + home),
			}
			if !withoutAccount {
				request.Config.CodexAccounts = []pfmconfig.CodexAccount{{ID: 1, Home: home}}
			}
			result, err := Run(context.Background(), request)
			starts := runner.Starts()
			if withoutAccount {
				if err != nil || result.ExitCode != 0 || result.IsError || len(starts) != 1 {
					t.Fatalf("without-account result=%+v error=%v starts=%v", result, err, starts)
				}
			} else if err == nil || !strings.Contains(err.Error(), "run codex login") ||
				result.ExitCode != -1 || !result.IsError || len(starts) != 0 {
				t.Fatalf("logged-out result=%+v error=%v starts=%v", result, err, starts)
			}
		})
	}
}
