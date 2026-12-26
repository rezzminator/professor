package action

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

// hungServer is a context whose tmux server never answers a pane read, its
// probe bound timed on the returned clock: testwait.Drive fires it.
func hungServer() (context.Context, *clock.Fake) {
	fake := clock.NewFake(time.Unix(0, 0))
	return gather.WithProbeClock(
		pfmtmux.WithClientRunner(context.Background(), testjail.HungTmuxRunner(1)), fake,
	), fake
}

// TestListPanesReportsAnUnresponsiveServer: the executor's pane list is the
// one bounded pane read, so a hung server is ErrServerUnresponsive within
// gather's bound, never an empty server.
func TestListPanesReportsAnUnresponsiveServer(t *testing.T) {
	root := jailAction(t)
	ctx, fake := hungServer()
	var panes []ActionPane
	var err error
	testwait.Drive(t, "ListPanes to give up at the probe bound", fake, func() {
		panes, err = TmuxExecutor{Binary: "tmux", TmuxDir: root}.ListPanes(ctx, "cc-hung-1-1")
	})
	if !errors.Is(err, gather.ErrServerUnresponsive) {
		t.Fatalf("ListPanes() over an unresponsive server = %v, %v; want ErrServerUnresponsive", panes, err)
	}
}
