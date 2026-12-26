package chat

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testwait"
	pfmtmux "github.com/rezzminator/professor/pfm/internal/tmux"
)

func hungValues(t *testing.T) paths.Values {
	t.Helper()
	root := testjail.ShortRoot(t)
	values := paths.Values{
		TmuxDir: filepath.Join(root, "t"),
		SIDDir:  filepath.Join(root, "s"),
		StateDB: filepath.Join(root, "pfm.db"),
	}
	for _, dir := range []string{values.TmuxDir, values.SIDDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return values
}

// TestKillServerKeepsAnUnresponsiveServer: a kill-server that failed against a
// server that then does not answer has not ended it; reading the silence as
// "dead" removed the socket of a server that may still hold the chat.
func TestKillServerKeepsAnUnresponsiveServer(t *testing.T) {
	fake := clock.NewFake(time.Unix(0, 0))
	ctx := gather.WithProbeClock(
		pfmtmux.WithClientRunner(context.Background(), testjail.HungTmuxRunner(1)), fake,
	)
	values := hungValues(t)
	socket := "cc-hung-1-1"
	socketPath := filepath.Join(values.TmuxDir, socket)
	if err := os.WriteFile(socketPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var err error
	testwait.Drive(t, "KillServer to give up at the probe bound", fake, func() {
		err = KillServer(ctx, values, socket, "%0")
	})
	if err == nil || !strings.Contains(err.Error(), "unresponsive") {
		t.Fatalf("KillServer() over an unresponsive server = %v, want an unresponsive error", err)
	}
	if _, statErr := os.Stat(socketPath); statErr != nil {
		t.Fatalf("KillServer() removed the socket of an unresponsive server: %v", statErr)
	}
}
