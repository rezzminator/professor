package doctor

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/installer"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// An ignored plugin whose doctor fails runs no doctor and counts nothing; the
// other failing plugin still does, and with nothing ignored both count.
func TestPrintPluginDoctorsSkipsIgnoredPlugins(t *testing.T) {
	home := t.TempDir()
	store := filepath.Join(home, ".claude")
	root := func(name string) string {
		return filepath.Join(store, "plugins", "cache", "professor", name, "1.0")
	}
	writeTestFile(t, filepath.Join(store, "settings.json"),
		`{"enabledPlugins":{"skipped@professor":true,"kept@professor":true}}`)
	writeTestFile(t, filepath.Join(store, "plugins", "installed_plugins.json"),
		`{"version":2,"plugins":{"skipped@professor":[{"scope":"user","installPath":"`+root("skipped")+
			`"}],"kept@professor":[{"scope":"user","installPath":"`+root("kept")+`"}]}}`)
	runner := &deps.FakeRunner{}
	for _, name := range []string{"skipped", "kept"} {
		script := filepath.Join(root(name), "libexec", "doctor")
		if err := os.MkdirAll(filepath.Dir(script), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := testjail.WriteExecutableNeverRun(script, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		runner.Script([]string{script}, deps.RunResult{Stdout: []byte("FAIL lock: held\n")}, nil)
	}
	host := pluginDoctorHost{
		home: home, runner: runner, env: &paths.MapEnv{},
		clock: clock.NewFake(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)),
	}
	rows := func(name string) string {
		return "doctor: plugin " + name + " — " + root(name) + ", faults since 2026-11-30T12:00:00Z\n" +
			"doctor: plugin " + name + ": FAIL lock: held\n"
	}
	for _, test := range []struct {
		name     string
		ignored  ignoredPlugins
		want     string
		warnings int
	}{
		{"one ignored", ignoredPlugins{"skipped"}, rows("kept"), 1},
		{"none ignored", nil, rows("kept") + rows("skipped"), 2},
	} {
		var stdout bytes.Buffer
		tally := &doctorTally{ignored: test.ignored}
		printPluginDoctors(testwait.Context(t), &stdout, []string{store}, host, tally)
		if stdout.String() != test.want || tally.warnings != test.warnings || tally.failures != 0 {
			t.Errorf("%s: %q, warnings %d, failures %d, want %q, %d, 0",
				test.name, stdout.String(), tally.warnings, tally.failures, test.want, test.warnings)
		}
	}
	// A plugin whose folder cannot be looked up is a failure, unless ignored.
	market := filepath.Join(home, "market")
	writeTestFile(t, filepath.Join(market, ".claude-plugin", "marketplace.json"), "{")
	writeTestFile(t, filepath.Join(store, "plugins", "known_marketplaces.json"),
		`{"professor":{"source":{"source":"directory","path":"`+market+`"},"installLocation":"`+market+`"}}`)
	writeTestFile(t, filepath.Join(store, "settings.json"), `{"enabledPlugins":{"skipped@professor":true}}`)
	for ignored, failures := range map[string]int{"skipped": 0, "kept": 1} {
		var stdout bytes.Buffer
		tally := &doctorTally{ignored: ignoredPlugins{ignored}}
		printPluginDoctors(testwait.Context(t), &stdout, []string{store}, host, tally)
		if tally.failures != failures || (stdout.Len() != 0) != (failures != 0) {
			t.Errorf("%s ignored: %q, failures %d, want %d", ignored, stdout.String(), tally.failures, failures)
		}
	}
}

// Every ignored name prints its one row, which says when no plugin of that
// name is installed or that the records could not be read; every gap shape
// naming it is dropped and the others stay.
func TestIgnoredPluginRowsAndGaps(t *testing.T) {
	store, broken := t.TempDir(), t.TempDir()
	writeDoctorInstalledPlugins(t, store, "here@professor")
	writeTestFile(t, filepath.Join(broken, "plugins", "installed_plugins.json"), `{`)
	var stdout bytes.Buffer
	printIgnoredPlugins(&stdout, ignoredPlugins{"here", "absent"}, []string{store})
	want := "doctor: plugin here: IGNORED (doctor.ignorePlugins)\n" +
		"doctor: plugin absent: IGNORED (doctor.ignorePlugins) — no installed plugin has this name\n"
	if stdout.String() != want {
		t.Errorf("rows = %q, want %q", stdout.String(), want)
	}
	stdout.Reset()
	printIgnoredPlugins(&stdout, ignoredPlugins{"absent"}, []string{broken})
	unread := "doctor: plugin absent: IGNORED (doctor.ignorePlugins) — could not look whether it is installed: "
	if got := stdout.String(); !strings.HasPrefix(got, unread) {
		t.Errorf("unreadable rows = %q, want prefix %q", got, unread)
	}
	gaps := []installer.ClaudePluginGap{
		{Problem: "plugin old@professor not installed"},
		{Problem: "default plugin old missing"},
		{Problem: "old was renamed new in the marketplace"},
		{Problem: "plugin older@professor not installed"},
	}
	left := ignoredPlugins{"old"}.gaps(gaps)
	if len(left) != 1 || left[0] != gaps[3] {
		t.Errorf("gaps left = %+v, want only %+v", left, gaps[3])
	}
}
