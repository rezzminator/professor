package installer

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// callKind reports whether calls contains any entry whose first token
// (after the command name) is verb — "bootout" or "bootstrap" — so the
// tests below assert on what was actually run, not just on the returned
// error.
func callKind(calls []string, verb string) bool {
	for _, call := range calls {
		fields := strings.Fields(call)
		if len(fields) >= 2 && fields[1] == verb {
			return true
		}
	}
	return false
}

// loadedRunner models a job launchd already has loaded: `print` always
// succeeds. `bootout`/`bootstrap` are recorded but otherwise no-ops, so a
// test built on it can assert on whether they were ever called at all.
type loadedRunner struct {
	calls []string
}

func (r *loadedRunner) Run(_ context.Context, name string, args ...string) error {
	r.calls = append(r.calls, name+" "+strings.Join(args, " "))
	return nil
}

// TestReloadLaunchAgentLoadedUnchangedRestartsNothing is the headline
// regression: a healthy, already-loaded daemon whose plist did not change
// must survive an ordinary install untouched. Before the fix this reloaded
// (bootout then bootstrap) unconditionally, which is exactly what killed a
// running daemon on this host. Checked for every launchd label.
func TestReloadLaunchAgentLoadedUnchangedRestartsNothing(t *testing.T) {
	t.Parallel()
	for _, label := range []string{launchdLabel, scheduleLaunchdLabel, statuslineLaunchdLabel} {
		t.Run(label, func(t *testing.T) {
			runner := &loadedRunner{}
			installer := engine{
				options: Options{Runner: runner, Stdout: io.Discard, Sleep: func(time.Duration) {}},
				apply:   true,
			}
			if err := installer.reloadLaunchAgentWithLabel(
				context.Background(),
				"/fixture/agent.plist",
				label,
				false,
			); err != nil {
				t.Fatalf("reload of a loaded, unchanged agent returned %v, want nil", err)
			}
			if callKind(runner.calls, "bootout") {
				t.Fatalf(
					"calls=%q, want no bootout — a healthy daemon with no new plist must not be stopped",
					runner.calls,
				)
			}
			if callKind(runner.calls, "bootstrap") {
				t.Fatalf(
					"calls=%q, want no bootstrap — a healthy daemon with no new plist must not be restarted",
					runner.calls,
				)
			}
		})
	}
}

// TestReloadLaunchAgentLoadedChangedReloads is the companion boundary: a
// loaded job whose plist DID change must still be stopped and
// re-registered, so the new file actually takes effect.
func TestReloadLaunchAgentLoadedChangedReloads(t *testing.T) {
	t.Parallel()
	runner := &loadedRunner{}
	installer := engine{
		options: Options{Runner: runner, Stdout: io.Discard, Sleep: func(time.Duration) {}},
		apply:   true,
	}
	if err := installer.reloadLaunchAgentWithLabel(
		context.Background(),
		"/fixture/agent.plist",
		statuslineLaunchdLabel,
		true,
	); err != nil {
		t.Fatalf("reload of a loaded, changed agent returned %v, want nil", err)
	}
	if !callKind(runner.calls, "bootout") {
		t.Fatalf("calls=%q, want a bootout — a changed plist must stop the stale job", runner.calls)
	}
	if !callKind(runner.calls, "bootstrap") {
		t.Fatalf("calls=%q, want a bootstrap — a changed plist must be reloaded", runner.calls)
	}
}

// notLoadedRunner models a job launchd has never heard of: `print` fails
// until a `bootstrap` call succeeds, at which point the job is "loaded" and
// `print` starts succeeding — the shape the installer's own post-bootstrap
// verification print depends on.
type notLoadedRunner struct {
	calls       []string
	bootstraped bool
}

func (r *notLoadedRunner) Run(_ context.Context, name string, args ...string) error {
	r.calls = append(r.calls, name+" "+strings.Join(args, " "))
	if len(args) == 0 {
		return nil
	}
	switch args[0] {
	case "print":
		if r.bootstraped {
			return nil
		}
		return errors.New("could not find service")
	case "bootstrap":
		r.bootstraped = true
		return nil
	}
	return nil
}

// TestReloadLaunchAgentNotLoadedBootstrapsWithoutBootout covers the other
// half of the early-return boundary: a service that is down must still be
// started even though its plist did not change, and starting it must never
// issue a bootout against a job that was never running.
func TestReloadLaunchAgentNotLoadedBootstrapsWithoutBootout(t *testing.T) {
	t.Parallel()
	runner := &notLoadedRunner{}
	installer := engine{
		options: Options{Runner: runner, Stdout: io.Discard, Sleep: func(time.Duration) {}},
		apply:   true,
	}
	if err := installer.reloadLaunchAgentWithLabel(
		context.Background(),
		"/fixture/agent.plist",
		statuslineLaunchdLabel,
		false,
	); err != nil {
		t.Fatalf("reload of a not-loaded agent returned %v, want nil", err)
	}
	if !callKind(runner.calls, "bootstrap") {
		t.Fatalf("calls=%q, want a bootstrap — a down service must be started", runner.calls)
	}
	if callKind(runner.calls, "bootout") {
		t.Fatalf("calls=%q, want no bootout — nothing was running to stop", runner.calls)
	}
}

