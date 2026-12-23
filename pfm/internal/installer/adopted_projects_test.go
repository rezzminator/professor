package installer

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/professor"
)

const testAdoptedBlock = adoptedProjectsBegin + "\nlist\n" + adoptedProjectsEnd + "\n"

func TestSpliceAdoptedProjectsKeepsEveryByteOutsideTheMarkers(t *testing.T) {
	old := adoptedProjectsBegin + "\nold\n" + adoptedProjectsEnd + "\n"
	for _, test := range []struct{ name, content, block, want, err string }{
		{"new file", "", testAdoptedBlock, testAdoptedBlock, ""},
		{"appended after text", "# mine\n", testAdoptedBlock, "# mine\n\n" + testAdoptedBlock, ""},
		{"replaced in place", "head\n" + old + "tail\n", testAdoptedBlock, "head\n" + testAdoptedBlock + "tail\n", ""},
		{"removed from the middle", "head\n" + old + "tail\n", "", "head\ntail\n", ""},
		{"removed from the end", "# mine\n\n" + old, "", "# mine\n", ""},
		{"removed alone", old, "", "", ""},
		{"nothing to remove", "# mine\n", "", "# mine\n", ""},
		{
			"end before begin", adoptedProjectsEnd + "\n" + adoptedProjectsBegin + "\n", testAdoptedBlock, "",
			"the pfm adopted-projects fence is not one BEGIN line before one END line; preserved",
		},
		{
			"two blocks", old + old, testAdoptedBlock, "",
			"the pfm adopted-projects fence is not one BEGIN line before one END line; preserved",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := spliceAdoptedProjects(test.content, test.block)
			gotErr := ""
			if err != nil {
				gotErr = err.Error()
			}
			if got != test.want || gotErr != test.err {
				t.Fatalf("splice = %q, %q; want %q, %q", got, gotErr, test.want, test.err)
			}
		})
	}
}

// The install round trip: the first run writes the rule, the second finds it
// in sync, an unreadable index keeps it, uninstall takes it back.
func TestWireAdoptedProjectsWritesKeepsAndRemovesTheRule(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(home, "code", "alpha")
	if err := os.MkdirAll(filepath.Join(project, ".professor"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, ".professor", "baseline.json"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	configDir := filepath.Join(home, ".claude")
	rule := filepath.Join(configDir, "rules", "pfm-adopted-projects.md")
	run := func(mode Mode, input AdoptedProjectsInput) string {
		t.Helper()
		var out bytes.Buffer
		installer := &engine{options: Options{
			Mode: mode, Home: home, ConfigDir: configDir, Stdout: &out, AdoptedProjects: input,
		}, apply: true, stamp: "test"}
		if err := installer.wireAdoptedProjects(); err != nil {
			t.Fatalf("wireAdoptedProjects: %v\n%s", err, out.String())
		}
		return out.String()
	}
	input := AdoptedProjectsInput{ChatCwds: []string{filepath.Join(project, "src"), project}}
	wantRule := adoptedProjectsBegin + "\n# Professor-adopted projects on this host\n\n" +
		"- alpha — `" + project + "`\n" + adoptedProjectsEnd + "\n"
	readRule := func() string {
		t.Helper()
		raw, err := os.ReadFile(rule)
		if err != nil {
			t.Fatalf("read %s: %v", rule, err)
		}
		return string(raw)
	}
	steps := []struct {
		name  string
		mode  Mode
		input AdoptedProjectsInput
		out   string
	}{
		{"first install", ModeApply, input, "  change  " + rule + " adopted projects=1 (MISSING)\n"},
		{"second install", ModeApply, input, "  ok      " + rule + " adopted projects=1\n"},
		{
			"unreadable index", ModeApply,
			AdoptedProjectsInput{IndexErr: errors.New("database locked")},
			"  warn    adopted projects rule kept as it is: chat index unreadable: database locked\n",
		},
	}
	for _, step := range steps {
		if got := run(step.mode, step.input); got != step.out {
			t.Fatalf("%s printed %q, want %q", step.name, got, step.out)
		}
		if got := readRule(); got != wantRule {
			t.Fatalf("%s left %s =\n%s\nwant\n%s", step.name, rule, got, wantRule)
		}
	}
	if got, want := run(
		ModeUninstall,
		AdoptedProjectsInput{},
	), "  change  "+rule+" adopted projects=0 (ORPHAN)\n"; got != want {
		t.Fatalf("uninstall printed %q, want %q", got, want)
	}
	if _, err := os.Stat(rule); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("after uninstall stat %s = %v, want not exist", rule, err)
	}
	if !strings.HasPrefix(rule, configDir) {
		t.Fatalf("rule %s outside %s", rule, configDir)
	}
}

// A look that could not inspect a candidate still writes what it found, and
// keeps each listed project it could not disprove: one still adopted, one whose
// marker cannot be read (its root holding a backtick, so quoted); one whose
// marker is gone leaves.
func TestPlanAdoptedProjectsKeepsWhatAPartialLookCannotDisprove(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	kept, unread, gone := filepath.Join(home, "kept"), filepath.Join(home, "un`read"), filepath.Join(home, "gone")
	for _, dir := range []string{filepath.Join(kept, ".professor"), filepath.Join(unread, ".professor"), gone} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(kept, ".professor", "baseline.json"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	loop := filepath.Join(unread, ".professor", "baseline.json")
	if err := os.Symlink(loop, loop); err != nil {
		t.Fatal(err)
	}
	listed := []professor.Adopted{
		{Name: "gone", Root: gone},
		{Name: "kept", Root: kept},
		{Name: "un`read", Root: unread},
	}
	configDir := filepath.Join(home, ".claude")
	rule := AdoptedProjectsRulePath(configDir)
	if err := os.MkdirAll(filepath.Dir(rule), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(rule, []byte("# mine\n\n"+renderAdoptedProjects(listed)), 0o644); err != nil {
		t.Fatal(err)
	}
	plan, err := PlanAdoptedProjects(home, configDir, AdoptedProjectsInput{ChatCwds: []string{unread}})
	if err != nil {
		t.Fatal(err)
	}
	wantNext := "# mine\n\n" + adoptedProjectsBegin + "\n# Professor-adopted projects on this host\n\n" +
		"- kept — `" + kept + "`\n- \"un`read\" — \"" + unread + "\"\n" + adoptedProjectsEnd + "\n"
	if plan.Partial == nil || plan.State != "STALE" || plan.Next != wantNext {
		t.Fatalf("plan partial=%v state=%q next=\n%s\nwant a partial STALE plan with next=\n%s",
			plan.Partial, plan.State, plan.Next, wantNext)
	}
}

// A name that would end the line or open a code span is quoted like such a root.
func TestRenderAdoptedProjectsQuotesASpecialName(t *testing.T) {
	want := adoptedProjectsBegin + "\n# Professor-adopted projects on this host\n\n" +
		"- \"a`b\" — \"/srv/a\"\n" + adoptedProjectsEnd + "\n"
	if got := renderAdoptedProjects([]professor.Adopted{{Name: "a`b", Root: "/srv/a"}}); got != want {
		t.Fatalf("block =\n%q\nwant\n%q", got, want)
	}
}
