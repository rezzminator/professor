package installer

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/paths"
)

// ompSettingsFixture is an engine over homes, the runner answering for the first, whose record is recorded ("" none).
func ompSettingsFixture(
	t *testing.T, held, recorded string, homes ...string,
) (*engine, *ompSettingsRunner, *bytes.Buffer) {
	t.Helper()
	root := t.TempDir()
	for index, home := range homes {
		homes[index] = filepath.Join(root, home)
		must(t, os.MkdirAll(homes[index], 0o700))
	}
	runner := &ompSettingsRunner{home: homes[0], values: map[string]any{}}
	must(t, json.Unmarshal([]byte(held), &runner.values))
	if recorded != "" {
		path, err := json.Marshal(paths.PhysicalPath(filepath.Join(homes[0], "config.yml")))
		must(t, err)
		writeFixture(t, OMPSettingsRecordPath(root), `{`+string(path)+`:`+recorded+`}`)
	}
	output := &bytes.Buffer{}
	return &engine{apply: true, options: Options{
		Mode: ModeApply, Home: root, OMPHomes: homes, ProcessRunner: runner, Stdout: output,
	}}, runner, output
}

// compactJSON is value as JSON, "" for a key that is not set.
func compactJSON(t *testing.T, value any, set bool) string {
	t.Helper()
	if !set {
		return ""
	}
	encoded, err := json.Marshal(value)
	must(t, err)
	return string(encoded)
}

// TestOMPSettingsOnANewHome: a home that sets nothing gets every shipped value, and a second run writes nothing.
func TestOMPSettingsOnANewHome(t *testing.T) {
	t.Parallel()
	e, runner, _ := ompSettingsFixture(t, `{}`, "", "agent")
	must(t, e.wireOMPSettings(t.Context()))
	const want = `{"composer.shape":"professor-prompt","dev.autoqa":false,"display.collapseCompacted":false,` +
		`"display.pinnedAgents":"off","extensionRenderers.assistantText":true,"extensionRenderers.transcriptPresenters":true,` +
		`"providers.webKeyless":true,"statusLine.contextLine":"off",` +
		`"statusLine.leftSegments":["mode"],` +
		`"statusLine.preset":"custom","statusLine.rightSegments":[],"statusLine.sessionAccent":false,` +
		`"task.agentCacheRetentionOverrides":{"init":"short","reviewer":"short","scout":"short",` +
		`"security-reviewer":"short","sonic":"short","task":"short"},"task.capEffortAtParent":false,` +
		`"task.maxConcurrency":64,"task.maxRecursionDepth":8,"tui.screen":"fullscreen"}`
	if got := compactJSON(t, runner.values, true); got != want {
		t.Errorf("settings after install:\n%s\nwant\n%s", got, want)
	}
	record := readFixture(t, OMPSettingsRecordPath(e.options.Home))
	changed := e.report.Changed
	must(t, e.wireOMPSettings(t.Context()))
	if e.report.Changed != changed || runner.lists != 2 ||
		readFixture(t, OMPSettingsRecordPath(e.options.Home)) != record {
		t.Errorf("a second run changed %d things in %d lists", e.report.Changed-changed, runner.lists-1)
	}
}

