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

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/retired"
)

// TestOfferDefaultPlugins: an explicit claude.plugins lacking a default this
// host was never offered gains it in pfm.config.json (backup kept), in the
// plan and in the offered record, through change rows naming the opt-out; a
// default the record holds stays out; a host on the default list keeps its
// file and is recorded; a retired default is never added; a check run plans
// the addition and writes nothing.
func TestOfferDefaultPlugins(t *testing.T) {
	var defaults []string
	for _, plugin := range pfmconfig.DefaultClaudePlugins() {
		defaults = append(defaults, plugin.Name())
	}
	if len(defaults) < 2 {
		t.Fatalf("DefaultClaudePlugins = %v, want two or more", defaults)
	}
	// god-speed is the default that joined after the record's baseline.
	dropped := "god-speed"
	var kept []string
	for _, name := range defaults {
		if name != dropped {
			kept = append(kept, name)
		}
	}
	if len(kept) != len(defaults)-1 {
		t.Fatalf("DefaultClaudePlugins = %v, want %s among them", defaults, dropped)
	}
	listed := `{"claude":{"plugins":["` + strings.Join(kept, `","`) + `"]}}`
	planned := append(slices.Clone(kept), dropped) // an added default is appended
	added := `{"claude":{"plugins":["` + strings.Join(planned, `","`) + `"]}}`
	withoutFlights := slices.DeleteFunc(slices.Clone(kept), func(name string) bool { return name == "flights" })
	listedWithoutFlights := `{"claude":{"plugins":["` + strings.Join(withoutFlights, `","`) + `"]}}`
	addedWithoutFlights := `{"claude":{"plugins":["` + strings.Join(
		append(slices.Clone(withoutFlights), dropped),
		`","`,
	) + `"]}}`
	sorted := slices.Sorted(slices.Values(defaults))
	recordAll := `["` + strings.Join(sorted, `","`) + `"]` + "\n"
	withoutDropped := slices.DeleteFunc(slices.Clone(sorted), func(name string) bool { return name == dropped })
	recordRest := `["` + strings.Join(withoutDropped, `","`) + `"]` + "\n"
	// A default offered and removed under its former name stays out under the new one.
	listedWithoutRenamed := strings.Replace(listed, `"thinking-harder",`, "", 1)
	recordFormer := strings.Replace(recordAll, `"thinking-harder"`, `"auto-effort"`, 1)
	if listedWithoutRenamed == listed || recordFormer == recordAll {
		t.Fatalf("DefaultClaudePlugins = %v, want thinking-harder among them", defaults)
	}
	addRow := "  change  add new default plugins in {config} (original kept as {backup}): claude.plugins: added " +
		dropped + ", new defaults this host was never offered; to opt out, remove a name from claude.plugins: " +
		"it is not added again\n"
	recordRow := func(names []string, none bool) string {
		row := "  change  record the default plugins offered to this host in {record}: " + strings.Join(names, ", ")
		if none {
			row += " (none added to claude.plugins)"
		}
		return row + "\n"
	}
	for _, tc := range []struct {
		name, file, record, wantFile, wantRecord, out string
		removed                                       []string
		check                                         bool
		wantPlan                                      []string
	}{
		{
			name: "never offered", file: listed, wantFile: added, wantRecord: recordAll,
			out: addRow + recordRow([]string{dropped}, false), wantPlan: planned,
		},
		{
			name: "no record keeps a left-out baseline default out", file: listedWithoutFlights,
			wantFile: addedWithoutFlights, wantRecord: recordAll,
			out: addRow + recordRow([]string{dropped}, false), wantPlan: planned,
		},
		{
			name: "offered and removed", file: listed, record: recordAll, wantFile: listed, wantRecord: recordAll,
			wantPlan: kept,
		},
		{
			name: "removed under its former name", file: listedWithoutRenamed, record: recordFormer,
			wantFile: listedWithoutRenamed, wantRecord: recordFormer, wantPlan: kept,
		},
		{
			name: "new since the record", file: listed, record: recordRest, wantFile: added, wantRecord: recordAll,
			out: addRow + recordRow([]string{dropped}, false), wantPlan: planned,
		},
		{
			name: "default list", file: `{"version":2}`, wantFile: `{"version":2}`, wantRecord: recordAll,
			out: recordRow([]string{dropped}, true), wantPlan: kept,
		},
		{
			name: "retired default", file: listed, wantFile: listed, removed: []string{dropped + "@professor"},
			wantPlan: kept,
		},
		{
			name: "check", file: listed, wantFile: listed, check: true,
			out: addRow + recordRow([]string{dropped}, false), wantPlan: planned,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			config := filepath.Join(home, "clone", "pfm.config.json")
			writeFixture(t, config, tc.file)
			record := OfferedDefaultPluginsPath(home)
			if tc.record != "" {
				writeFixture(t, record, tc.record)
			}
			var out bytes.Buffer
			plan := make([]pfmconfig.ClaudePlugin, 0, len(kept))
			for _, name := range kept {
				plan = append(plan, pfmconfig.ClaudePlugin{ID: name})
			}
			inst := &engine{options: Options{
				Home: home, MCPConfigPath: config, Stdout: &out, ClaudePlugins: plan,
				retired: &retired.Lists{
					ClaudePluginsRemoved: tc.removed,
					ClaudePlugins: map[string][]string{
						"handoff-compaction": {"forward-compaction@professor"},
						"thinking-harder":    {"auto-effort@professor"},
					},
				},
			}, apply: !tc.check, stamp: "20261215-120000"}
			if err := inst.offerDefaultPlugins(); err != nil {
				t.Fatalf("offerDefaultPlugins: %v\n%s", err, out.String())
			}
			backup := filepath.Join(home, ".local", "state", "pfm", "config-backups",
				"pfm.config.json.pre-professor-20261215-120000")
			fill := strings.NewReplacer("{config}", config, "{backup}", backup, "{record}", record)
			if got, want := out.String(), fill.Replace(tc.out); got != want {
				t.Fatalf("output\n%q\nwant\n%q", got, want)
			}
			var gotFile struct {
				Claude struct{ Plugins []string } `json:"claude"`
			}
			wantFile := gotFile
			if err := json.Unmarshal([]byte(readFixture(t, config)), &gotFile); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(tc.wantFile), &wantFile); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(gotFile.Claude.Plugins, wantFile.Claude.Plugins) {
				t.Fatalf("%s claude.plugins = %v, want %v", config, gotFile.Claude.Plugins, wantFile.Claude.Plugins)
			}
			if tc.wantFile == added && !tc.check {
				if got := readFixture(t, backup); got != tc.file {
					t.Fatalf("backup %s = %q, want %q", backup, got, tc.file)
				}
			}
			gotRecord, err := os.ReadFile(record)
			if tc.wantRecord == "" {
				if !errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("record %s = %q, %v; want none", record, gotRecord, err)
				}
			} else if string(gotRecord) != tc.wantRecord {
				t.Fatalf("record %s = %q, %v; want %q", record, gotRecord, err, tc.wantRecord)
			}
			var gotPlan []string
			for _, plugin := range inst.options.ClaudePlugins {
				gotPlan = append(gotPlan, plugin.ID)
			}
			if !slices.Equal(gotPlan, tc.wantPlan) {
				t.Fatalf("planned claude.plugins = %v, want %v", gotPlan, tc.wantPlan)
			}
		})
	}
}
