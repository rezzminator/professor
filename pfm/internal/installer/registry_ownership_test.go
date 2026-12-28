package installer

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/enginesync"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// ownershipRetired is the retired-name set the ownership tests scan with: the
// installer cannot import the update package that derives the real one.
var ownershipRetired = RetiredRegistryNames{
	Agents:   map[string]bool{"rndier": true},
	Commands: map[string]bool{"wave": true, "qa/live": true},
	Skills:   map[string]bool{"wave-builder": true},
}

type ownershipHome struct {
	home, store, clone string
	plugins            []pfmconfig.ClaudePlugin
}

func newOwnershipHome(t *testing.T) ownershipHome {
	t.Helper()
	home := t.TempDir()
	return ownershipHome{home: home, store: ClaudeStore(home), clone: filepath.Join(home, ".professor")}
}

func (h ownershipHome) input(t *testing.T) RegistryScan {
	t.Helper()
	plan, err := PlanRegistryLinks(h.home, h.store, h.clone, "", h.plugins)
	if err != nil {
		t.Fatalf("plan registry links: %v", err)
	}
	return RegistryScan{
		Home: h.home, Store: h.store, Roots: []string{h.clone}, Plan: plan, Retired: ownershipRetired,
	}
}

// classes renders findings as "CLASS path-below-home", sorted.
func (h ownershipHome) classes(result RegistryOwnership) []string {
	rows := make([]string, 0, len(result.Findings))
	for _, finding := range result.Findings {
		relative, err := filepath.Rel(h.home, finding.Path)
		if err != nil {
			relative = finding.Path
		}
		rows = append(rows, finding.Class+" "+relative)
	}
	sort.Strings(rows)
	return rows
}

// A source-fetched skill a plugin of its name installed and enabled in the
// store withholds is planned into ~/.agents/skills alone; a listed plugin not
// installed withholds nothing; a template skill is never withheld.
func TestPlanTemplateSkillsIncludesBothRegistries(t *testing.T) {
	t.Parallel()
	for _, config := range []string{".claude", "custom-store"} {
		t.Run(config, func(t *testing.T) {
			t.Parallel()
			h := newOwnershipHome(t)
			h.store = filepath.Join(h.home, config)
			h.plugins = []pfmconfig.ClaudePlugin{{ID: "hearth@fixture-market"}, {ID: "kiln"}, {ID: "tpl"}}
			writeClaudePluginState(t, h.store, "hearth@fixture-market", true)
			skills := filepath.Join(h.clone, "templates", "global", "skills")
			writeFixture(t, filepath.Join(skills, "tpl", "SKILL.md"), "template")
			writeFixture(t, filepath.Join(skills, "nomd", "notes.md"), "not a skill")
			writeFixture(t, filepath.Join(skills, "sources.json"), skillRegistryJSON(map[string]string{
				"hearth": "file:///fixture/hearth", "kiln": "file:///fixture/kiln",
			}))
			plan := h.input(t).Plan
			for registry, wants := range map[string]map[string]bool{
				filepath.Join(h.store, "skills"): {
					"tpl": true, "nomd": false, "sources.json": false, "hearth": false, "kiln": true,
				},
				filepath.Join(h.home, ".agents", "skills"): {
					"tpl": true, "nomd": false, "sources.json": false, "hearth": true, "kiln": true,
				},
			} {
				for name, want := range wants {
					path := filepath.Join(registry, name)
					if got := plan.Links[path]; got != want {
						t.Errorf("plan.Links[%s] = %t, want %t", path, got, want)
					}
				}
			}
		})
	}
}

