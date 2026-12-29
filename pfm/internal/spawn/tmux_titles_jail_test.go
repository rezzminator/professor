//go:build jail

package spawn

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// pfm takes over a host-level surface when it sets the title options, so the
// takeover has to be a decision the host can make. These fixtures run a real
// tmux server — in a private socket directory, never the fleet's — and read
// the options back.

// adoptedServer is a server started for one chat, its window called by its address, and adopted as chat on tmux.
func adoptedServer(t *testing.T, titles *pfmconfig.TmuxTitles, chat ChatServer) string {
	t.Helper()
	dir := testjail.ShortRoot(t)
	socketPath := filepath.Join(dir, chat.Socket)
	// /dev/null keeps the HOST's ~/.tmux.conf out of the assertion: it may set
	// set-titles itself, and the question here is what pfm applied.
	showOption(t, socketPath, "-f", os.DevNull, "new-session", "-d", "-s", "crosschat", "-n", "a1b2c3", testwait.Hold)
	t.Cleanup(func() {
		kill := exec.Command("tmux", "-S", socketPath, "kill-server")
		kill.Env = append(os.Environ(), "TMUX=")
		_ = kill.Run() // a server that ended is the wanted state
	})
	chat.Width, chat.Height = 180, 45
	tmux := TmuxAdopter{TmuxDir: dir, Titles: titles}
	if err := tmux.AdoptServer(context.Background(), chat, "%0"); err != nil {
		t.Fatalf("adopt the chat's server: %v", err)
	}
	return socketPath
}

func showOption(t *testing.T, socketPath string, arguments ...string) string {
	t.Helper()
	command := exec.Command("tmux", append([]string{"-S", socketPath}, arguments...)...)
	command.Env = append(os.Environ(), "TMUX=")
	output, err := command.Output()
	if err != nil {
		t.Fatalf("tmux %s: %v", strings.Join(arguments, " "), err)
	}
	return strings.TrimSpace(string(output))
}

func TestSpawnAppliesTheTitleOptionsWhenPfmOwnsThem(t *testing.T) {
	testjail.TmuxServer(t)
	titles := pfmconfig.DefaultTmuxTitles()
	socketPath := adoptedServer(t, &titles, ChatServer{Socket: "probe-cc-1800000011-1-1", Unnamed: "Claude"})
	if got := showOption(t, socketPath, "show-options", "-g", "set-titles"); got != "set-titles on" {
		t.Fatalf("set-titles = %q, want on", got)
	}
	want := `set-titles-string "` + pfmconfig.TmuxTitlesString + `"`
	if got := showOption(t, socketPath, "show-options", "-g", "set-titles-string"); got != want {
		t.Fatalf("set-titles-string = %q, want %q", got, want)
	}
}

// The host owns the title: pfm sets NEITHER option, so whatever the host put on
// the outer pty before tmux started still stands.
func TestSpawnLeavesTheHostsTitleAloneWhenTitlesAreDisabled(t *testing.T) {
	testjail.TmuxServer(t)
	socketPath := adoptedServer(
		t,
		&pfmconfig.TmuxTitles{Enabled: false},
		ChatServer{Socket: "probe-cc-1800000012-1-1", Unnamed: "Claude"},
	)
	if got := showOption(t, socketPath, "show-options", "-g", "set-titles"); got != "set-titles off" {
		t.Fatalf("set-titles = %q, want tmux's own default off", got)
	}
	got := showOption(t, socketPath, "show-options", "-g", "set-titles-string")
	if strings.Contains(got, pfmconfig.TmuxTitlesString) {
		t.Fatalf("set-titles-string = %q, want the host's own value untouched", got)
	}
	// The window name is the fleet's DNS record either way: automatic-rename
	// is never gated by the title policy.
	if got := showOption(
		t,
		socketPath,
		"show-window-options",
		"-g",
		"automatic-rename",
	); got != "automatic-rename off" {
		t.Fatalf("automatic-rename = %q, want off regardless of the title policy", got)
	}
}