// TestOMPSettingsOverAHeldValue holds which value stands, and which one the
// record names, for what a home held, install wrote last and omp.settings
// orders. want and wantRecord name keys to JSON values, "" for none.
func TestOMPSettingsOverAHeldValue(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, held, record, fail, hidden string
		user                             map[string]any
		uninstall                        bool
		want, wantRecord                 map[string]string
		output, err                      string
	}{
		{
			name: "the user's own value stays", held: `{"tui.screen":"inline"}`, record: `{"tui.screen":"fullscreen"}`,
			want: map[string]string{"tui.screen": `"inline"`, "statusLine.preset": `"custom"`},
			wantRecord: map[string]string{
				"tui.screen": `"fullscreen"`, "statusLine.preset": `"custom"`,
			},
			output: "omp tui.screen in {home}: keeping your own value",
		},
		{
			name: "omp.settings outranks it", held: `{"tui.screen":"inline","task.maxConcurrency":3}`, record: `{}`,
			user:       map[string]any{"tui.screen": "alternate", "compaction.thresholdPercent": json.Number("-1")},
			want:       map[string]string{"tui.screen": `"alternate"`, "compaction.thresholdPercent": "-1", "task.maxConcurrency": "3"},
			wantRecord: map[string]string{"tui.screen": `"alternate"`, "compaction.thresholdPercent": "-1", "task.maxConcurrency": ""},
			output:     "set omp compaction.thresholdPercent = -1 in {home}",
		},
		{
			name: "install's last value moves on", held: `{"task.maxConcurrency":48}`, record: `{"task.maxConcurrency":48}`,
			want: map[string]string{"task.maxConcurrency": "64"}, wantRecord: map[string]string{"task.maxConcurrency": "64"},
		},
		{
			name:       "a home from before the record",
			held:       `{"statusLine.leftSegments":["pi","mode"],"statusLine.sessionAccent":true,"task.maxRecursionDepth":2}`,
			want:       map[string]string{"statusLine.leftSegments": `["mode"]`, "statusLine.sessionAccent": "true", "task.maxRecursionDepth": "2"},
			wantRecord: map[string]string{"statusLine.leftSegments": `["mode"]`, "statusLine.sessionAccent": "", "task.maxRecursionDepth": ""},
		},
		{
			name: "a key that left both", held: `{"old.kept":1,"old.changed":2}`, record: `{"old.kept":1,"old.changed":1}`,
			want:       map[string]string{"old.kept": "", "old.changed": "2"},
			wantRecord: map[string]string{"old.kept": "", "old.changed": ""},
			output:     "reset omp old.kept in {home}",
		},
		{
			name: "a null takes a shipped value back", held: `{"tui.screen":"fullscreen"}`, record: `{"tui.screen":"fullscreen"}`,
			user: map[string]any{"tui.screen": nil, "display.pinnedAgents": nil},
			want: map[string]string{"tui.screen": "", "display.pinnedAgents": ""}, wantRecord: map[string]string{"tui.screen": ""},
		},
		{
			name: "one refused key", held: `{}`, fail: "statusLine.preset",
			want:       map[string]string{"statusLine.preset": "", "tui.screen": `"fullscreen"`},
			wantRecord: map[string]string{"statusLine.preset": "", "tui.screen": `"fullscreen"`},
			err:        "omp config set -- statusLine.preset in {home}: exit 1: config is locked",
		},
		{
			name: "a withheld value omp.settings names", held: `{"some.token":"abc"}`, hidden: "some.token",
			user: map[string]any{"some.token": "abc"},
			want: map[string]string{"some.token": `"abc"`}, wantRecord: map[string]string{"some.token": ""},
		},
		{
			name: "uninstall", uninstall: true, user: map[string]any{"task.maxConcurrency": json.Number("5")},
			held:   `{"tui.screen":"fullscreen","task.maxConcurrency":5,"statusLine.preset":"nerd"}`,
			record: `{"tui.screen":"fullscreen","task.maxConcurrency":5,"statusLine.preset":"custom"}`,
			want:   map[string]string{"tui.screen": "", "task.maxConcurrency": "", "statusLine.preset": `"nerd"`, "display.pinnedAgents": ""},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			e, runner, output := ompSettingsFixture(t, tc.held, tc.record, "agent")
			runner.fail, runner.hidden, e.options.OMPSettings = tc.fail, tc.hidden, tc.user
			if tc.uninstall {
				e.options.Mode = ModeUninstall
			}
			inHome := func(text string) string { return strings.ReplaceAll(text, "{home}", runner.home) }
			err := e.wireOMPSettings(t.Context())
			if tc.err == "" && err != nil || tc.err != "" && (err == nil || err.Error() != inHome(tc.err)) {
				t.Fatalf("err = %v, want %q", err, inHome(tc.err))
			}
			for key, want := range tc.want {
				value, set := runner.values[key]
				if got := compactJSON(t, value, set); got != want {
					t.Errorf("%s = %s, want %s", key, got, want)
				}
			}
			if !strings.Contains(output.String(), inHome(tc.output)) {
				t.Errorf("printed\n%s\nwithout %q", output, inHome(tc.output))
			}
			path := OMPSettingsRecordPath(e.options.Home)
			if tc.uninstall {
				if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("uninstall left the record: %v", err)
				}
				return
			}
			var record map[string]map[string]any
			must(t, json.Unmarshal([]byte(readFixture(t, path)), &record))
			wrote := record[paths.PhysicalPath(filepath.Join(runner.home, "config.yml"))]
			for key, want := range tc.wantRecord {
				value, set := wrote[key]
				if got := compactJSON(t, value, set); got != want {
					t.Errorf("recorded %s = %s, want %s", key, got, want)
				}
			}
		})
	}
}

