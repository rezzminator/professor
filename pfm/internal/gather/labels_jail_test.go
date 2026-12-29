//go:build jail

package gather

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/naming"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// The claude half of window naming against a REAL tmux server on a scratch
// socket: a pane rendering a 🔖 statusline, captured and converged the way a
// picker run does it. The table tests prove the rules; this proves the two
// tmux calls behind them — capture-pane and rename-window — actually work
// together on a live server.
func TestClaudeWindowNameConvergesOnARealServer(t *testing.T) {
	testjail.TmuxServer(t)
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux is not installed")
	}
	jail := newTmuxJail(t)
	const socket = "cc-1800000001-42-1"
	// The pane paints a statusline and then holds: a chat's label lives on
	// its own screen and nowhere else.
	command := jail.command(
		"-f", "/dev/null", "-L", socket,
		"new-session", "-d", "-s", socket, "-n", "zsh",
		"printf '🥇 acct  🔖 FLEET_LABEL │ 42%%\\n'; "+testwait.Hold,
	)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("start jailed server: %v: %s", err, output)
	}
	jail.sockets = append(jail.sockets, socket)

	tmux := TmuxProbe{TmuxTmpDir: jail.root}
	gatherer, err := New(Dependencies{
		Tmux:       tmux,
		TmuxTmpDir: jail.root,
		CodexName:  func(string) naming.CodexName { return naming.CodexName{} },
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	// Gather plans from the pane's visible screen, which the pane's shell
	// paints after the server starts.
	testwait.Until(t, socket+" to paint FLEET_LABEL", func() (bool, string) {
		output, err := jail.command("-L", socket, "capture-pane", "-p", "-J", "-t", socket).CombinedOutput()
		return err == nil && strings.Contains(string(output), "FLEET_LABEL"), string(output)
	})

	snapshot, err := gatherer.Gather(ctx)
	if err != nil {
		t.Fatalf("Gather() error = %v", err)
	}
	if len(snapshot.Renames) != 1 {
		t.Fatalf("Gather() planned %#v, want one claude rename", snapshot.Renames)
	}
	rename := snapshot.Renames[0]
	if rename.TargetName != "FLEET_LABEL" {
		t.Fatalf("target name = %q, want FLEET_LABEL", rename.TargetName)
	}
	if err := tmux.RenameWindow(ctx, rename); err != nil {
		t.Fatalf("RenameWindow() error = %v", err)
	}

	output, err := jail.command(
		"-L", socket, "list-windows", "-F", "#{window_name}",
	).Output()
	if err != nil {
		t.Fatalf("read back the window name: %v", err)
	}
	if got := strings.TrimSpace(string(output)); got != "FLEET_LABEL" {
		t.Fatalf("window name = %q, want FLEET_LABEL", got)
	}

	// Converged: a second pass has nothing left to do, so the picker does not
	// rename the same window on every refresh.
	snapshot, err = gatherer.Gather(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Renames) != 0 {
		t.Fatalf("a converged window was renamed again: %#v", snapshot.Renames)
	}
	comparePaneScreens(t, jail)
}

// comparePaneScreens holds paneScreens to TmuxProbe's own answers on real
// servers: a chat with a second pane, a server whose session is not the chat's,
// and a server that died.
func comparePaneScreens(t *testing.T, jail *tmuxJail) {
	t.Helper()
	const chat, squatter = "cc-1800000002-42-2", "cc-1800000003-42-3"
	run := func(arguments ...string) {
		t.Helper()
		if output, err := jail.command(arguments...).CombinedOutput(); err != nil {
			t.Fatalf("tmux %v: %v: %s", arguments, err, output)
		}
	}
	for socket, session := range map[string]string{chat: chat, squatter: "someone-else"} {
		run("-f", "/dev/null", "-L", socket, "new-session", "-d", "-s", session, "-n", "chat",
			"printf 'pfm-screen %%9\\n🔖 "+socket+" │\\n\\n'; "+testwait.Hold)
		jail.sockets = append(jail.sockets, socket)
	}
	run("-L", chat, "split-window", "-d", "-t", chat, "printf SECOND; "+testwait.Hold)
	probe, ctx := TmuxProbe{TmuxTmpDir: jail.root}, context.Background()
	for _, tc := range []struct {
		socket string
		panes  map[string]string // pane id to a word of its screen
		held   []string          // the panes whose screen the listing brought back
	}{
		{chat, map[string]string{"%0": "🔖 " + chat, "%1": "SECOND"}, []string{"%0"}},
		{squatter, map[string]string{"%0": "🔖 " + squatter}, nil},
	} {
		for pane, word := range tc.panes {
			testwait.Until(t, tc.socket+" "+pane+" to paint "+word, func() (bool, string) {
				screen, err := probe.CapturePane(ctx, tc.socket, pane)
				return err == nil && strings.Contains(screen, word), screen
			})
		}
		// The shell execs the hold after it paints: until then the pane's command differs between two listings.
		testwait.Until(t, tc.socket+" panes to run the hold", func() (bool, string) {
			panes, err := probe.ListPanes(ctx, tc.socket)
			held := err == nil &&
				!slices.ContainsFunc(panes, func(p ProbePane) bool { return p.CurrentCommand != "tail" })
			return held, fmt.Sprintf("%+v, %v", panes, err)
		})
		screens := newPaneScreens(probe)
		got, err := screens.ListPanes(ctx, tc.socket)
		want, wantErr := probe.ListPanes(ctx, tc.socket)
		if err != nil || wantErr != nil || len(want) != len(tc.panes) || !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: ListPanes = %+v, %v; want %+v, %v", tc.socket, got, err, want, wantErr)
		}
		var held []string
		for key := range screens.screens {
			held = append(held, strings.TrimPrefix(key, tc.socket+"\x00"))
		}
		if !slices.Equal(held, tc.held) {
			t.Fatalf("%s: the listing read the screens of %q, want %q", tc.socket, held, tc.held)
		}
		for pane := range tc.panes {
			got, err := screens.CapturePane(ctx, tc.socket, pane)
			want, wantErr := probe.CapturePane(ctx, tc.socket, pane)
			if err != nil || wantErr != nil || got != want {
				t.Fatalf("%s %s: CapturePane = %q, %v; want %q, %v", tc.socket, pane, got, err, want, wantErr)
			}
		}
	}
	if err := jail.killServer(chat); err != nil {
		t.Fatal(err)
	}
	if panes, err := newPaneScreens(probe).ListPanes(ctx, chat); !errors.Is(err, ErrServerGone) || panes != nil {
		t.Fatalf("a dead server = %+v, %v; want %v", panes, err, ErrServerGone)
	}
}
