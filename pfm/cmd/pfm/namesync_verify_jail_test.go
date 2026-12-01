//go:build jail

package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testwait"
	"github.com/rezzminator/professor/pfm/internal/themesync"
)

func TestNameSyncDefaultsToPreview(t *testing.T) {
	testjail.TmuxServer(t)
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux is not installed")
	}
	root := testjail.Fleet(t)
	tmuxDir := filepath.Join(root, "tmux-"+strconv.Itoa(os.Getuid()))
	t.Setenv(paths.EnvTmuxDir, tmuxDir)
	resolved := jailPaths(t)
	const (
		socket      = "cc-1800000099-42-1"
		original    = "ORIGINAL"
		targetLabel = "PREVIEW_TARGET"
	)
	socketPath := filepath.Join(tmuxDir, socket)
	start := exec.Command(
		"tmux", "-L", socket, "-f", "/dev/null",
		"new-session", "-d", "-s", socket, "-n", original,
		"printf '🥇 acct  🔖 "+targetLabel+" │ 42%%\\n'; "+testwait.Hold,
	)
	start.Env = append(os.Environ(), "TMUX=", "TMUX_TMPDIR="+root)
	if output, err := start.CombinedOutput(); err != nil {
		t.Fatalf("start preview server: %v: %s", err, output)
	}
	t.Cleanup(func() {
		kill := exec.Command("tmux", "-S", socketPath, "kill-server")
		kill.Env = append(os.Environ(), "TMUX=")
		_ = kill.Run()
	})
	// name-sync plans a Claude rename from the pane's visible label, which the
	// pane's shell prints after the server starts.
	testwait.Until(t, "the pane to show "+targetLabel, func() (bool, string) {
		screen := readProbe(t, socketPath, "capture-pane", "-p", "-J")
		return strings.Contains(screen, targetLabel), screen
	})

	runtime := commandRuntime{
		Paths: resolved,
		Config: pfmconfig.Defaults(
			resolved.Home,
			resolved.Roots[pfmengine.Claude],
			resolved.FirstRoot(pfmengine.Codex),
		),
	}
	// An OpenCode root under a regular file fails the index pass; the sync still plans on the last index.
	blocker := filepath.Join(root, "opencode-blocker")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	runtime.Paths.Roots[pfmengine.OpenCode] = []string{filepath.Join(blocker, "opencode")}
	// An unreadable primary account: the sync composes on the implicit one and says so.
	mirror := filepath.Join(resolved.Home, ".claude-primary")
	if err := os.WriteFile(mirror, []byte("garbage\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if code := runNameSync(nil, &stdout, &stderr, runtime); code != 0 {
		t.Fatalf("runNameSync() code=%d stderr=%q", code, stderr.String())
	}
	store := filepath.Join(blocker, "opencode", "opencode.db")
	prefix := "pfm name-sync: index pass: index engine ox: stat opencode store " + store + ": "
	if got := stderr.String(); !strings.HasPrefix(got, prefix) ||
		!strings.Contains(got, "; converging on the last index\n") {
		t.Fatalf("runNameSync() stderr=%q, want the failed index pass named", got)
	}
	fault := "pfm name-sync: primary account unreadable (read primary account: parse primary account mirror: " +
		`strconv.Atoi: parsing "garbage": invalid syntax); composing on account 1` + "\n"
	if got := stderr.String(); !strings.Contains(got, fault) {
		t.Fatalf("runNameSync() stderr=%q, want the account fault %q", got, fault)
	}
	if err := os.Remove(mirror); err != nil {
		t.Fatal(err)
	}
	if got := readProbe(t, socketPath, "display-message", "-p", "#{window_name}"); got != original {
		t.Fatalf("window name = %q, want unchanged %q in the default preview", got, original)
	}
	if !strings.Contains(stdout.String(), "would rename "+socket) ||
		!strings.Contains(stdout.String(), original+" -> "+targetLabel) {
		t.Fatalf("stdout=%q, want the planned rename", stdout.String())
	}
	stdout.Reset()
	stderr.Reset()
	if code := runNameSync([]string{"--dry-run"}, &stdout, &stderr, runtime); code != 0 {
		t.Fatalf("runNameSync(--dry-run) code=%d stderr=%q", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "dry run is the default; --apply performs the renames\n") {
		t.Fatalf("stderr=%q, want the deprecated alias note", stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	if code := runNameSync([]string{"--apply"}, &stdout, &stderr, runtime); code != 0 {
		t.Fatalf("runNameSync(--apply) code=%d stderr=%q", code, stderr.String())
	}
	if got := readProbe(t, socketPath, "display-message", "-p", "#{window_name}"); got != targetLabel {
		t.Fatalf("window name = %q, want applied %q", got, targetLabel)
	}
}

// name-sync reports what it ACHIEVED, not what it attempted. The fixture puts
// one window in each state on a probe server: one whose name matches what was
// asked for, one a second writer took back, and one whose server is gone.
func TestNameSyncCountsOnlyVerifiedWindowsAsConverged(t *testing.T) {
	testjail.TmuxServer(t)
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux is not installed")
	}
	base := paths.TmuxDirUnder(paths.TempRoot())
	if err := os.MkdirAll(base, 0o700); err != nil {
		t.Fatal(err)
	}
	root, err := os.MkdirTemp(base, "probe-pfm-verify-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(root); err != nil {
			t.Errorf("remove probe jail: %v", err)
		}
	})

	const socket = "probe-verify"
	socketPath := filepath.Join(root, socket)
	start := exec.Command(
		"tmux", "-S", socketPath, "-f", "/dev/null",
		"new-session", "-d", "-s", socket, "-n", "CONVERGED", testwait.Hold,
	)
	if output, err := start.CombinedOutput(); err != nil {
		t.Fatalf("start probe server: %v: %s", err, output)
	}
	t.Cleanup(func() {
		_ = exec.Command("tmux", "-S", socketPath, "kill-server").Run()
	})
	if output, err := exec.Command(
		"tmux", "-S", socketPath, "new-window", "-d", "-n", "TAKEN-BACK", testwait.Hold,
	).CombinedOutput(); err != nil {
		t.Fatalf("create second window: %v: %s", err, output)
	}
	windowIDs := strings.Fields(readProbe(t, socketPath, "list-windows", "-F", "#{window_id}"))
	if len(windowIDs) != 2 {
		t.Fatalf("probe server has windows %v, want two", windowIDs)
	}

	runtime := commandRuntime{Paths: paths.Values{TmuxDir: root}}
	var stderr bytes.Buffer
	converged, unverified := verifyRenames(context.Background(), runtime, []gather.WindowRename{
		{Socket: socket, WindowID: windowIDs[0], TargetName: "CONVERGED"},
		{Socket: socket, WindowID: windowIDs[1], TargetName: "WANTED"},
		{Socket: "probe-verify-gone", WindowID: "@0", TargetName: "WANTED"},
	}, &stderr)

	if converged != 1 {
		t.Fatalf("converged = %d, want 1 — only the window whose name reads back counts", converged)
	}
	if unverified != 2 {
		t.Fatalf("unverified = %d, want 2", unverified)
	}
	report := stderr.String()
	if !strings.Contains(report, `wanted "WANTED", reads "TAKEN-BACK" after rename`) {
		t.Fatalf("report does not name the value read back:\n%s", report)
	}
	if !strings.Contains(report, "could not be read back after rename") {
		t.Fatalf("report does not name the unreadable window:\n%s", report)
	}
}

