package agentopen

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testwait"
	pfmtmux "github.com/rezzminator/professor/pfm/internal/tmux"
)

// TestSocketForPIDReportsAnUnresponsiveServer: a Claude server that does not
// answer may be the one running the agent, so the search reports it within
// gather's bound — never a hang, and never "no socket holds this pid".
func TestSocketForPIDReportsAnUnresponsiveServer(t *testing.T) {
	t.Setenv("TMUX_TMPDIR", t.TempDir())
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "cc-1800000000-1-1"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	fake := clock.NewFake(time.Unix(0, 0))
	ctx := gather.WithProbeClock(
		pfmtmux.WithClientRunner(context.Background(), testjail.HungTmuxRunner(1)), fake,
	)
	var socket string
	var err error
	testwait.Drive(t, "SocketForPID to give up at the probe bound", fake, func() {
		socket, err = RealTmux{Binary: "tmux", Dir: dir}.SocketForPID(ctx, 42)
	})
	if !errors.Is(err, gather.ErrServerUnresponsive) {
		t.Fatalf("SocketForPID() over an unresponsive server = %q, %v; want ErrServerUnresponsive", socket, err)
	}
}
