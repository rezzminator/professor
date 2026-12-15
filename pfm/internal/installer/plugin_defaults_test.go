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
	dropped, kept := defaults[len(defaults)-1], defaults[:len(defaults)-1]
	listed := `{"claude":{"plugins":["` + strings.Join(kept, `","`) + `"]}}`
	added := `{"claude":{"plugins":["` + strings.Join(defaults, `","`) + `"]}}`
	sorted := slices.Sorted(slices.Values(defaults))
	recordAll := `["` + strings.Join(sorted, `","`) + `"]` + "\n"
	withoutDropped := slices.DeleteFunc(slices.Clone(sorted), func(name string) bool { return name == dropped })
	recordRest := `["` + strings.Join(withoutDropped, `","`) + `"]` + "\n"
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
			out: addRow + recordRow(defaults, false), wantPlan: defaults,
		},
		{
			name: "offered and removed", file: listed, record: recordAll, wantFile: listed, wantRecord: recordAll,
			wantPlan: kept,
		},
		{
			name: "new since the record", file: listed, record: recordRest, wantFile: added, wantRecord: recordAll,
			out: addRow + recordRow([]string{dropped}, false), wantPlan: defaults,
		},
		{
			name: "default list", file: `{"version":2}`, wantFile: `{"version":2}`, wantRecord: recordAll,
			out: recordRow(defaults, true), wantPlan: kept,
		},
		{
			name: "retired default", file: listed, wantFile: listed, removed: []string{dropped + "@professor"},
			wantRecord: `["` + strings.Join(slices.Sorted(slices.Values(kept)), `","`) + `"]` + "\n",
			out:        recordRow(kept, true), wantPlan: kept,
		},
		{
			name: "check", file: listed, wantFile: listed, check: true,
			out: addRow + recordRow(defaults, false), wantPlan: defaults,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			config := filepath.Join(home, "clone", "pfm.config.json")
			writeFixture(t, config, tc.file)
			record := offeredDefaultPluginsPath(home)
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
				retired: &retired.Lists{ClaudePluginsRemoved: tc.removed},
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