func readProbe(t *testing.T, socketPath string, arguments ...string) string {
	t.Helper()
	command := exec.Command("tmux", append([]string{"-S", socketPath}, arguments...)...)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("tmux %s: %v: %s", strings.Join(arguments, " "), err, output)
	}
	return strings.TrimSpace(string(output))
}

// namesyncThemeState is a state.json a `pfm theme on` left: enabled, one
// derived dark theme applied at generation 1.
const namesyncThemeState = `{"enabled":true,"appearance":"dark","generation":1,"applied":{` +
	`"value":"custom:tokyo-night","title":"Tokyo Night · neon pink","side":"dark","primary":{` +
	`"background":"#0f0f1a","foreground":"#ff9ed6",` +
	`"cursor":"#ff9ed6","selectionBackground":"#3a2d6b","selectionForeground":"#ff9ed6","surface":"#221634",` +
	`"overlay":"#4a3d6b","muted":"#7a6fb0","accent":"#c95cff","orange":"#ff8c42","ansi":["#0f0f1a","#ff3d6e",` +
	`"#00ffa3","#ffd23f","#2d9bff","#c95cff","#22e1ff","#ff9ed6","#7a6fb0","#ff3d6e","#00ffa3","#ffd23f","#2d9bff",` +
	`"#c95cff","#22e1ff","#ff9ed6"],"state":{"blocked":"#ffd23f","working":"#2d9bff","done":"#00ffa3",` +
	`"idle":"#9b8fd6","unknown":"#9289be"}}}}`

