//go:build jail

// Subject: a named Herdr session whose client is killed and restarted, on the real herdr and tmux binaries.

package themesync

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// herdrReloadRunner runs `herdr server reload-config` on the real herdr and
// every other command on the harness's fake runner.
type herdrReloadRunner struct {
	*deps.FakeRunner
	herdr string
}

func (r herdrReloadRunner) Run(ctx context.Context, argv []string, opts deps.RunOptions) (deps.RunResult, error) {
	if len(argv) == 3 && argv[0] == herdrBinary && argv[1] == "server" && argv[2] == "reload-config" {
		return deps.RealRunner{}.Run(ctx, append([]string{r.herdr}, argv[1:]...), opts)
	}
	return r.FakeRunner.Run(ctx, argv, opts)
}

// A client paints the config file it reads at its own start, so a restarted
// client of a session with a theme of its own shows the shared theme until
// the next sync: the sync notices (status DRIFT), reloads that session's
// server with its own text, and the rendered sidebar cells are its own colour
// again while a default-session client keeps the shared colour.
func TestHerdrSessionClientRestartedShowsItsOwnThemeAfterTheSync(t *testing.T) {
	herdrPath, err := exec.LookPath("herdr")
	if err != nil {
		t.Fatalf("herdr is not installed: %v", err)
	}
	h := newHarness(t)
	// A Herdr socket path must fit sun_path: the config home moves under a short root.
	short := testjail.ShortRoot(t)
	xdg := filepath.Join(short, "c")
	for _, rel := range []string{"config.toml", "plugins.json"} {
		if err := os.MkdirAll(filepath.Join(xdg, "herdr"), 0o755); err != nil {
			t.Fatal(err)
		}
		text := []byte(h.read(".config/herdr/" + rel))
		if rel == "config.toml" {
			// No background check reaches herdr.dev: the gate's egress scan fails on it.
			text = append(text, "\n[update]\nversion_check = false\nmanifest_check = false\n"...)
		}
		if err := os.WriteFile(filepath.Join(xdg, "herdr", rel), text, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("XDG_CONFIG_HOME", xdg)
	h.env.Runner = herdrReloadRunner{FakeRunner: h.runner, herdr: herdrPath}
	h.on()
	tmuxSocket := filepath.Join(short, "t.sock")
	tmux := func(args ...string) string {
		t.Helper()
		output, _ := exec.Command("tmux", append([]string{"-S", tmuxSocket}, args...)...).CombinedOutput()
		return string(output)
	}
	client := func(name string, herdrArgs ...string) {
		t.Helper()
		tmux("kill-session", "-t", name)
		command := "env -i HOME=" + short + " XDG_CONFIG_HOME=" + xdg + " PATH=" + os.Getenv("PATH") +
			" TERM=xterm-256color " + herdrPath + " " + strings.Join(herdrArgs, " ")
		if out := tmux("new-session", "-d", "-s", name, "-x", "160", "-y", "45", command); out != "" {
			t.Fatalf("tmux new-session %s: %s", name, out)
		}
	}
	t.Cleanup(func() {
		for _, socket := range []string{"herdr.sock", "sessions/review/herdr.sock"} {
			stop := exec.Command(herdrPath, "server", "stop")
			stop.Env = append(os.Environ(), "HERDR_SOCKET_PATH="+filepath.Join(xdg, "herdr", socket))
			_ = stop.Run()
		}
		tmux("kill-server")
	})
	cells := func(name, rgb string) int {
		pane := tmux("capture-pane", "-e", "-p", "-t", name)
		return len(regexp.MustCompile(`48;2;`+rgb+`[;m]`).FindAllString(pane, -1))
	}
	shows := func(name, rgb string) {
		t.Helper()
		testwait.Until(t, name+" shows the sidebar colour "+rgb, func() (bool, string) {
			n := cells(name, rgb)
			return n > 0, fmt.Sprintf("%d cells of %s", n, rgb)
		})
	}
	const shared, own = "34;22;52", "240;240;240" // tokyo-night's sidebar_bg #221634, light's #f0f0f0
	clientStarts := func() int {
		log, _ := os.ReadFile(filepath.Join(xdg, "herdr", "sessions", "review", herdrClientLog))
		return strings.Count(string(log), `event="app.startup"`)
	}
	client("default")
	client("review", "--session", "review")
	shows("default", shared)
	shows("review", shared)
	if _, _, err := UseHerdrSessionTheme(context.Background(), h.env, "light", "review"); err != nil {
		t.Fatalf("UseHerdrSessionTheme: %v", err)
	}
	shows("review", own)
	if n := cells("default", own); n != 0 {
		t.Fatalf("the default client shows %d cells of the session's colour %s", n, own)
	}
	client("review", "--session", "review")
	testwait.Until(t, "the restarted review client started", func() (bool, string) {
		return clientStarts() == 2, fmt.Sprintf("%d client starts", clientStarts())
	})
	shows("review", shared)
	wantVerdict(t, h.status(), "herdr", VerdictDrift,
		"Herdr session review server or client started since its own theme was applied")
	h.sync(false)
	shows("review", own)
	shows("default", shared)
	if n := cells("default", own); n != 0 {
		t.Errorf("the default client shows %d cells of the session's colour %s after the sync", n, own)
	}
	if got := h.status(); !got.OK() {
		t.Errorf("status after the sync: %+v", got)
	}
}