// TestOMPSettingsAcrossHomes: homes on one config.yml are written once, and a
// home omp fails on does not stop the next.
func TestOMPSettingsAcrossHomes(t *testing.T) {
	t.Parallel()
	e, runner, _ := ompSettingsFixture(t, `{}`, "", "agent", "linked")
	writeFixture(t, filepath.Join(runner.home, "config.yml"), "")
	must(t, os.Symlink(filepath.Join(runner.home, "config.yml"), filepath.Join(e.options.OMPHomes[1], "config.yml")))
	must(t, e.wireOMPSettings(t.Context()))
	if runner.lists != 1 {
		t.Errorf("one config.yml was listed %d times", runner.lists)
	}

	e, runner, _ = ompSettingsFixture(t, `{}`, "", "agent", "failing")
	slices.Reverse(e.options.OMPHomes)
	err := e.wireOMPSettings(t.Context())
	if err == nil || !strings.Contains(err.Error(), "omp ran on another home") ||
		runner.values["tui.screen"] != "fullscreen" {
		t.Errorf("after a home that failed (%v) the next holds %v", err, runner.values)
	}
}

// TestOMPSettingsRefuseAnUnreadableRecord: without the record, install cannot tell its own values from the user's.
func TestOMPSettingsRefuseAnUnreadableRecord(t *testing.T) {
	t.Parallel()
	e, runner, _ := ompSettingsFixture(t, `{"tui.screen":"inline"}`, `{`, "agent")
	err := e.wireOMPSettings(t.Context())
	want := "parse the omp settings install wrote " + OMPSettingsRecordPath(e.options.Home) +
		": unexpected end of JSON input"
	if err == nil || err.Error() != want || len(runner.values) != 1 {
		t.Errorf("err = %v, want %q; settings %v", err, want, runner.values)
	}
}

// TestExampleOMPSettingsAreTheDefaults: the example's omp.settings, which a
// first install seeds, is pfm's shipped omp settings, and each says why it is set.
func TestExampleOMPSettingsAreTheDefaults(t *testing.T) {
	t.Parallel()
	path := filepath.Join("..", "..", "..", "example.pfm.config.json")
	raw, err := os.ReadFile(path)
	must(t, err)
	var example struct {
		OMP struct {
			Settings map[string]any `json:"settings"`
		} `json:"omp"`
	}
	must(t, json.Unmarshal(raw, &example))
	shipped := map[string]any{}
	for key, setting := range ompSettingsShipped().Settings {
		shipped[key] = setting.Value
		if setting.Reason == "" {
			t.Errorf("%s ships without a reason", key)
		}
	}
	got, want := compactJSON(t, example.OMP.Settings, true), compactJSON(t, shipped, true)
	if got != want {
		t.Errorf("%s omp.settings = %s, want the shipped %s", path, got, want)
	}
}
