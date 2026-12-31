package installer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/deps"
)

// ompSettingsRunner is omp's `config list|set|reset` over an in-memory config.
type ompSettingsRunner struct {
	deps.Runner
	home   string
	values map[string]any
	fail   string
}

func (runner *ompSettingsRunner) Run(
	_ context.Context,
	argv []string,
	options deps.RunOptions,
) (deps.RunResult, error) {
	if !slices.Contains(options.Env, "PI_CODING_AGENT_DIR="+runner.home) {
		return deps.RunResult{}, errors.New("omp ran on another home")
	}
	if argv[2] == runner.fail {
		return deps.RunResult{ExitCode: 1, Stderr: []byte("config is locked\n")}, nil
	}
	switch argv[2] {
	case "list":
		listed := map[string]map[string]any{}
		for key, value := range runner.values {
			listed[key] = map[string]any{"value": value, "type": "any"}
		}
		out, err := json.Marshal(listed)
		return deps.RunResult{Stdout: out}, err
	case "set":
		var value any
		if json.Unmarshal([]byte(argv[4]), &value) != nil {
			value = argv[4]
		}
		runner.values[argv[3]] = value
	case "reset":
		delete(runner.values, argv[3])
	}
	return deps.RunResult{}, nil
}

// TestOMPUIRoundTrip: install stages the status lines and the commands and turns
// off omp's own copies of what they show, except a setting the user chose; a
// later run leaves settings alone, also one turned back since, but for those that
// came with the prompt, set once in an extension from before it; uninstall
// removes the files and resets only what still holds install's value. A failed
// settings change leaves the extension absent, so the next run repeats it.
func TestOMPUIRoundTrip(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	home, repo := filepath.Join(root, "agent"), filepath.Join(root, "clone")
	body := "# Ultimate\n\nGo past it.\n"
	for _, command := range ompCommands {
		writeFixture(
			t,
			filepath.Join(repo, filepath.FromSlash(command.skill())),
			"---\nname: "+command.name+"\ndescription: d\n---\n"+body,
		)
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	runner := &ompSettingsRunner{home: home, values: map[string]any{"display.pinnedAgents": "full"}, fail: "set"}
	var output bytes.Buffer
	e := &engine{apply: true, options: Options{
		Mode: ModeApply, Home: root, SourceRepo: repo, OMPHomes: []string{home}, ProcessRunner: runner, Stdout: &output,
	}}
	extension, command := filepath.Join(
		home,
		"extensions",
		"professor-ui.ts",
	), filepath.Join(
		home,
		"commands",
		"ultimate.md",
	)
	effort := filepath.Join(home, "extensions", "professor-effort.ts")
	harvester := filepath.Join(home, "extensions", "professor-harvester.ts")
	artifacts := filepath.Join(home, "extensions", "professor-artifacts.ts")
	crosschat := filepath.Join(home, "extensions", "professor-crosschat.ts")
	cache := filepath.Join(home, "extensions", "professor-cache.ts")
	handoff := filepath.Join(home, "extensions", "professor-handoff.ts")
	mouse := filepath.Join(home, "extensions", "professor-mouse.ts")
	reload := filepath.Join(home, "extensions", "professor-reload.ts")
	newchat := filepath.Join(home, "extensions", "professor-newchat.ts")

	if err := e.wireOMPUI(t.Context()); err == nil || !strings.Contains(err.Error(), "config is locked") {
		t.Fatalf("a refused setting returned %v, want omp's own words", err)
	}
	if _, err := os.Stat(extension); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("extension staged over a refused setting: %v", err)
	}

	runner.fail = ""
	if err := e.wireOMPUI(t.Context()); err != nil {
		t.Fatal(err)
	}
	want, err := readAsset(ompUIAsset)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(want, []byte(`PROMPT_SHAPE = "`+ompPromptShape+`"`)) {
		t.Fatalf("the extension registers no prompt named %s", ompPromptShape)
	}
	if got := readFixture(t, extension); got != string(want) {
		t.Fatalf("staged extension differs from the asset: %d bytes, want %d", len(got), len(want))
	}
	if got := readFixture(
		t,
		command,
	); !strings.HasSuffix(got, "\n---\n"+body) ||
		strings.Contains(got, "name: ultimate") {
		t.Fatalf("command is not the skill's body under omp's frontmatter:\n%s", got)
	}
	closeout := filepath.Join(home, "commands", "closeout.md")
	own, err := readAsset("omp/closeout.md")
	if err != nil {
		t.Fatal(err)
	}
	if got := readFixture(t, closeout); !strings.HasSuffix(got, "\n---\n"+string(own)) ||
		strings.Contains(got, "argument-hint") {
		t.Fatalf("/closeout is not omp's own text under omp's frontmatter:\n%s", got)
	}
	if runner.values["display.pinnedAgents"] != "full" || runner.values["statusLine.preset"] != "custom" {
		t.Fatalf("settings after install: %v", runner.values)
	}

	if want, err := readAsset(ompEffortAsset); err != nil || readFixture(t, effort) != string(want) {
		t.Fatalf("staged effort switch differs from the asset (%v)", err)
	}
	if want, err := readAsset(ompHarvesterAsset); err != nil || readFixture(t, harvester) != string(want) {
		t.Fatalf("staged harvester tools differ from the asset (%v)", err)
	}
	if want, err := readAsset(ompCacheAsset); err != nil || readFixture(t, cache) != string(want) {
		t.Fatalf("staged cache rule differs from the asset (%v)", err)
	}
	if want, err := readAsset(ompCrosschatAsset); err != nil || readFixture(t, crosschat) != string(want) {
		t.Fatalf("staged crosschat loader differs from the asset (%v)", err)
	}
	if want, err := readAsset(ompHandoffAsset); err != nil || readFixture(t, handoff) != string(want) {
		t.Fatalf("staged handoff compaction differs from the asset (%v)", err)
	}
	if want, err := readAsset(ompMouseAsset); err != nil || readFixture(t, mouse) != string(want) {
		t.Fatalf("staged mouse selection differs from the asset (%v)", err)
	}
	if want, err := readAsset(ompReloadAsset); err != nil || readFixture(t, reload) != string(want) {
		t.Fatalf("staged reload differs from the asset (%v)", err)
	}
	if want, err := readAsset(ompNewchatAsset); err != nil || readFixture(t, newchat) != string(want) {
		t.Fatalf("staged /handoff differs from the asset (%v)", err)
	}
	if want, err := readAsset(ompArtifactsAsset); err != nil || readFixture(t, artifacts) != string(want) {
		t.Fatalf("staged artifact tool differs from the asset (%v)", err)
	}
	if runner.values[ompEffortCap.key] != false {
		t.Fatalf("a grant above the parent's effort stays capped: %v", runner.values[ompEffortCap.key])
	}

	agents, ok := runner.values[ompAgentCache.key].(map[string]any)
	if !ok || agents["task"] != "short" || agents["scout"] != "short" {
		t.Fatalf("sub-agent cache after install: %v", runner.values[ompAgentCache.key])
	}

	runner.values["statusLine.preset"] = "nerd"
	delete(runner.values, "statusLine.contextLine")
	delete(runner.values, ompAgentCache.key) // an install from before the setting gets it on update
	delete(runner.values, "composer.shape")  // and one from before the prompt its settings, the old segments moved on
	runner.values["statusLine.leftSegments"] = []any{"pi", "mode"}
	runner.values["tui.screen"] = "inline"
	writeFixture(t, extension, "// an older release\n")
	if err := e.wireOMPUI(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, set := runner.values["statusLine.contextLine"]; set || runner.values["statusLine.preset"] != "nerd" {
		t.Fatalf("an update changed settings the user turned back: %v", runner.values)
	}
	if segments, _ := json.Marshal(runner.values["statusLine.leftSegments"]); string(segments) != `["mode"]` ||
		runner.values["composer.shape"] != ompPromptShape || runner.values["tui.screen"] != "inline" {
		t.Fatalf("an update from before the prompt left settings %v", runner.values)
	}
	delete(runner.values, "composer.shape")
	writeFixture(t, extension, "// a release with "+ompPromptShape+"\n")
	if err := e.wireOMPUI(t.Context()); err != nil {
		t.Fatal(err)
	}
	if shape, set := runner.values["composer.shape"]; set {
		t.Fatalf("an update set the prompt %v the user turned back", shape)
	}
	if _, set := runner.values[ompAgentCache.key]; !set {
		t.Fatal("an update left sub-agents on the chat's own cache lifetime")
	}

	e.options.Mode = ModeUninstall
	if err := e.wireOMPUI(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{
		extension, effort, harvester, artifacts, cache, crosschat, handoff, mouse, reload, newchat, command, closeout,
	} {
		if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("uninstall left %s: %v", path, err)
		}
	}
	if len(runner.values) != 3 || runner.values["display.pinnedAgents"] != "full" ||
		runner.values["statusLine.preset"] != "nerd" || runner.values["tui.screen"] != "inline" {
		t.Fatalf("uninstall left settings %v, want only the user's three", runner.values)
	}
}
