//go:build jail

package gather

import (
	"context"
	"errors"
	"maps"
	"os/exec"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// One read answers what a read of each name answers: a value, an empty value
// and tmux's own default present, an unset option absent; a dead server is an
// error, never every option unset.
func TestShowGlobalOptionsAnswersEachNameAsItsOwnReadDoes(t *testing.T) {
	testjail.TmuxServer(t)
	ctx := context.Background()
	directory := testjail.ShortRoot(t)
	const socket = "cc-1800000011-51-1"
	client := TmuxProbe{TmuxDir: directory}
	if output, err := exec.Command("tmux", "-f", "/dev/null", "-S", client.socketPath(socket),
		"new-session", "-d", "-s", "chat", testwait.Hold).CombinedOutput(); err != nil {
		t.Fatalf("start tmux: %v: %s", err, output)
	}
	t.Cleanup(func() { _ = exec.Command("tmux", "-S", client.socketPath(socket), "kill-server").Run() })
	if err := client.ApplyGlobalOptions(ctx, socket, [][]string{
		{"set-option", "-g", "@empty", ""},
		{"set-option", "-g", "@ends", "value;"},
		{"set-option", "-g", "@format", "#{?#{==:#{@state},done},fg=red;,\"it's\" $x}"},
		{"set-option", "-g", "status-style", "bg=red"},
	}); err != nil {
		t.Fatal(err)
	}
	names := []string{"@empty", "@ends", "@format", "@unset", "status-style", "mode-style"}
	got, err := client.ShowGlobalOptions(ctx, socket, names)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"@empty": "", "@ends": "value;", "status-style": "bg=red"}
	// How tmux prints a dollar, and its default style, change with its version.
	for _, name := range []string{"@format", "mode-style"} {
		if want[name], err = client.ShowGlobalOption(ctx, socket, name); err != nil || want[name] == "" {
			t.Fatalf("%s = %q, %v; want a value", name, want[name], err)
		}
	}
	if !maps.Equal(got, want) {
		t.Fatalf("ShowGlobalOptions = %q, want %q", got, want)
	}
	if err := client.ApplyGlobalOptions(ctx, socket, [][]string{
		{
			"set-option",
			"-g",
			"@first",
			"1",
		},
		{"set-option", "-g", "no-such-option", "1"},
		{"set-option", "-g", "@after", "1"},
	}); err == nil {
		t.Fatal("an option tmux refuses applied without an error")
	}
	if got, err := client.ShowGlobalOptions(ctx, "cc-1800000011-51-2", names); !errors.Is(err, ErrServerGone) {
		t.Fatalf("read of no server = %q, %v; want ErrServerGone", got, err)
	}
}