func TestInspectRegistryOwnershipClasses(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name  string
		setup func(t *testing.T, h ownershipHome)
		want  []string
		// failAt is the path a scan error must name, in the scan and in install's retirement.
		failAt func(h ownershipHome) string
		// entry marks a failAt one entry costs: install names it and retires the rest.
		entry bool
	}{
		{
			name: "a dead owned link is DEAD in every registry, nested commands included",
			setup: func(t *testing.T, h ownershipHome) {
				managed := managedRootForHome(h.home)
				gone := filepath.Join(managed, "legacy", "group", "ls.command.md")
				symlinkFixture(t, gone, filepath.Join(h.store, "commands", "legacy", "group", "old"))
				symlinkFixture(t, filepath.Join(managedRootForHome(h.home), "skills", "deep-rr"), filepath.Join(h.store, "skills", "old"))
				symlinkFixture(t, gone, filepath.Join(h.home, ".agents", "skills", "old"))
			},
			want: []string{
				"DEAD .agents/skills/old", "DEAD .claude/commands/legacy/group/old", "DEAD .claude/skills/old",
			},
		},
		{
			name:   "an unreadable store is an error, never a shorter list",
			setup:  func(t *testing.T, h ownershipHome) { writeFixture(t, h.store, "not a directory") },
			failAt: func(h ownershipHome) string { return filepath.Join(h.store, "agents") },
		},
		{
			name: "a registry that is a file is an error",
			setup: func(t *testing.T, h ownershipHome) {
				writeFixture(t, filepath.Join(h.store, "commands"), "not a directory")
			},
			failAt: func(h ownershipHome) string { return filepath.Join(h.store, "commands") },
		},
		{
			name: "a target that cannot be inspected is an error",
			setup: func(t *testing.T, h ownershipHome) {
				target := filepath.Join(managedRootForHome(h.home), "skills", "deep-rr")
				writeFixture(t, filepath.Dir(target), "not a directory")
				symlinkFixture(t, target, filepath.Join(h.store, "commands", "old"))
			},
			failAt: func(h ownershipHome) string { return filepath.Join(managedRootForHome(h.home), "skills", "deep-rr") },
			entry:  true,
		},
		{
			name: "an existing unplanned command is an orphan, a planned one is not",
			setup: func(t *testing.T, h ownershipHome) {
				commands := filepath.Join(h.clone, "templates", "global", "commands")
				writeFixture(t, filepath.Join(commands, "plan.md"), "planned")
				writeFixture(t, filepath.Join(commands, "flights", "x.md"), "planned dir")
				symlinkFixture(t, filepath.Join(commands, "plan.md"), filepath.Join(h.store, "commands", "plan.md"))
				symlinkFixture(t, filepath.Join(commands, "flights"), filepath.Join(h.store, "commands", "flights"))
				symlinkFixture(t, filepath.Join(commands, "plan.md"), filepath.Join(h.store, "commands", "other.md"))
			},
			want: []string{"ORPHAN .claude/commands/other.md"},
		},
		{
			name: "an agent is planned by its target's directory, not its name",
			setup: func(t *testing.T, h ownershipHome) {
				global := filepath.Join(h.clone, "templates", "global", "agents")
				generated := filepath.Join(h.clone, "templates", "generated", "agents")
				writeFixture(t, filepath.Join(global, "a.md"), "a")
				writeFixture(t, filepath.Join(generated, "b.md"), "b")
				writeFixture(t, filepath.Join(global, "sub", "c.md"), "shared file")
				symlinkFixture(t, filepath.Join(global, "a.md"), filepath.Join(h.store, "agents", "a.md"))
				symlinkFixture(t, filepath.Join(global, "a.md"), filepath.Join(h.store, "agents", "alias.md"))
				symlinkFixture(t, filepath.Join(generated, "b.md"), filepath.Join(h.store, "agents", "b.md"))
				symlinkFixture(t, filepath.Join(global, "sub", "c.md"), filepath.Join(h.store, "agents", "c.md"))
				symlinkFixture(t, filepath.Join(global, "gone.md"), filepath.Join(h.store, "agents", "d.md"))
			},
			want: []string{"DEAD .claude/agents/d.md", "ORPHAN .claude/agents/c.md"},
		},
		{
			name: "skills: template, fetched and embedded links are planned, the rest is orphaned",
			setup: func(t *testing.T, h ownershipHome) {
				skills := filepath.Join(h.clone, "templates", "global", "skills")
				managed := managedRootForHome(h.home)
				writeFixture(t, filepath.Join(skills, "tpl", "SKILL.md"), "tpl")
				writeFixture(t, filepath.Join(skills, "nomd", "notes.md"), "no SKILL.md: never linked")
				writeFixture(t, filepath.Join(skills, "sources.json"),
					`{"source_fetched":{"fetched":{"repo":"acme/fetched"}}}`)
				writeFixture(t, filepath.Join(managed, "skills", "fetched", "SKILL.md"), "fetched")
				writeFixture(t, filepath.Join(managed, "skills", "stale", "SKILL.md"), "no longer registered")
				symlinkFixture(t, filepath.Join(skills, "tpl"), filepath.Join(h.store, "skills", "tpl"))
				symlinkFixture(t, filepath.Join(skills, "tpl"), filepath.Join(h.home, ".agents", "skills", "tpl"))
				symlinkFixture(t, filepath.Join(skills, "nomd"), filepath.Join(h.store, "skills", "nomd"))
				symlinkFixture(t, filepath.Join(managed, "skills", "fetched"), filepath.Join(h.store, "skills", "fetched"))
				symlinkFixture(
					t, filepath.Join(managed, "skills", "fetched"), filepath.Join(h.home, ".agents", "skills", "fetched"),
				)
				symlinkFixture(
					t, filepath.Join(managed, "skills", "stale"), filepath.Join(h.home, ".agents", "skills", "stale"),
				)
			},
			want: []string{"ORPHAN .agents/skills/stale", "ORPHAN .claude/skills/nomd"},
		},
		{
			name: "a regular skill directory is judged by its SKILL.md link",
			setup: func(t *testing.T, h ownershipHome) {
				old := filepath.Join(h.clone, "templates", "global", "skills", "old", "SKILL.md")
				writeFixture(t, old, "old")
				symlinkFixture(t, old, filepath.Join(h.store, "skills", "old", "SKILL.md"))
			},
			want: []string{"ORPHAN .claude/skills/old/SKILL.md"},
		},
		{
			name: "unmarked entries named for a retired name are RETIRED, once, never descended",
			setup: func(t *testing.T, h ownershipHome) {
				writeFixture(t, filepath.Join(h.store, "skills", "wave-builder", "SKILL.md"), "mine")
				writeFixture(t, filepath.Join(h.store, "skills", "ghostwriter", "SKILL.md"), "mine")
				writeFixture(t, filepath.Join(h.store, "agents", "rndier.md"), "mine")
				writeFixture(t, filepath.Join(h.store, "commands", "wave", "x.md"), "mine")
				symlinkFixture(t, filepath.Join(h.clone, "gone"), filepath.Join(h.store, "commands", "wave", "dead.md"))
				writeFixture(t, filepath.Join(h.store, "commands", "qa", "live.md"), "mine")
				writeFixture(t, filepath.Join(h.store, "commands", "qa", "keep.md"), "mine")
			},
			want: []string{
				"RETIRED .claude/agents/rndier.md",
				"RETIRED .claude/commands/qa/live.md",
				"RETIRED .claude/commands/wave",
				"RETIRED .claude/skills/wave-builder",
			},
		},
		{
			name: "a retired name that is a link is the user's",
			setup: func(t *testing.T, h ownershipHome) {
				symlinkFixture(t, filepath.Join(h.home, "foreign", "wave-builder"), filepath.Join(h.store, "skills", "wave-builder"))
			},
		},
		{
			name: "dot entries are skipped",
			setup: func(t *testing.T, h ownershipHome) {
				symlinkFixture(t, filepath.Join(h.clone, "gone"), filepath.Join(h.store, "skills", ".trash", "dead"))
				symlinkFixture(t, filepath.Join(h.clone, "gone"), filepath.Join(h.store, "commands", ".hidden"))
				symlinkFixture(t, filepath.Join(h.clone, "gone"), filepath.Join(h.store, "agents", ".x.md"))
			},
		},
		{
			name: "links outside the owned roots and plain files are never listed",
			setup: func(t *testing.T, h ownershipHome) {
				writeFixture(t, filepath.Join(h.home, "foreign", "f.md"), "foreign")
				symlinkFixture(t, filepath.Join(h.home, "foreign", "f.md"), filepath.Join(h.store, "agents", "f.md"))
				symlinkFixture(t, filepath.Join(h.home, "foreign", "g.md"), filepath.Join(h.store, "commands", "g.md"))
				symlinkFixture(t, h.clone+"-foreign", filepath.Join(h.store, "skills", "sibling"))
				writeFixture(t, filepath.Join(h.store, "commands", "h.md"), "mine")
				writeFixture(t, filepath.Join(h.clone, "RND", "mine.md"), "mine")
				symlinkFixture(t, filepath.Join(h.clone, "RND", "mine.md"), filepath.Join(h.store, "commands", "rnd.md"))
				symlinkFixture(t, filepath.Join(h.clone, "RND", "missing.md"), filepath.Join(h.store, "commands", "rnd-missing.md"))
			},
		},
		{
			name: "a registry root that is a dead link is DEAD, a live one is not an orphan",
			setup: func(t *testing.T, h ownershipHome) {
				symlinkFixture(t, filepath.Join(managedRootForHome(h.home), "retired-skills"), filepath.Join(h.home, ".agents", "skills"))
				writeFixture(t, filepath.Join(h.clone, "kept-commands", "x.md"), "x")
				symlinkFixture(t, filepath.Join(h.clone, "kept-commands"), filepath.Join(h.store, "commands"))
			},
			want: []string{"DEAD .agents/skills"},
		},
		{
			name: "a relative target is resolved against the link's directory",
			setup: func(t *testing.T, h ownershipHome) {
				writeFixture(t, filepath.Join(h.clone, "templates", "global", "commands", "rel.md"), "rel")
				symlinkFixture(
					t, "../../.professor/templates/global/commands/rel.md", filepath.Join(h.store, "commands", "rel.md"),
				)
				symlinkFixture(
					t, "../../.professor/templates/global/commands/dead.md", filepath.Join(h.store, "commands", "dead.md"),
				)
			},
			want: []string{"DEAD .claude/commands/dead.md"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			h := newOwnershipHome(t)
			test.setup(t, h)
			result, err := InspectRegistryOwnership(h.input(t))
			if test.failAt != nil {
				path := test.failAt(h)
				if err == nil || !strings.Contains(err.Error(), path) {
					t.Fatalf("error=%v, want an error naming %s", err, path)
				}
				var output bytes.Buffer
				installer := &engine{options: Options{Home: h.home, ConfigDir: h.store, Stdout: &output}}
				stepErr := installer.retireDeadRegistryLinks()
				if !test.entry {
					if stepErr == nil || !strings.Contains(stepErr.Error(), path) {
						t.Fatalf("install retirement error=%v, want an error naming %s", stepErr, path)
					}
					return
				}
				want := "  skip    registry-ownership entry left alone: " + err.Error() + "\n"
				if stepErr != nil || output.String() != want {
					t.Fatalf("install error=%v transcript=%q, want nil, %q", stepErr, output.String(), want)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got := h.classes(result)
			want := append([]string(nil), test.want...)
			sort.Strings(want)
			if len(got) == 0 && len(want) == 0 {
				return
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("findings=%q, want %q", got, want)
			}
		})
	}
}

// TestInspectRegistryOwnershipCounts: entries and registries the clean line prints.
func TestInspectRegistryOwnershipCounts(t *testing.T) {
	t.Parallel()
	h := newOwnershipHome(t)
	agents := filepath.Join(h.clone, "templates", "global", "agents", "a.md")
	writeFixture(t, agents, "a")
	symlinkFixture(t, agents, filepath.Join(h.store, "agents", "a.md"))
	writeFixture(t, filepath.Join(h.store, "commands", "mine.md"), "mine")
	writeFixture(t, filepath.Join(h.store, "skills", ".trash", "x"), "hidden")
	result, err := InspectRegistryOwnership(h.input(t))
	if err != nil {
		t.Fatal(err)
	}
	if result.Entries != 2 || result.Registries != 3 || len(result.Findings) != 0 {
		t.Fatalf("entries=%d registries=%d findings=%+v, want 2 entries in 3 registries, none listed",
			result.Entries, result.Registries, result.Findings)
	}
}

// ownershipRowsFixture is spec row 33's Given.
func ownershipRowsFixture(t *testing.T) ownershipHome {
	t.Helper()
	h := newOwnershipHome(t)
	oldSkill := filepath.Join(h.clone, "templates", "global", "skills", "old-skill")
	if err := os.MkdirAll(oldSkill, 0o755); err != nil {
		t.Fatal(err)
	}
	symlinkFixture(t, oldSkill, filepath.Join(h.store, "skills", "old-skill"))
	symlinkFixture(
		t,
		filepath.Join(
			h.clone,
			"templates",
			"global",
			"commands",
			"gone.md",
		),
		filepath.Join(h.store, "commands", "gone.md"),
	)
	writeFixture(t, filepath.Join(h.store, "skills", "wave-builder", "SKILL.md"), "wave-builder body")
	writeFixture(t, filepath.Join(h.store, "skills", "ghostwriter", "SKILL.md"), "ghostwriter body")
	writeFixture(t, filepath.Join(h.store, "skills", ".trash", "old", "SKILL.md"), "trash body")
	return h
}

func registryRows(output string) []string {
	var rows []string
	for _, line := range strings.Split(output, "\n") {
		if strings.HasPrefix(line, "doctor: registry") {
			rows = append(rows, line)
		}
	}
	return rows
}

func reportRegistries(h ownershipHome) (rows []string, warnings, failures int) {
	var output bytes.Buffer
	warnings, failures = ReportGlobalRegistries(
		&output, h.home, true,
		&paths.MapEnv{Values: map[string]string{enginesync.EnvBin: testjail.EngineSyncBin()}},
		nil, nil, ownershipRetired, nil, nil, nil,
	)
	return registryRows(output.String()), warnings, failures
}

func TestRegistryOwnershipDoctorRows(t *testing.T) {
	t.Parallel()
	t.Run("row 33 fixture lists one row per class", func(t *testing.T) {
		t.Parallel()
		h := ownershipRowsFixture(t)
		rows, warnings, failures := reportRegistries(h)
		want := []string{
			"doctor: registry WARN DEAD " + filepath.Join(h.store, "commands", "gone.md") + " -> " +
				filepath.Join(h.clone, "templates", "global", "commands", "gone.md") +
				" — target gone; run pfm install --yes",
			"doctor: registry FAIL ORPHAN " + filepath.Join(h.store, "skills", "old-skill") + " -> " +
				filepath.Join(h.clone, "templates", "global", "skills", "old-skill") +
				" — Professor no longer ships it; run pfm install --yes",
			"doctor: registry WARN RETIRED " + filepath.Join(h.store, "skills", "wave-builder") +
				` — unmarked; Professor retired "wave-builder"; left in place`,
		}
		if !reflect.DeepEqual(rows, want) {
			t.Fatalf("rows:\n%s\nwant:\n%s", strings.Join(rows, "\n"), strings.Join(want, "\n"))
		}
		if warnings != 2 || failures != 1 {
			t.Fatalf(
				"warnings=%d failures=%d, want 2 and 1 (ORPHAN fails; DEAD and RETIRED warn)",
				warnings,
				failures,
			)
		}
	})
	t.Run("only planned links print the ok line with counts", func(t *testing.T) {
		t.Parallel()
		h := newOwnershipHome(t)
		agent := filepath.Join(h.clone, "templates", "global", "agents", "a.md")
		command := filepath.Join(h.clone, "templates", "global", "commands", "c.md")
		skill := filepath.Join(h.clone, "templates", "global", "skills", "s")
		writeFixture(t, agent, "a")
		writeFixture(t, command, "c")
		writeFixture(t, filepath.Join(skill, "SKILL.md"), "s")
		symlinkFixture(t, agent, filepath.Join(h.store, "agents", "a.md"))
		symlinkFixture(t, command, filepath.Join(h.store, "commands", "c.md"))
		symlinkFixture(t, skill, filepath.Join(h.store, "skills", "s"))
		rows, warnings, failures := reportRegistries(h)
		want := []string{"doctor: registry-ownership ok (3 entries in 3 registries)"}
		if !reflect.DeepEqual(rows, want) || warnings != 0 || failures != 0 {
			t.Fatalf("rows=%q warnings=%d failures=%d, want %q and none", rows, warnings, failures, want)
		}
	})
	t.Run("a walk error prints the failure line and no ok line", func(t *testing.T) {
		t.Parallel()
		h := newOwnershipHome(t)
		writeFixture(t, filepath.Join(h.store, "agents"), "not a directory")
		rows, _, failures := reportRegistries(h)
		if failures != 1 || len(rows) != 1 ||
			!strings.HasPrefix(rows[0], "doctor: registry-ownership FAIL check failed: ") ||
			!strings.Contains(rows[0], filepath.Join(h.store, "agents")) {
			t.Fatalf("failures=%d rows=%q", failures, rows)
		}
	})
}

func TestRetireRegistryOwnership(t *testing.T) {
	t.Parallel()
	for _, apply := range []bool{false, true} {
		t.Run(fmt.Sprintf("apply=%t", apply), func(t *testing.T) {
			t.Parallel()
			h := ownershipRowsFixture(t)
			mine := map[string]string{}
			for _, path := range []string{
				filepath.Join(h.store, "skills", "wave-builder", "SKILL.md"),
				filepath.Join(h.store, "skills", "ghostwriter", "SKILL.md"),
				filepath.Join(h.store, "skills", ".trash", "old", "SKILL.md"),
			} {
				mine[path] = readFixture(t, path)
			}
			var output bytes.Buffer
			installer := &engine{
				options:     Options{Home: h.home, ConfigDir: h.store, Stdout: &output},
				managedRoot: managedRootForHome(h.home),
				apply:       apply,
			}
			if err := installer.retireDeadRegistryLinks(); err != nil {
				t.Fatal(err)
			}
			retired := strings.Split(strings.TrimSuffix(output.String(), "\n"), "\n")
			sort.Strings(retired)
			want := []string{
				"  change  retire " + filepath.Join(h.store, "commands", "gone.md") + " (dead pfm link -> " +
					filepath.Join(h.clone, "templates", "global", "commands", "gone.md") + ")",
				"  change  retire " + filepath.Join(h.store, "skills", "old-skill") + " (orphan pfm link -> " +
					filepath.Join(h.clone, "templates", "global", "skills", "old-skill") + ")",
			}
			sort.Strings(want)
			if !reflect.DeepEqual(retired, want) {
				t.Fatalf("transcript:\n%s\nwant:\n%s", strings.Join(retired, "\n"), strings.Join(want, "\n"))
			}
			for path, content := range mine {
				if readFixture(t, path) != content {
					t.Errorf("%s changed", path)
				}
			}
			if !apply {
				return
			}
			rows, warnings, failures := reportRegistries(h)
			wantRow := "doctor: registry WARN RETIRED " + filepath.Join(h.store, "skills", "wave-builder") +
				` — unmarked; Professor retired "wave-builder"; left in place`
			if !reflect.DeepEqual(rows, []string{wantRow}) || warnings != 1 || failures != 0 {
				t.Fatalf(
					"after install: rows=%q warnings=%d failures=%d, want %q alone",
					rows,
					warnings,
					failures,
					wantRow,
				)
			}
		})
	}
}

func rulesRows(output string) []string {
	var rows []string
	for _, line := range strings.Split(output, "\n") {
		if strings.HasPrefix(line, "doctor: rules") {
			rows = append(rows, line)
		}
	}
	return rows
}

// TestRulesDoctorRows: doctor names a rule whose store link is missing, a
// conflict, and prints the healthy summary row once every rule is linked.
func TestRulesDoctorRows(t *testing.T) {
	t.Parallel()
	report := func(h ownershipHome) (rows []string, warnings, failures int) {
		var output bytes.Buffer
		warnings, failures = ReportGlobalRegistries(
			&output, h.home, true,
			&paths.MapEnv{Values: map[string]string{enginesync.EnvBin: testjail.EngineSyncBin()}},
			nil, nil, ownershipRetired, nil, nil, nil,
		)
		return rulesRows(output.String()), warnings, failures
	}
	h := newOwnershipHome(t)
	source := filepath.Join(h.clone, "templates", "global", "rules")
	writeFixture(t, filepath.Join(source, "a.md"), "a")
	writeFixture(t, filepath.Join(source, "b.md"), "b")
	symlinkFixture(t, filepath.Join(source, "a.md"), filepath.Join(h.store, "rules", "a.md"))

	rows, warnings, failures := report(h)
	missing := filepath.Join(h.store, "rules", "b.md")
	if len(rows) != 1 || warnings != 1 || failures != 0 ||
		!strings.HasPrefix(rows[0], "doctor: rules WARN "+missing+" state=missing") ||
		!strings.HasSuffix(rows[0], "run pfm install --yes") {
		t.Fatalf("rows=%q warnings=%d failures=%d, want one missing row for %s", rows, warnings, failures, missing)
	}

	symlinkFixture(t, filepath.Join(source, "b.md"), missing)
	rows, warnings, failures = report(h)
	if !reflect.DeepEqual(rows, []string{"doctor: rules ok (2 linked)"}) || warnings != 0 || failures != 0 {
		t.Fatalf("rows=%q warnings=%d failures=%d, want the healthy row", rows, warnings, failures)
	}

	// The flights plugin's own rule links, into its cached copy (one dangling) and into the clone's
	// checkout of it: no rules row, no registry finding, no warning.
	cached := filepath.Join(h.home, ".claude", "plugins", "cache", "professor", "flights", "2.1.0", "rules")
	writeFixture(t, filepath.Join(cached, "testing.md"), "testing")
	checkout := filepath.Join(h.clone, "plugins", "flights", "plugins", "flights", "rules")
	writeFixture(t, filepath.Join(checkout, "life-cycle.md"), "life cycle")
	for name, target := range map[string]string{
		"flights-testing.md":    filepath.Join(cached, "testing.md"),
		"flights-coding.md":     filepath.Join(cached, "coding.md"),
		"flights-life-cycle.md": filepath.Join(checkout, "life-cycle.md"),
	} {
		symlinkFixture(t, target, filepath.Join(h.store, "rules", name))
	}
	var output bytes.Buffer
	warnings, failures = ReportGlobalRegistries(
		&output, h.home, true,
		&paths.MapEnv{Values: map[string]string{enginesync.EnvBin: testjail.EngineSyncBin()}},
		nil, nil, ownershipRetired, nil, nil, nil,
	)
	rows, registry := rulesRows(output.String()), registryRows(output.String())
	if !reflect.DeepEqual(rows, []string{"doctor: rules ok (2 linked)"}) ||
		!reflect.DeepEqual(registry, []string{"doctor: registry-ownership ok (5 entries in 1 registries)"}) ||
		warnings != 0 || failures != 0 {
		t.Fatalf("with flights rule links: rows=%q registry=%q warnings=%d failures=%d, want the healthy rows",
			rows, registry, warnings, failures)
	}

	// An operator's own file under a shipped name: a warning whose fix is not a
	// bare rerun, since install preserves it.
	writeFixture(t, filepath.Join(source, "c.md"), "c")
	conflict := filepath.Join(h.store, "rules", "c.md")
	writeFixture(t, conflict, "my own rule")
	rows, warnings, failures = report(h)
	if len(rows) != 1 || warnings != 1 || failures != 0 ||
		!strings.HasPrefix(rows[0], "doctor: rules WARN "+conflict+" state=conflict") ||
		!strings.HasSuffix(rows[0], "pfm install preserves it; move it aside, then run pfm install --yes") {
		t.Fatalf("rows=%q warnings=%d failures=%d, want one conflict row for %s", rows, warnings, failures, conflict)
	}

	// The scripts registry has its own rows.
	script := filepath.Join(h.clone, "templates", "global", "scripts", "worktree.sh")
	writeFixture(t, script, "#!/bin/sh\n")
	linked := filepath.Join(h.store, "scripts", "worktree.sh")
	scriptRows := func() string {
		var output bytes.Buffer
		for _, files := range globalFileRegistries[1:] {
			files.report(&output, h.home)
		}
		return output.String()
	}
	if got, want := scriptRows(), "doctor: scripts WARN "+linked+" state=missing"; !strings.HasPrefix(got, want) {
		t.Fatalf("rows=%q, want them to start %q", got, want)
	}
	symlinkFixture(t, script, linked)
	if got := scriptRows(); got != "doctor: scripts ok (1 linked)\n" {
		t.Fatalf("rows=%q, want the healthy scripts row", got)
	}

	// A file where the rules directory belongs: a read failure that is not "absent"
	// (the registry plan fails on it too, so failures counts both rows).
	if err := os.RemoveAll(source); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, source, "not a directory")
	rows, _, failures = report(h)
	if failures == 0 || len(rows) != 1 || !strings.HasPrefix(rows[0], "doctor: rules FAIL state=CHECK-FAILED") {
		t.Fatalf("an unreadable source must be a failing row: rows=%q failures=%d", rows, failures)
	}
}
