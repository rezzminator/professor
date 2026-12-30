package themesync

import (
	"os"
	"slices"
	"testing"
)

// fixtureOmp is a user's omp config: one theme slot set, one unset, and keys
// and comments that are none of the sync's business.
const fixtureOmp = `# my omp
modelRoles:
  default: anthropic/x # the big one
theme:
  # at night
  dark: titanium
tui:
  colorfulMarkdown: false
`

func TestOmpFollowsTheTheme(t *testing.T) {
	h := newHarness(t)
	h.withOmp(fixtureOmp)
	report := h.on()
	wantVerdict(t, report, surfaceOmp, VerdictInSync, "")
	if got := row(t, report, surfaceOmp); got.Generation != 1 || got.Path != h.path(ompThemeRel) {
		t.Errorf("omp row = %+v, want generation 1 at %s", got, h.path(ompThemeRel))
	}
	want := `# my omp
modelRoles:
  default: anthropic/x # the big one
theme:
  # at night
  dark: professor
  light: professor
tui:
  colorfulMarkdown: false
`
	if got := h.read(ompConfigRel); got != want {
		t.Errorf("config.yml after on:\n%s\nwant:\n%s", got, want)
	}
	render := string(try(ompThemeRender(*h.state().Applied, Dark, 1))(t))
	if h.read(ompThemeRel) != render {
		t.Error("professor.json is not the render of the applied theme")
	}

	// A second apply, forced, writes nothing and runs omp for nothing.
	theme, settings := h.stat(ompThemeRel), h.stat(ompConfigRel)
	h.ompAnswers(ompRefuses)
	wantVerdict(t, h.sync(true), surfaceOmp, VerdictInSync, "")
	if runs := h.ompRuns(); len(runs) != 0 || !os.SameFile(theme, h.stat(ompThemeRel)) ||
		!os.SameFile(settings, h.stat(ompConfigRel)) {
		t.Errorf("a second apply ran omp config %q or rewrote a file", runs)
	}

	// A changed theme rewrites the one file: the slots already name it.
	h.write(settingsRel, `{"theme":"light"}`)
	wantVerdict(t, h.status(), surfaceOmp, VerdictDrift,
		"theme file at generation 1 differs from the render at generation 2")
	if got := row(t, h.sync(false), surfaceOmp); got.Verdict != VerdictInSync || got.Generation != 2 {
		t.Errorf("omp row after a flip = %+v, want IN-SYNC at generation 2", got)
	}
	if h.state().LastFlip.Omp == nil || len(h.ompRuns()) != 0 {
		t.Errorf("lastFlip = %+v, omp config runs %q, want omp measured and no run", h.state().LastFlip, h.ompRuns())
	}
}

// A theme the user picks in omp, a deleted theme file: drift, healed by the
// next sync as on every other surface, what the home first held kept.
func TestOmpHandChangeIsDriftAndHealed(t *testing.T) {
	h := newHarness(t)
	h.withOmp(fixtureOmp)
	h.on()
	for _, tc := range []struct {
		name, detail string
		change       func()
	}{
		{"another dark theme", `{tmp}/.omp/agent/config.yml: theme.dark = "dark-nord", want "professor"`, func() {
			h.write(ompConfigRel, "theme:\n  dark: dark-nord\n  light: professor\n")
		}},
		{"a slot unset", `{tmp}/.omp/agent/config.yml: theme.light is unset, want "professor"`, func() {
			h.write(ompConfigRel, "theme:\n  dark: professor\n")
		}},
		{"the theme file edited", "theme file at generation 0 differs from the render at generation 1", func() {
			h.write(ompThemeRel, "{}")
		}},
		{"the theme file gone", "no theme file at {tmp}/.omp/agent/themes/professor.json", func() {
			h.must(os.Remove(h.path(ompThemeRel)))
		}},
	} {
		tc.change()
		wantVerdict(t, h.status(), surfaceOmp, VerdictDrift, tc.detail)
		wantVerdict(t, h.sync(false), surfaceOmp, VerdictInSync, "")
	}
	if got := h.state().Omp[h.path(".omp/agent")].Slots; len(got) != 1 || got["theme.dark"] != "titanium" {
		t.Errorf("the kept slots = %v, want the first ones, theme.dark titanium alone", got)
	}
}

func TestOmpAbsentCreatesNothing(t *testing.T) {
	h := newHarness(t)
	const none = "no omp home in use at {tmp}/.omp/agent"
	wantVerdict(t, h.on(), surfaceOmp, VerdictAbsent, none)
	wantVerdict(t, h.status(), surfaceOmp, VerdictAbsent, none)
	wantVerdict(t, h.restoreAll(), surfaceOmp, VerdictAbsent, "nothing applied")
	if h.exists(".omp") {
		t.Error("a host without omp got a .omp")
	}

	left := newHarness(t)
	left.withOmp(fixtureOmp)
	left.rearm() // omp is off PATH
	const unreachable = "omp not on PATH to theme {tmp}/.omp/agent"
	wantVerdict(t, left.on(), surfaceOmp, VerdictAbsent, unreachable)
	wantVerdict(t, left.status(), surfaceOmp, VerdictAbsent, unreachable)
	entries := try(os.ReadDir(left.path(".omp/agent")))(t)
	if names := []string{entries[0].Name(), entries[len(entries)-1].Name()}; len(entries) != 2 ||
		!slices.Equal(names, []string{"agent.db", "config.yml"}) || left.read(ompConfigRel) != fixtureOmp {
		t.Errorf("an omp home without omp holds %v, want it untouched", entries)
	}
}