// name-sync --apply carries the theme to every live chat server through the
// theme's own door: nothing is said or touched while `pfm theme` has never
// been set, and with the sync on each live server is themed and counted.
func TestNameSyncThemesLiveServersOnlyWhileTheSyncIsOn(t *testing.T) {
	testjail.TmuxServer(t)
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux is not installed")
	}
	root := testjail.Fleet(t)
	tmuxDir := filepath.Join(root, "tmux-"+strconv.Itoa(os.Getuid()))
	t.Setenv(paths.EnvTmuxDir, tmuxDir)
	resolved := jailPaths(t)
	const socket = "cc-1800000098-42-1"
	start := exec.Command(
		"tmux", "-L", socket, "-f", "/dev/null", "new-session", "-d", "-s", socket, "-n", "W", testwait.Hold,
	)
	start.Env = append(os.Environ(), "TMUX=", "TMUX_TMPDIR="+root)
	if output, err := start.CombinedOutput(); err != nil {
		t.Fatalf("start server: %v: %s", err, output)
	}
	t.Cleanup(func() {
		kill := exec.Command("tmux", "-S", filepath.Join(tmuxDir, socket), "kill-server")
		kill.Env = append(os.Environ(), "TMUX=")
		_ = kill.Run()
	})
	runtime := commandRuntime{
		Paths: resolved,
		Config: pfmconfig.Defaults(
			resolved.Home,
			resolved.Roots[pfmengine.Claude],
			resolved.FirstRoot(pfmengine.Codex),
		),
	}

	var off, offErr bytes.Buffer
	runNameSync([]string{"--apply"}, &off, &offErr, runtime)
	if strings.Contains(off.String()+offErr.String(), "tmux theme") {
		t.Fatalf(
			"name-sync mentioned the theme with the sync never set:\nstdout=%q\nstderr=%q",
			off.String(),
			offErr.String(),
		)
	}

	stateDir := themesync.DefaultStateDir(resolved.Home)
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(stateDir, themesync.StateFileName),
		[]byte(namesyncThemeState),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	var on, onErr bytes.Buffer
	if code := runNameSync([]string{"--apply"}, &on, &onErr, runtime); code != 0 ||
		!strings.Contains(on.String(), "tmux theme applied: 1") {
		t.Fatalf("with the sync on, name-sync must theme the live server: code=%d\nstdout=%q\nstderr=%q",
			code, on.String(), onErr.String())
	}
	if got := readProbe(
		t,
		filepath.Join(tmuxDir, socket),
		"show",
		"-gv",
		"@pfm-theme",
	); got != "custom:tokyo-night" {
		t.Fatalf("server @pfm-theme = %q, want custom:tokyo-night", got)
	}
}
