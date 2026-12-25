package statusline

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/cachedline"
	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/filelock"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// meterSeat writes a Claude config dir with callmeter installed and enabled as
// given, returning the dir and the plugin's libexec script path.
func meterSeat(t *testing.T, settings string) (string, string) {
	t.Helper()
	configDir, root := t.TempDir(), t.TempDir()
	writeMeterFile(t, filepath.Join(configDir, "settings.json"), settings)
	writeMeterFile(t, filepath.Join(configDir, "plugins", "installed_plugins.json"),
		`{"version":2,"plugins":{"callmeter@market":[{"installPath":"`+root+`"}]}}`)
	return configDir, filepath.Join(root, "libexec", "callmeter")
}

func writeMeterFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

const (
	meterOn      = `{"enabledPlugins":{"callmeter@market":true}}`
	meterOff     = `{"enabledPlugins":{"callmeter@market":false}}`
	meterReading = `{"session_id":"s", "rate_limits":{"five_hour":{"used_percentage":7,"resets_at":100}}}` + "\n"
)

// meterRig is one chat's metered worker render over a recording runner.
type meterRig struct {
	runner *deps.FakeRunner
	warn   strings.Builder
	meter  *Meter
	paced  Paced
}

func newMeterRig(t *testing.T, cacheDir, configDir, script string) *meterRig {
	t.Helper()
	rig := &meterRig{runner: &deps.FakeRunner{}}
	rig.runner.Script([]string{script, "meter"}, deps.RunResult{Stdout: []byte("echoed")}, nil)
	rig.meter = MeterFor(Runtime{Engine: pfmengine.Claude, ConfigDir: configDir, Warn: &rig.warn}, rig.runner)
	rig.paced = Paced{
		CacheDir: cacheDir,
		Key: cachedline.Key(
			[]byte(meterReading),
			&paths.MapEnv{Values: map[string]string{"CLAUDE_CONFIG_DIR": configDir}},
		),
		Render: func([]byte) (string, error) { return "line\n", nil },
	}.Metered(rig.meter)
	return rig
}

func (rig *meterRig) render(t *testing.T, raw string) {
	t.Helper()
	output, err := rig.paced.Render([]byte(raw))
	if output != "line\n" || err != nil {
		t.Fatalf("metered render = %q, %v; want the render's own answer", output, err)
	}
	if rig.meter != nil {
		rig.meter.Wait()
	}
}

func (rig *meterRig) forwarded() []string {
	var payloads []string
	for _, call := range rig.runner.Calls() {
		payloads = append(payloads, string(call.Opts.Stdin))
	}
	return payloads
}

func TestMeterForwardsOnlyChangedReadings(t *testing.T) {
	configDir, script := meterSeat(t, meterOn)
	cache := t.TempDir()
	rig := newMeterRig(t, cache, configDir, script)
	percent := strings.Replace(meterReading, `:7,`, `:8,`, 1)
	reset := strings.Replace(percent, `:100}`, `:200}`, 1)
	var want []string
	for _, step := range []struct {
		name, raw string
		sent      bool
	}{
		{"first reading", meterReading, true},
		{"unchanged redraw", meterReading, false},
		{"other fields changed", strings.Replace(meterReading, `"s"`, `"s","cost":1`, 1), false},
		{"changed percentage", percent, true},
		{"changed reset", reset, true},
		{"no rate_limits", `{"session_id":"s"}`, false},
		{"null rate_limits", `{"rate_limits":null}`, false},
		{"empty rate_limits", `{"rate_limits":{}}`, false},
		{"not JSON", `{`, false},
	} {
		rig.render(t, step.raw)
		if step.sent {
			want = append(want, step.raw)
		}
		if got := rig.forwarded(); !slices.Equal(got, want) {
			t.Fatalf("%s: forwarded %q; want %q", step.name, got, want)
		}
	}
	call := rig.runner.Calls()[0]
	if !slices.Equal(call.Argv, []string{script, "meter"}) || call.Opts.Env != nil || !call.Opts.ProcessGroup {
		t.Fatalf("call argv %q env %q group %v; want the meter in its own group with the seat's environment",
			call.Argv, call.Opts.Env, call.Opts.ProcessGroup)
	}
	// A restarted worker of the same chat keeps what was sent; another seat does not.
	restarted := newMeterRig(t, cache, configDir, script)
	restarted.render(t, reset)
	otherDir, otherScript := meterSeat(t, meterOn)
	other := newMeterRig(t, cache, otherDir, otherScript)
	other.render(t, reset)
	if len(restarted.forwarded()) != 0 || !slices.Equal(other.forwarded(), []string{reset}) {
		t.Fatalf("restarted %q other seat %q; want nothing and the reading", restarted.forwarded(), other.forwarded())
	}
	if warned := rig.warn.String() + restarted.warn.String() + other.warn.String(); warned != "" {
		t.Fatalf("warned %q", warned)
	}
}

// An enabled plugin the host never installed has no script: nothing runs, from
// the worker's own directory least of all.
func TestMeterOfAPluginNeverInstalledIsSilent(t *testing.T) {
	configDir, _ := meterSeat(t, meterOn)
	if err := os.Remove(filepath.Join(configDir, "plugins", "installed_plugins.json")); err != nil {
		t.Fatal(err)
	}
	rig := newMeterRig(t, t.TempDir(), configDir, filepath.Join("libexec", "callmeter"))
	rig.render(t, meterReading)
	if len(rig.forwarded()) != 0 || rig.warn.String() != "" {
		t.Fatalf("forwarded %q warned %q; want neither", rig.forwarded(), rig.warn.String())
	}
}