// A client built without a machine config keeps today's behaviour rather than
// silently handing the title to the host.
func TestSpawnWithoutAConfigStillOwnsTheTitle(t *testing.T) {
	testjail.TmuxServer(t)
	socketPath := adoptedServer(t, nil, ChatServer{Socket: "probe-cc-1800000013-1-1", Unnamed: "Claude"})
	if got := showOption(t, socketPath, "show-options", "-g", "set-titles"); got != "set-titles on" {
		t.Fatalf("set-titles = %q, want on for a nil policy", got)
	}
}

// An adopted chat carries its exact name in @pfm_chat_name, a clipped form as its window's; a name no user chose
// is also @pfm_chat_name_auto. An unnamed chat carries neither, its window the engine's name, never the address
// its server was started with.
func TestAdoptedServerWearsTheChatsName(t *testing.T) {
	testjail.TmuxServer(t)
	exact := "HerDer_Ultimate_Integration; with \"quotes\" and 界 " + strings.Repeat("x", 40) + ";"
	for _, test := range []struct{ chat, want ChatServer }{
		{
			chat: ChatServer{Socket: "probe-cc-1800000015-1-1", ChatName: exact, Unnamed: "Claude"},
			want: ChatServer{ChatName: exact, Unnamed: WindowName(exact)},
		},
		{chat: ChatServer{Socket: "probe-cc-1800000016-1-1", Unnamed: "Claude"}, want: ChatServer{Unnamed: "Claude"}},
		{
			chat: ChatServer{
				Socket: "probe-cc-1800000017-1-1", ChatName: "Pool name;", ChatNameAutomatic: true, Unnamed: "Claude",
			},
			want: ChatServer{ChatName: "Pool name;", ChatNameAutomatic: true, Unnamed: "Pool name;"},
		},
	} {
		socketPath, session := adoptedServer(t, nil, test.chat), test.chat.Socket
		automatic := showOption(t, socketPath, "show-options", "-qv", "-t", session, "@pfm_chat_name_auto")
		got := ChatServer{
			ChatName:          showOption(t, socketPath, "show-options", "-qv", "-t", session, "@pfm_chat_name"),
			ChatNameAutomatic: automatic != "" && automatic == test.chat.ChatName,
			Unnamed:           showOption(t, socketPath, "display-message", "-p", "-t", session, "#{window_name}"),
		}
		if got != test.want {
			t.Errorf("%s wears %+v, want %+v", session, got, test.want)
		}
	}
}

// A tied chat ends with the terminal that shows it, never before one does.
func TestATiedServerEndsWithItsTerminal(t *testing.T) {
	testjail.TmuxServer(t)
	chat := ChatServer{Socket: "probe-cc-1800000018-1-1", Unnamed: "Claude", Tied: true}
	socketPath := adoptedServer(t, nil, chat)
	outer := filepath.Join(filepath.Dir(socketPath), "outer")
	showOption(t, outer, "-f", os.DevNull, "new-session", "-d",
		"env TMUX= tmux -S "+socketPath+" attach -t "+chat.Socket)
	t.Cleanup(func() {
		kill := exec.Command("tmux", "-S", outer, "kill-server")
		kill.Env = append(os.Environ(), "TMUX=")
		_ = kill.Run() // killed below already
	})
	testwait.Until(t, "the chat to be tied to the terminal showing it", func() (bool, string) {
		got := showOption(t, socketPath, "show-options", "-qv", "-t", chat.Socket, "destroy-unattached")
		return got == "on", got
	})
	showOption(t, outer, "kill-server")
	testwait.Until(t, "the chat to end with its terminal", func() (bool, string) {
		command := exec.Command("tmux", "-S", socketPath, "list-sessions")
		command.Env = append(os.Environ(), "TMUX=")
		output, err := command.CombinedOutput()
		return err != nil, string(output)
	})
}