// flakyBootstrapRunner models a teardown still in flight: the job was
// loaded and booted out, and `bootstrap` fails with the real EIO shape for
// failCount attempts before it succeeds, at which point the job reports
// loaded again.
type flakyBootstrapRunner struct {
	calls          []string
	failCount      int
	bootstrapCalls int
	loaded         bool
}

func (r *flakyBootstrapRunner) Run(_ context.Context, name string, args ...string) error {
	r.calls = append(r.calls, name+" "+strings.Join(args, " "))
	if len(args) == 0 {
		return nil
	}
	switch args[0] {
	case "print":
		if r.loaded {
			return nil
		}
		return errors.New("could not find service")
	case "bootout":
		r.loaded = false
		return nil
	case "bootstrap":
		r.bootstrapCalls++
		if r.bootstrapCalls <= r.failCount {
			return commandExitError{name: "launchctl", code: 5, text: "Bootstrap failed: 5: Input/output error"}
		}
		r.loaded = true
		return nil
	}
	return nil
}

// TestReloadLaunchAgentRetriesBootstrapThroughATeardownInFlight is the
// retry regression: `bootout` returns as soon as launchd ACCEPTS the
// request, not once the label is actually gone, so an immediate bootstrap
// can hit EIO against a label still on its way out. The retry must ride
// that out rather than surface the first failure.
func TestReloadLaunchAgentRetriesBootstrapThroughATeardownInFlight(t *testing.T) {
	t.Parallel()
	runner := &flakyBootstrapRunner{failCount: 2, loaded: true}
	installer := engine{
		options: Options{Runner: runner, Stdout: io.Discard, Sleep: func(time.Duration) {}},
		apply:   true,
	}
	if err := installer.reloadLaunchAgentWithLabel(
		context.Background(),
		"/fixture/agent.plist",
		statuslineLaunchdLabel,
		true,
	); err != nil {
		t.Fatalf("reload returned %v, want nil — the retry should have ridden out the in-flight teardown", err)
	}
	if runner.bootstrapCalls <= 1 {
		t.Fatalf("bootstrapCalls=%d, want more than one attempt", runner.bootstrapCalls)
	}
}

// alwaysFailsBootstrapRunner models a job that was never loaded and whose
// bootstrap never succeeds — the installer neither stopped nor started
// anything, so its error must not claim a service went DOWN.
type alwaysFailsBootstrapRunner struct {
	calls []string
}

func (r *alwaysFailsBootstrapRunner) Run(_ context.Context, name string, args ...string) error {
	r.calls = append(r.calls, name+" "+strings.Join(args, " "))
	if len(args) == 0 {
		return nil
	}
	switch args[0] {
	case "print":
		return errors.New("could not find service")
	case "bootstrap":
		return commandExitError{name: "launchctl", code: 5, text: "Bootstrap failed: 5: Input/output error"}
	}
	return nil
}

// TestReloadLaunchAgentNeverLoadedBootstrapFailureStaysPlain keeps the two
// bootstrap-failure messages distinguishable: a job that was never running
// gets the plain "not loaded" wording, never the DOWN/restart wording
// reserved for a job the installer itself stopped.
func TestReloadLaunchAgentNeverLoadedBootstrapFailureStaysPlain(t *testing.T) {
	t.Parallel()
	runner := &alwaysFailsBootstrapRunner{}
	installer := engine{
		options: Options{Runner: runner, Stdout: io.Discard, Sleep: func(time.Duration) {}},
		apply:   true,
	}
	err := installer.reloadLaunchAgentWithLabel(
		context.Background(),
		"/fixture/agent.plist",
		statuslineLaunchdLabel,
		false,
	)
	if err == nil {
		t.Fatal("want an error, got nil")
	}
	want := "launchctl bootstrap com.professor.pfm.statusline failed; agent file is installed but service is not loaded:" +
		" launchctl exited 5: Bootstrap failed: 5: Input/output error"
	if err.Error() != want {
		t.Fatalf("error=%q, want the plain not-loaded wording %q — nothing was running to stop", err.Error(), want)
	}
	if callKind(runner.calls, "bootout") {
		t.Fatalf("calls=%q, want no bootout — nothing was loaded", runner.calls)
	}
}

// printRunner is a loadedRunner whose `launchctl print` answers with output, or
// fails with err.
type printRunner struct {
	loadedRunner
	output string
	err    error
}

func (r *printRunner) Output(_ context.Context, name string, args ...string) ([]byte, error) {
	r.calls = append(r.calls, name+" "+strings.Join(args, " "))
	return []byte(r.output), r.err
}