func TestMeterWithoutAnEnabledPluginIsSilent(t *testing.T) {
	for name, settings := range map[string]string{"disabled": meterOff, "absent": `{}`} {
		t.Run(name, func(t *testing.T) {
			configDir, script := meterSeat(t, settings)
			rig := newMeterRig(t, t.TempDir(), configDir, script)
			rig.render(t, meterReading)
			if len(rig.forwarded()) != 0 || rig.warn.String() != "" {
				t.Fatalf("forwarded %q warned %q; want neither", rig.forwarded(), rig.warn.String())
			}
			// Enabling it later forwards the reading it never got.
			writeMeterFile(t, filepath.Join(configDir, "settings.json"), meterOn)
			rig.render(t, meterReading)
			if !slices.Equal(rig.forwarded(), []string{meterReading}) {
				t.Fatalf("after enabling: forwarded %q", rig.forwarded())
			}
		})
	}
}

func TestMeterFailureIsLoggedAndNeverTheRenders(t *testing.T) {
	for _, tc := range []struct {
		name, settings, want string
		result               deps.RunResult
	}{
		{"nonzero exit", meterOn, "exit 1: boom", deps.RunResult{ExitCode: 1, Stderr: []byte("boom\n")}},
		{"wrapper fail-open", meterOn, "exit 0: binary unavailable", deps.RunResult{Stderr: []byte("binary unavailable")}},
		{"unreadable settings", `{`, "find the callmeter plugin", deps.RunResult{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			configDir, script := meterSeat(t, tc.settings)
			rig := newMeterRig(t, t.TempDir(), configDir, script)
			rig.runner = &deps.FakeRunner{}
			rig.runner.Script([]string{script}, tc.result, nil)
			rig.meter.runner = rig.runner
			rig.render(t, meterReading)
			rig.render(t, meterReading)
			if got := rig.warn.String(); strings.Count(got, tc.want) != 1 {
				t.Fatalf("warned %q; want %q once", got, tc.want)
			}
		})
	}
}

func TestMeterHangingPluginDelaysNoRenderAndRunsOnce(t *testing.T) {
	configDir, script := meterSeat(t, meterOn)
	rig := newMeterRig(t, t.TempDir(), configDir, script)
	rig.runner = &deps.FakeRunner{}
	rig.runner.Handle([]string{script}, func(ctx context.Context, _ deps.RunCall) (deps.RunResult, error) {
		<-ctx.Done()
		return deps.RunResult{ExitCode: -1}, ctx.Err()
	})
	rig.meter.runner, rig.meter.timeout = rig.runner, 200*time.Millisecond
	for _, raw := range []string{meterReading, strings.Replace(meterReading, `:7,`, `:8,`, 1)} {
		if output, err := rig.paced.Render([]byte(raw)); output != "line\n" || err != nil {
			t.Fatalf("render = %q, %v", output, err)
		}
	}
	rig.meter.Wait()
	if len(rig.runner.Calls()) != 1 || !strings.Contains(rig.warn.String(), "context deadline exceeded") {
		t.Fatalf("%d calls, warned %q; want one bounded run, logged", len(rig.runner.Calls()), rig.warn.String())
	}
}

func TestPacedWorkerMetersItsChatAndWaitsForTheRun(t *testing.T) {
	configDir, script := meterSeat(t, meterOn)
	rig := newPacedRig(t)
	rig.writeInput(meterReading, rig.now)
	rig.stopAfter(2)
	runner := &deps.FakeRunner{}
	var finished atomic.Bool
	runner.Handle([]string{script, "meter"}, func(context.Context, deps.RunCall) (deps.RunResult, error) {
		// The run outlasts the worker's last render: it ends once Work gave its lock up.
		err := testwait.UntilErr("the worker gives its lock up", func() (bool, string) {
			lock, held, err := filelock.Take("paced lock", rig.base()+".lock")
			if err != nil || !held {
				return false, fmt.Sprintf("held %t, %v", held, err)
			}
			return lock.Close() == nil, "closing the lock"
		})
		finished.Store(err == nil)
		return deps.RunResult{}, err
	})
	meter := MeterFor(Runtime{Engine: pfmengine.Claude, ConfigDir: configDir, Warn: &rig.warn}, runner)
	if err := rig.paced.WorkMetered(meter, filepath.Join(configDir, "pfm.config.json")); err != nil {
		t.Fatal(err)
	}
	if !finished.Load() {
		t.Fatalf("the worker ended with its meter run in flight")
	}
	if calls := runner.Calls(); len(rig.renders) != 2 || len(calls) != 1 ||
		string(calls[0].Opts.Stdin) != meterReading {
		t.Fatalf("%d renders, calls %+v; want two renders and the reading sent once", len(rig.renders), calls)
	}
}

func TestMeterSendsNothingForAnotherEngine(t *testing.T) {
	configDir, script := meterSeat(t, meterOn)
	for _, id := range pfmengine.All() {
		runner := &deps.FakeRunner{}
		runner.Script([]string{script}, deps.RunResult{}, nil)
		meter := MeterFor(Runtime{Engine: id, ConfigDir: configDir}, runner)
		if (meter != nil) != (id == pfmengine.Claude) {
			t.Fatalf("engine %s: meter %v", id, meter != nil)
		}
	}
}
