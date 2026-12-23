package installer

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/claudeplugin"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/retired"
)

// shippedRetiredPlugins reads the clone's retired lists and keeps their
// claudePlugins rows by successor, the no-successor key already lifted out.
func shippedRetiredPlugins(t *testing.T) *retired.Lists {
	t.Helper()
	repo, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	lists, err := retired.ReadLists(repo)
	if err != nil {
		t.Fatalf("ReadLists(%s): %v", repo, err)
	}
	if len(lists.ClaudePlugins) == 0 {
		t.Fatalf("%s lists no retired Claude plugin with a successor", filepath.Join(repo, retired.FileRel))
	}
	return &retired.Lists{ClaudePlugins: lists.ClaudePlugins}
}

// TestClaudePluginGapsSparesListedKeys: a plugin enabled under two or more keys
// is named unless claude.plugins lists every one of them — pfm install would
// enable a disabled listed key again — and a key from the file prints with its
// control characters escaped.
func TestClaudePluginGapsSparesListedKeys(t *testing.T) {
	ours := ClaudePluginTarget{Name: "bar", ID: "bar@professor", Own: true}
	theirs := ClaudePluginTarget{Name: "bar", ID: "bar@x", MarketplaceName: "x"}
	fooA := ClaudePluginTarget{Name: "foo", ID: "foo@a", MarketplaceName: "a"}
	fooB := ClaudePluginTarget{Name: "foo", ID: "foo@b", MarketplaceName: "b"}
	disable := "keep one copy: claude plugin disable each other key"
	for _, test := range []struct {
		name    string
		targets []ClaudePluginTarget
		enabled []string
		want    []ClaudePluginGap
	}{
		{"two listed full ids", []ClaudePluginTarget{fooA, fooB}, []string{"foo@a", "foo@b"}, nil},
		{"a bare name and a listed full id", []ClaudePluginTarget{ours, theirs}, []string{"bar@professor", "bar@x"}, nil},
		{"a listed id and a stranger", []ClaudePluginTarget{fooA}, []string{"foo@a", "foo@c"}, []ClaudePluginGap{{
			"plugin foo enabled twice (foo@a and foo@c) in {file}", disable,
		}}},
		{"a key with a control character", nil, []string{"baz@one", "baz@t\nwo"}, []ClaudePluginGap{{
			`plugin baz enabled twice (baz@one and baz@t\nwo) in {file}`, disable,
		}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "settings.json")
			enabled := map[string]bool{}
			for _, id := range test.enabled {
				enabled[id] = true
			}
			raw, _ := json.Marshal(map[string]any{"enabledPlugins": enabled})
			if err := os.WriteFile(file, raw, 0o600); err != nil {
				t.Fatal(err)
			}
			gaps := claudePluginDuplicateGaps(mustSettings(t, file), file, test.targets)
			for index := range test.want {
				test.want[index].Problem = strings.ReplaceAll(test.want[index].Problem, "{file}", file)
			}
			if fmt.Sprint(gaps) != fmt.Sprint(test.want) {
				t.Fatalf("got %q want %q", gaps, test.want)
			}
		})
	}
}

func mustSettings(t *testing.T, file string) map[string]any {
	t.Helper()
	document, err := claudeplugin.ReadSettings(file)
	if err != nil {
		t.Fatal(err)
	}
	return document
}

