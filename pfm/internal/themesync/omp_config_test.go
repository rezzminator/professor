package themesync

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

const (
	ompBinary    = "/opt/bin/omp"
	ompConfigRel = ".omp/agent/config.yml"
	ompThemeRel  = ".omp/agent/themes/professor.json"
)

// withOmp gives the harness an omp in use, its config.yml ("" for none), and
// an `omp config` that edits the file as omp does.
func (h *harness) withOmp(settings string) {
	h.t.Helper()
	h.t.Setenv(paths.EnvOMPRoot, "")
	h.write(".omp/agent/agent.db", "")
	if settings != "" {
		h.write(ompConfigRel, settings)
	}
	h.ompAnswers(fakeOmpConfig)
}

// ompAnswers rebuilds the runner with omp on PATH answering through handler.
func (h *harness) ompAnswers(handler func(context.Context, deps.RunCall) (deps.RunResult, error)) {
	h.rearm()
	h.runner.ScriptLookPath("omp", ompBinary, nil)
	h.runner.Handle([]string{ompBinary, "config"}, handler)
}

// ompRuns are the `omp config` calls made since the runner was last built.
func (h *harness) ompRuns() []string {
	var runs []string
	for _, call := range h.runner.Calls() {
		if call.Argv[0] == ompBinary {
			runs = append(runs, strings.Join(call.Argv[2:], " "))
		}
	}
	return runs
}

func ompRefuses(context.Context, deps.RunCall) (deps.RunResult, error) {
	return deps.RunResult{ExitCode: 1, Stderr: []byte("config.yml is locked\n")}, nil
}

// fakeOmpConfig is `omp config set|reset theme.{side} [value]` on the agent
// directory the call's environment names, every other key and comment kept.
func fakeOmpConfig(_ context.Context, call deps.RunCall) (deps.RunResult, error) {
	environment := map[string]string{"OMP_PROFILE": "inherited"}
	for _, entry := range call.Opts.Env {
		name, value, _ := strings.Cut(entry, "=")
		environment[name] = value
	}
	if environment["OMP_PROFILE"] != "" {
		return deps.RunResult{ExitCode: 1, Stderr: []byte("a profile moves omp off the home")}, nil
	}
	path := filepath.Join(environment["PI_CODING_AGENT_DIR"], "config.yml")
	content, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return deps.RunResult{}, err
	}
	var document yaml.Node
	if err := yaml.Unmarshal(content, &document); err != nil {
		return deps.RunResult{}, err
	}
	if document.Kind == 0 {
		document = yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode}}}
	}
	root, side := document.Content[0], strings.TrimPrefix(call.Argv[3], "theme.")
	theme := yamlChild(root, "theme")
	if theme == nil {
		theme = &yaml.Node{Kind: yaml.MappingNode}
		root.Content = append(root.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: "theme"}, theme)
	}
	slot := yamlChild(theme, side)
	switch call.Argv[2] {
	case "reset":
		yamlDrop(theme, side)
		if len(theme.Content) == 0 {
			yamlDrop(root, "theme")
		}
	default:
		value := call.Argv[4]
		if strings.HasPrefix(value, `"`) {
			if err := json.Unmarshal([]byte(value), &value); err != nil {
				return deps.RunResult{}, err
			}
		}
		if slot == nil {
			slot = &yaml.Node{Kind: yaml.ScalarNode}
			theme.Content = append(theme.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: side}, slot)
		}
		slot.SetString(value)
	}
	var out bytes.Buffer
	encoder := yaml.NewEncoder(&out)
	encoder.SetIndent(2)
	if err := encoder.Encode(&document); err != nil {
		return deps.RunResult{}, err
	}
	return deps.RunResult{}, os.WriteFile(path, out.Bytes(), 0o600)
}

func yamlChild(mapping *yaml.Node, key string) *yaml.Node {
	for index := 0; index < len(mapping.Content); index += 2 {
		if mapping.Content[index].Value == key {
			return mapping.Content[index+1]
		}
	}
	return nil
}

func yamlDrop(mapping *yaml.Node, key string) {
	for index := 0; index < len(mapping.Content); index += 2 {
		if mapping.Content[index].Value == key {
			mapping.Content = append(mapping.Content[:index], mapping.Content[index+2:]...)
			return
		}
	}
}

func TestOmpSlotValuesReadsEverySpelling(t *testing.T) {
	for _, tc := range []struct {
		name, file, content string
		want                map[string]string
		err                 string
	}{
		{name: "no file", want: map[string]string{}},
		{name: "empty", file: "config.yml", want: map[string]string{}},
		{name: "no theme", file: "config.yml", content: "tui: {}\n", want: map[string]string{}},
		{name: "null theme", file: "config.yml", content: "theme:\ntui: {}\n", want: map[string]string{}},
		{
			name: "one slot", file: "config.yml", content: "theme:\n  dark: titanium # mine\n",
			want: map[string]string{"theme.dark": "titanium"},
		},
		{
			name: "flow, quoted, a null slot", file: "config.yml", content: `theme: {dark: "a b", light: null}`,
			want: map[string]string{"theme.dark": "a b"},
		},
		{
			name: "config.yaml", file: "config.yaml", content: "theme:\n  light: light\n",
			want: map[string]string{"theme.light": "light"},
		},
		{
			name: "the old one-line theme", file: "config.yml", content: "theme: nord\n",
			err: "themesync: {home}/config.yml holds omp's old one-line `theme: nord`: " +
				"pick a dark and a light theme in omp's settings once",
		},
		{
			name: "not a mapping", file: "config.yml", content: "- a\n",
			err: "themesync: parse {home}/config.yml: yaml: unmarshal errors:\n" +
				"  line 1: cannot unmarshal !!seq into themesync.ompSettings",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			if tc.file != "" {
				writeFile(t, filepath.Join(home, tc.file), tc.content)
			}
			got, _, err := ompSlotValues(home)
			text := ""
			if err != nil {
				text = strings.ReplaceAll(err.Error(), home, "{home}")
			}
			if text != tc.err || !maps.Equal(got, tc.want) {
				t.Errorf("slots = %v (%s), want %v (%s)", got, text, tc.want, tc.err)
			}
		})
	}
}

// omp's config.yml is written by omp alone: a set that fails is the row's
// error, naming the command and why, and the next sync sets it.
func TestOmpConfigFailureIsNamedAndRetried(t *testing.T) {
	h := newHarness(t)
	h.withOmp("theme:\n  dark: titanium\n")
	h.ompAnswers(ompRefuses)
	wantVerdict(t, h.on(), surfaceOmp, VerdictError,
		"themesync: omp config set theme.dark professor ({tmp}/.omp/agent) exited 1: config.yml is locked")
	if got := h.read(ompConfigRel); got != "theme:\n  dark: titanium\n" {
		t.Errorf("config.yml after a refused set = %q, want it untouched", got)
	}
	h.ompAnswers(fakeOmpConfig)
	wantVerdict(t, h.sync(false), surfaceOmp, VerdictInSync, "")
	h.restoreAll()
	if got := h.read(ompConfigRel); got != "theme:\n  dark: titanium\n" {
		t.Errorf("config.yml after off = %q, want what it held before the first try", got)
	}
}