// TestReloadLaunchAgentLoadedUnchangedReloadsOnlyAWedgedJob: a loaded agent whose
// plist did not change is reloaded only when launchd wedged on it (could not
// spawn it). Running — whatever build it started from — and idle agents are left
// alone, since a bootout and bootstrap re-registers the item with macOS, and a
// rebuild already refreshes the daemon through binwatch. An unreadable state is
// reported, never read as healthy.
func TestReloadLaunchAgentLoadedUnchangedReloadsOnlyAWedgedJob(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name   string
		output string
		err    error
		reload bool
		says   string
	}{
		{
			name:   "spawn failed",
			output: "\tstate = spawn scheduled\n\tlast exit code = 78: EX_CONFIG\n\tjob state = spawn failed\n",
			reload: true,
			says:   "launchd could not spawn it",
		},
		{
			name:   "running, started before the latest pfm build",
			output: "\tstate = running\n\tpid = " + strconv.Itoa(os.Getpid()) + "\n",
			says:   "left running",
		},
		{
			name:   "idle between runs",
			output: "\tstate = not running\n\tlast exit code = 0\n",
			says:   "left running",
		},
		{
			name: "state unreadable",
			err:  errors.New("launchctl: input/output error"),
			says: "health NOT probed",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			home := t.TempDir()
			// A pfm build newer than every running process: the state a rebuild
			// leaves behind a daemon that has not yet restarted.
			binary := filepath.Join(home, ".local", "bin", "pfm")
			writeFixture(t, binary, "pfm\n")
			future := time.Now().Add(time.Hour)
			must(t, os.Chtimes(binary, future, future))
			runner := &printRunner{output: test.output, err: test.err}
			var out strings.Builder
			installer := engine{
				options: Options{Home: home, Runner: runner, Stdout: &out, Sleep: func(time.Duration) {}},
				apply:   true,
			}
			if err := installer.reloadLaunchAgentWithLabel(
				context.Background(), "/fixture/agent.plist", statuslineLaunchdLabel, false,
			); err != nil {
				t.Fatalf("reload returned %v, want nil", err)
			}
			reloaded := callKind(runner.calls, "bootout") && callKind(runner.calls, "bootstrap")
			if reloaded != test.reload {
				t.Fatalf("reloaded=%v, want %v; calls=%q", reloaded, test.reload, runner.calls)
			}
			if !strings.Contains(out.String(), test.says) {
				t.Fatalf("install said %q, want it to say %q", out.String(), test.says)
			}
		})
	}
}

// bootoutRunner scripts launchctl's answers to an unload: `bootout` answers
// bootout, and each `print` takes the next entry of prints, the last one
// repeating. Every other call succeeds.
type bootoutRunner struct {
	calls   []string
	bootout error
	prints  []error
}

func (r *bootoutRunner) Run(_ context.Context, name string, args ...string) error {
	r.calls = append(r.calls, name+" "+strings.Join(args, " "))
	if len(args) == 0 {
		return nil
	}
	switch args[0] {
	case "bootout":
		return r.bootout
	case "print":
		answer := r.prints[0]
		if len(r.prints) > 1 {
			r.prints = r.prints[1:]
		}
		return answer
	}
	return nil
}

// TestReloadLaunchAgentKeepsAJobBootoutCouldNotUnload: a changed plist on a
// loaded job whose bootout launchd refuses, and which stays loaded, is
// reported as not reloaded — never bootstrapped over and never read as
// reloaded or as a service the installer took DOWN.
func TestReloadLaunchAgentKeepsAJobBootoutCouldNotUnload(t *testing.T) {
	t.Parallel()
	target := "gui/" + strconv.Itoa(os.Getuid()) + "/" + statuslineLaunchdLabel
	runner := &bootoutRunner{
		bootout: commandExitError{name: "launchctl", code: 5, text: "Boot-out failed: 5: Input/output error"},
		prints:  []error{nil},
	}
	installer := engine{
		options: Options{Runner: runner, Stdout: io.Discard, Sleep: func(time.Duration) {}},
		apply:   true,
	}
	err := installer.reloadLaunchAgentWithLabel(
		context.Background(),
		"/fixture/agent.plist",
		statuslineLaunchdLabel,
		true,
	)
	want := "launchctl com.professor.pfm.statusline not reloaded: the new plist at /fixture/agent.plist is installed, " +
		"but its loaded job could not be unloaded: launchctl bootout " + target +
		" failed and the job is still loaded after 20 checks: launchctl exited 5: Boot-out failed: 5: Input/output error"
	if err == nil || err.Error() != want {
		t.Fatalf("reload error = %v\nwant %s", err, want)
	}
	wantCalls := []string{"launchctl print " + target, "launchctl bootout " + target}
	for range 20 {
		wantCalls = append(wantCalls, "launchctl print "+target)
	}
	if strings.Join(runner.calls, "\n") != strings.Join(wantCalls, "\n") {
		t.Fatalf("calls = %q\nwant %q", runner.calls, wantCalls)
	}
}