// TestEnsureClaudePluginsDisablesARetiredPlugin: a plugin the retired lists
// name renamed to thinking-harder; install ensures the successor and then sets
// each enabled retired id false (never uninstalls it).
func TestEnsureClaudePluginsDisablesARetiredPlugin(t *testing.T) {
	const retiredGitHub, retiredDev = "old-effort@old-effort", "old-effort@old-effort-dev"
	settings := `{"enabledPlugins":{"` + retiredGitHub + `":true,"` + retiredDev + `":true,"other@market":true}}`
	readEnabled := func(t *testing.T, dir string) map[string]any {
		t.Helper()
		var document struct {
			Enabled map[string]any `json:"enabledPlugins"`
		}
		raw, err := os.ReadFile(filepath.Join(dir, "settings.json"))
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &document); err != nil {
			t.Fatal(err)
		}
		return document.Enabled
	}
	t.Run("apply", func(t *testing.T) {
		home, binary, first, second := pluginFixture(t)
		writeFixture(t, filepath.Join(first, "settings.json"), settings)
		runner := &pluginRunner{}
		var out bytes.Buffer
		if err := pluginEngine(home, binary, first, second, runner, &out, true).ensureClaudePlugins(
			context.Background(),
		); err != nil {
			t.Fatalf("ensureClaudePlugins: %v\n%s", err, out.String())
		}
		want := map[string]any{retiredGitHub: false, retiredDev: false, "other@market": true}
		if got := readEnabled(t, first); !reflect.DeepEqual(got, want) {
			t.Fatalf("enabledPlugins=%v, want %v\n%s", got, want, out.String())
		}
		installed := false
		for _, call := range runner.calls {
			installed = installed || call.argv == "plugin install thinking-harder@professor -y"
		}
		if !installed {
			t.Fatalf("the successor was not installed: %v", runner.calls)
		}
		if line := "disable " + retiredGitHub + ", " + retiredDev + " in " + filepath.Join(first, "settings.json") +
			": retired, thinking-harder@professor replaces it"; !strings.Contains(out.String(), line) {
			t.Fatalf("no %q line:\n%s", line, out.String())
		}
	})
	t.Run("a retired id already false changes nothing", func(t *testing.T) {
		home, binary, first, second := pluginFixture(t)
		off := `{"enabledPlugins":{"` + retiredGitHub + `":false}}`
		writeFixture(t, filepath.Join(first, "settings.json"), off)
		var out bytes.Buffer
		if err := pluginEngine(home, binary, first, second, &pluginRunner{}, &out, true).ensureClaudePlugins(
			context.Background(),
		); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out.String(), "disable old-effort") {
			t.Fatalf("a disabled retired id was edited again:\n%s", out.String())
		}
	})
	t.Run("every id the shipped lists retire ends false, its successor installed", func(t *testing.T) {
		shipped := shippedRetiredPlugins(t).ClaudePlugins
		home, binary, first, second := pluginFixture(t)
		enabled, want := map[string]any{"other@market": true}, map[string]any{"other@market": true}
		var plugins []pfmconfig.ClaudePlugin
		for _, successor := range slices.Sorted(maps.Keys(shipped)) {
			plugins = append(plugins, pfmconfig.ClaudePlugin{ID: successor})
			for _, id := range shipped[successor] {
				enabled[id], want[id] = true, false
			}
		}
		raw, err := json.Marshal(map[string]any{"enabledPlugins": enabled})
		if err != nil {
			t.Fatal(err)
		}
		writeFixture(t, filepath.Join(first, "settings.json"), string(raw))
		runner := &pluginRunner{}
		var out bytes.Buffer
		inst := pluginEngine(home, binary, first, second, runner, &out, true)
		inst.options.retired, inst.options.ClaudePlugins = &retired.Lists{ClaudePlugins: shipped}, plugins
		if err := inst.ensureClaudePlugins(context.Background()); err != nil {
			t.Fatalf("ensureClaudePlugins: %v\n%s", err, out.String())
		}
		if got := readEnabled(t, first); !reflect.DeepEqual(got, want) {
			t.Fatalf("enabledPlugins=%v, want %v\n%s", got, want, out.String())
		}
		for _, plugin := range plugins {
			install := "plugin install " + plugin.ID + "@professor -y"
			if !slices.ContainsFunc(runner.calls, func(call pluginCall) bool { return call.argv == install }) {
				t.Errorf("no %q among %v", install, runner.calls)
			}
		}
	})
}

