package themesync

import (
	"os"
	"slices"
	"testing"
)

// Off gives each slot exactly what it held, set or unset, and removes the file.
func TestOmpOffRestoresSetAndUnsetSlots(t *testing.T) {
	for _, tc := range []struct{ name, settings, after string }{
		{"dark set, light unset", fixtureOmp, fixtureOmp},
		{"both set", "theme:\n  dark: a b\n  light: light\n", "theme:\n  dark: a b\n  light: light\n"},
		{"both unset", "tui:\n  codeFrame: true\n", "tui:\n  codeFrame: true\n"},
		{"no config.yml", "", "{}\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			h.withOmp(tc.settings)
			h.on()
			wantVerdict(t, h.restoreAll(), surfaceOmp, VerdictRestored, "")
			if got := h.read(ompConfigRel); got != tc.after {
				t.Errorf("config.yml after off = %q, want %q", got, tc.after)
			}
			if h.exists(ompThemeRel) || h.state().Omp != nil || RestorePending(h.stateDir) {
				t.Errorf("off left the theme file, or %v in the state", h.state().Omp)
			}
		})
	}
}

// A slot the user pointed elsewhere since the last sync is their pick: off
// restores the other one alone.
func TestOmpOffLeavesAHandPickedSlot(t *testing.T) {
	h := newHarness(t)
	h.withOmp(fixtureOmp)
	h.on()
	h.write(ompConfigRel, "theme:\n  dark: dark-nord\n  light: professor\n")
	wantVerdict(t, h.restoreAll(), surfaceOmp, VerdictRestored, "theme.dark changed by hand since, left as it is")
	if got := h.read(ompConfigRel); got != "theme:\n  dark: dark-nord\n" {
		t.Errorf("config.yml after off = %q, want the hand-picked dark theme alone", got)
	}
}

// An off omp refuses, or finds no omp for, keeps the snapshot and the theme
// file its slots still name; the rerun finishes it.
func TestOmpOffThatFailsStaysPending(t *testing.T) {
	h := newHarness(t)
	h.withOmp(fixtureOmp)
	h.on()
	h.ompAnswers(ompRefuses)
	wantVerdict(t, h.off(), surfaceOmp, VerdictError,
		`themesync: omp config set theme.dark "titanium" ({tmp}/.omp/agent) exited 1: config.yml is locked`)
	h.rearm()
	wantVerdict(t, h.off(), surfaceOmp, VerdictError,
		`themesync: omp config set theme.dark "titanium" ({tmp}/.omp/agent): put omp on PATH, or set it in `+
			`config.yml by hand: exec: "omp": executable file not found in $PATH`)
	if !RestorePending(h.stateDir) || !h.exists(ompThemeRel) {
		t.Error("a failed off lost its snapshot or removed the theme file omp still names")
	}
	h.ompAnswers(fakeOmpConfig)
	wantVerdict(t, h.restoreAll(), surfaceOmp, VerdictRestored, "")
	if got := h.read(ompConfigRel); got != fixtureOmp || !slices.Equal(h.ompRuns(), []string{
		`set theme.dark "titanium"`, "reset theme.light",
	}) {
		t.Errorf("config.yml after the rerun = %q by %q, want the original", got, h.ompRuns())
	}
}

// A professor.json the user already had comes back; an omp home deleted while
// the sync was on has nothing to restore.
func TestOmpOffReturnsTheUsersOwnFile(t *testing.T) {
	h := newHarness(t)
	h.withOmp(fixtureOmp)
	h.write(ompThemeRel, `{"name":"mine"}`)
	h.on()
	h.restoreAll()
	if got := h.read(ompThemeRel); got != `{"name":"mine"}` {
		t.Errorf("professor.json after off = %q, want the user's own", got)
	}

	gone := newHarness(t)
	gone.withOmp(fixtureOmp)
	gone.on()
	gone.must(os.RemoveAll(gone.path(".omp")))
	wantVerdict(t, gone.restoreAll(), surfaceOmp, VerdictRestored, "{tmp}/.omp/agent is gone")
	if gone.exists(".omp") {
		t.Error("off brought a deleted omp home back")
	}
}
