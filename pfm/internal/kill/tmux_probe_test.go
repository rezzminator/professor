package kill

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testwait"
	pfmtmux "github.com/rezzminator/professor/pfm/internal/tmux"
)

// TestPaneExistsReportsAnUnresponsiveServer: the kill grace window's probe of a
// server that does not answer is gather's unresponsive verdict within its bound,
// never a hang and never "gone".
func TestPaneExistsReportsAnUnresponsiveServer(t *testing.T) {
	fake := clock.NewFake(time.Unix(0, 0))
	ctx := gather.WithProbeClock(
		pfmtmux.WithClientRunner(context.Background(), testjail.HungTmuxRunner(1)), fake,
	)
	socket := t.TempDir() + "/cc-hung"
	var exists bool
	var err error
	testwait.Drive(t, "PaneExists to give up at the probe bound", fake, func() {
		exists, err = TmuxKiller{Binary: "tmux"}.PaneExists(ctx, socket, "%0")
	})
	if !errors.Is(err, gather.ErrServerUnresponsive) {
		t.Fatalf("PaneExists() over an unresponsive server = %v, %v; want ErrServerUnresponsive", exists, err)
	}
}

// TestPanesByTTYReportsAnUnresponsiveServer: the viewport join's read of a
// bunker that does not answer is gather's bounded unresponsive verdict — the
// one pane read — never a wait on the server and never "no viewports".
func TestPanesByTTYReportsAnUnresponsiveServer(t *testing.T) {
	t.Setenv("TMUX_TMPDIR", t.TempDir())
	fake := clock.NewFake(time.Unix(0, 0))
	ctx := gather.WithProbeClock(
		pfmtmux.WithClientRunner(context.Background(), testjail.HungTmuxRunner(1)), fake,
	)
	bunker := t.TempDir() + "/bunker"
	var panes map[string]string
	var err error
	testwait.Drive(t, "PanesByTTY to give up at the probe bound", fake, func() {
		panes, err = TmuxKiller{Binary: "tmux"}.PanesByTTY(ctx, bunker)
	})
	if !errors.Is(err, gather.ErrServerUnresponsive) {
		t.Fatalf("PanesByTTY() over an unresponsive server = %v, %v; want ErrServerUnresponsive", panes, err)
	}
}