// TestEnsureClaudePluginsRefusesAListedRetiredName: claude.plugins still
// listing old-compact, a name handoff-compaction retired, is a FAIL
// naming the successor, and the retired copy is never installed or enabled:
// ensuring it would enable what the successor's install disables. Doctor
// reports the same gap.
func TestEnsureClaudePluginsRefusesAListedRetiredName(t *testing.T) {
	const retiredName, successor = "old-compact", "handoff-compaction"
	problem := "plugin " + retiredName + " is retired (now " + successor + ") but " + pfmconfig.KeyClaudePlugins + " lists it"
	home, binary, first, second := pluginFixture(t)
	settings := filepath.Join(first, "settings.json")
	writeFixture(t, settings, `{"enabledPlugins":{"old-compact@old-compact-dev":true}}`)
	runner := &pluginRunner{}
	var out bytes.Buffer
	inst := pluginEngine(home, binary, first, second, runner, &out, true)
	inst.options.ClaudePlugins = []pfmconfig.ClaudePlugin{{ID: retiredName}, {ID: successor}}
	err := inst.ensureClaudePlugins(context.Background())
	wantErr := "claude plugin " + retiredName + "@professor in " + first + ": " + problem + " — run pfm install --yes: it replaces " +
		retiredName + " with " + successor + " in " + pfmconfig.KeyClaudePlugins
	if err == nil || err.Error() != wantErr {
		t.Fatalf("err = %v, want %q\n%s", err, wantErr, out.String())
	}
	var argvs []string
	for _, call := range runner.calls {
		argvs = append(argvs, call.argv)
	}
	if want := []string{
		"plugin marketplace add rezzminator/professor",
		"plugin install " + successor + "@professor -y",
	}; !slices.Equal(
		argvs,
		want,
	) {
		t.Fatalf("plugin commands = %q, want %q (the retired name never ensured)\n%s", argvs, want, out.String())
	}
	var document struct {
		Enabled map[string]any `json:"enabledPlugins"`
	}
	if err := json.Unmarshal([]byte(readFixture(t, settings)), &document); err != nil {
		t.Fatal(err)
	}
	if want := map[string]any{"old-compact@old-compact-dev": false}; !maps.Equal(document.Enabled, want) {
		t.Fatalf("enabledPlugins = %v, want %v\n%s", document.Enabled, want, out.String())
	}
	targets := ClaudePluginTargets(ClaudePluginBuild{Plugins: []pfmconfig.ClaudePlugin{{ID: retiredName}}})
	gaps, err := ClaudePluginGaps(settings, targets, testRetiredPlugins)
	if err != nil {
		t.Fatal(err)
	}
	want := ClaudePluginGap{
		problem,
		ClaudePluginRepair + ": it replaces " + retiredName + " with " + successor + " in " +
			pfmconfig.KeyClaudePlugins,
	}
	if !slices.Contains(gaps, want) || !ClaudePluginGapNames(want.Problem, retiredName) {
		t.Fatalf("gaps = %q, want %q among them", gaps, want)
	}
	shipped := shippedRetiredPlugins(t)
	for _, successor := range slices.Sorted(maps.Keys(shipped.ClaudePlugins)) {
		for _, id := range shipped.ClaudePlugins[successor] {
			name, _, _ := strings.Cut(id, "@")
			if name == successor {
				continue
			}
			t.Run("shipped "+id, func(t *testing.T) {
				home, binary, first, second := pluginFixture(t)
				var out bytes.Buffer
				inst := pluginEngine(home, binary, first, second, &pluginRunner{}, &out, true)
				inst.options.retired = shipped
				inst.options.ClaudePlugins = []pfmconfig.ClaudePlugin{{ID: name}, {ID: successor}}
				err := inst.ensureClaudePlugins(context.Background())
				wantErr := "claude plugin " + name + "@professor in " + first + ": plugin " + name + " is retired (now " +
					successor + ") but " + pfmconfig.KeyClaudePlugins + " lists it — run pfm install --yes: it replaces " + name + " with " +
					successor + " in " + pfmconfig.KeyClaudePlugins
				if err == nil || err.Error() != wantErr {
					t.Fatalf("err = %v, want %q\n%s", err, wantErr, out.String())
				}
			})
		}
	}
}

// TestRetiredSuccessorSparesTheSuccessorsOwnName: a successor whose own name
// is retired under another marketplace (thinking-harder@old-market) is no retired
// name when claude.plugins lists it; a name it retired still is.
func TestRetiredSuccessorSparesTheSuccessorsOwnName(t *testing.T) {
	for name, want := range map[string]string{"thinking-harder": "", "old-effort": "thinking-harder"} {
		target := ClaudePluginTarget{Name: name, ID: ownID(name), Own: true}
		if got := target.retiredSuccessor(testRetiredPlugins); got != want {
			t.Errorf("retiredSuccessor of %s = %q, want %q", name, got, want)
		}
	}
}

// TestClaudePluginGapsNamesTheBuildsID: a plugin of ours is checked under
// its one id, {name}@professor, a copy from another marketplace enabled in
// its place leaving it not enabled; an install-only plugin enabled is a gap; a local copy whose
// content is not the checkout's, or cannot be read, is a gap. A plugin left
// right names nothing.
func TestClaudePluginGapsNamesTheBuildsID(t *testing.T) {
	checkout := writePluginCheckout(t, t.TempDir(), "bar")
	marketplace := t.TempDir()
	mirror := filepath.Join(marketplace, "plugins", "bar")
	if err := mirrorPluginTree(checkout, mirror); err != nil {
		t.Fatal(err)
	}
	stale := t.TempDir()
	writeFixture(t, filepath.Join(stale, "plugins", "bar", ".claude-plugin", "plugin.json"), `{"name":"old"}`)
	dangling := t.TempDir()
	writeFixture(t, filepath.Join(dangling, "plugins", "bar", ".claude-plugin", "plugin.json"), `{"name":"bar"}`)
	if err := os.Symlink(
		filepath.Join(dangling, "gone"),
		filepath.Join(dangling, "plugins", "bar", "link"),
	); err != nil {
		t.Fatal(err)
	}
	_, danglingErr := pluginTreeDigest(filepath.Join(dangling, "plugins", "bar"), pluginCopySkipped)
	if danglingErr == nil {
		t.Fatal("a dangling link digested without an error")
	}
	target := func(market string, installOnly bool) ClaudePluginTarget {
		return ClaudePluginTarget{
			Name: "bar", ID: "bar@professor",
			Source: market, Local: true, Marketplace: market, Checkout: checkout, Own: true, InstallOnly: installOnly,
		}
	}
	for _, test := range []struct {
		name    string
		target  ClaudePluginTarget
		enabled []string
		want    []string
	}{
		{"enabled from its checkout copy", target(marketplace, false), []string{"bar@professor"}, nil},
		{
			"another marketplace's copy enabled instead", target(marketplace, false),
			[]string{"bar@other"},
			[]string{"plugin bar@professor not enabled in {file}"},
		},
		{"install-only and disabled", target(marketplace, true), nil, nil},
		{
			"install-only and enabled", target(marketplace, true),
			[]string{"bar@professor"},
			[]string{"plugin bar enabled (bar@professor) in {file}, but claude.plugins does not list it"},
		},
		{
			"a copy that differs from its checkout", target(stale, false),
			[]string{"bar@professor"},
			[]string{"plugin bar@professor copy " + filepath.Join(stale, "plugins", "bar") + " differs from " + checkout},
		},
		{
			"a copy that cannot be read", target(dangling, false),
			[]string{"bar@professor"},
			[]string{"plugin bar@professor copy " + filepath.Join(dangling, "plugins", "bar") + " cannot be compared with " +
				checkout + ": " + danglingErr.Error()},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "settings.json")
			enabled := map[string]bool{}
			for _, id := range test.enabled {
				enabled[id] = true
			}
			raw, _ := json.Marshal(map[string]any{"enabledPlugins": enabled})
			if err := os.WriteFile(file, raw, 0o600); err != nil {
				t.Fatal(err)
			}
			gaps, err := ClaudePluginGaps(file, []ClaudePluginTarget{test.target}, nil)
			var got []string
			for _, gap := range gaps {
				got = append(got, gap.Problem)
				if gap.Fix != ClaudePluginRepair {
					t.Fatalf("gap %q fix %q, want %q", gap.Problem, gap.Fix, ClaudePluginRepair)
				}
			}
			for index := range test.want {
				test.want[index] = strings.ReplaceAll(test.want[index], "{file}", file)
			}
			if err != nil || !reflect.DeepEqual(got, test.want) {
				t.Fatalf("got %q, %v want %q", got, err, test.want)
			}
		})
	}
}

// TestEnsureClaudePluginsSettlesTheRetiredPluginConfigs: install moves a
// retired plugin's pluginConfigs entry to its successor and deletes every
// retired entry, so Claude Code's plugin finds no duplicate to
// warn on; a successor's own entry is never overwritten, and a dry run writes
// nothing.
func TestEnsureClaudePluginsSettlesTheRetiredPluginConfigs(t *testing.T) {
	const name = "thinking-harder"
	successor := ownID(name)
	retiredGitHub, retiredDev := "old-effort@old-effort", "old-effort@old-effort-dev"
	patterns := `{"options":{"testCommandPatterns":["make test"]}}`
	other := `{"options":{"testCommandPatterns":["go test"]}}`
	for _, test := range []struct {
		name      string
		configs   string
		apply     bool
		wantKeys  map[string]string
		wantLines []string
	}{
		{
			"two retired entries and no successor entry", `"` + retiredGitHub + `":` + patterns + `,"` + retiredDev + `":` + patterns,
			true,
			map[string]string{successor: patterns},
			[]string{
				"; copy the pluginConfigs of " + retiredGitHub + " to " + successor +
					"; drop the pluginConfigs of " + retiredGitHub + ", " + retiredDev + "\n",
			},
		},
		{
			"the first retired entry is carried, a differing one named", `"` + retiredGitHub + `":` + patterns + `,"` +
				retiredDev + `":` + other,
			true,
			map[string]string{successor: patterns},
			[]string{"; drop the pluginConfigs of " + retiredGitHub + ", " + retiredDev + " (differs)\n"},
		},
		{
			"a successor entry is never overwritten", `"` + successor + `":` + other + `,"` + retiredGitHub + `":` + patterns,
			true,
			map[string]string{successor: other},
			[]string{"; drop the pluginConfigs of " + retiredGitHub + " (differs)\n"},
		},
		{"a dry run writes nothing", `"` + retiredGitHub + `":` + patterns, false, nil, []string{
			"; copy the pluginConfigs of " + retiredGitHub + " to " + successor + "; drop the pluginConfigs of " + retiredGitHub + "\n",
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			inst, runner, out, _, first := alphaPluginEngine(t, root)
			writePluginCheckout(t, root, name)
			inst.apply = test.apply
			inst.options.ClaudePlugins = []pfmconfig.ClaudePlugin{{ID: name}}
			simulateClaude(t, runner)
			// Retired ids already disabled: only their pluginConfigs are stale.
			before := `{"enabledPlugins":{"` + retiredGitHub + `":false,"` + retiredDev + `":false},` +
				`"pluginConfigs":{` + test.configs + `}}`
			path := filepath.Join(first, "settings.json")
			writeFixture(t, path, before)
			if err := inst.ensureClaudePlugins(context.Background()); err != nil {
				t.Fatalf("ensureClaudePlugins: %v\n%s", err, out.String())
			}
			for _, line := range test.wantLines {
				if !strings.Contains(out.String(), line) {
					t.Fatalf("missing %q:\n%s", line, out.String())
				}
			}
			after := readFixture(t, path)
			if !test.apply {
				if after != before {
					t.Fatalf("dry run wrote settings: %s", after)
				}
				return
			}
			var got struct {
				Configs map[string]json.RawMessage `json:"pluginConfigs"`
			}
			if err := json.Unmarshal([]byte(after), &got); err != nil {
				t.Fatal(err)
			}
			if len(got.Configs) != len(test.wantKeys) {
				t.Fatalf("pluginConfigs = %s, want only %v", after, test.wantKeys)
			}
			for id, want := range test.wantKeys {
				var gotEntry, wantEntry any
				if err := json.Unmarshal(got.Configs[id], &gotEntry); err != nil {
					t.Fatalf("pluginConfigs[%s] = %s: %v", id, got.Configs[id], err)
				}
				if err := json.Unmarshal([]byte(want), &wantEntry); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(gotEntry, wantEntry) {
					t.Fatalf("pluginConfigs[%s] = %s, want %s", id, got.Configs[id], want)
				}
			}
			out.Reset()
			err := inst.ensureClaudePlugins(context.Background())
			if err != nil || strings.Contains(out.String(), "pluginConfigs") {
				t.Fatalf("second run err=%v:\n%s", err, out.String())
			}
		})
	}
}

// TestClaudePluginGapsNamesAStaleRetiredPluginConfig: doctor reports a
// pluginConfigs entry of a retired copy beside its successor's.
func TestClaudePluginGapsNamesAStaleRetiredPluginConfig(t *testing.T) {
	const name = "thinking-harder"
	target := ClaudePluginTarget{Name: name, ID: ownID(name), Own: true}
	file := filepath.Join(t.TempDir(), "settings.json")
	writeFixture(t, file, `{"enabledPlugins":{"`+target.ID+`":true},"pluginConfigs":{"`+target.ID+`":{"options":{}},`+
		`"old-effort@professor":{"options":{}},"old-effort@old-effort":{"options":{}}}}`)
	gaps, err := ClaudePluginGaps(file, []ClaudePluginTarget{target}, testRetiredPlugins)
	want := ClaudePluginGap{
		"pluginConfigs of old-effort@old-effort and old-effort@professor still in " + file +
			": retired copies of " + target.ID,
		"pfm install copies the first to " + target.ID + " when it has none, then drops them",
	}
	if err != nil || len(gaps) != 1 || gaps[0] != want {
		t.Fatalf("gaps = %q, %v; want [%q]", gaps, err, want)
	}
	writeFixture(t, file, `{"enabledPlugins":{"`+target.ID+`":true},"pluginConfigs":{"`+target.ID+`":{"options":{}}}}`)
	if gaps, err = ClaudePluginGaps(
		file,
		[]ClaudePluginTarget{target},
		testRetiredPlugins,
	); err != nil ||
		len(gaps) != 0 {
		t.Fatalf("a settled settings.json reported %q, %v", gaps, err)
	}
}
