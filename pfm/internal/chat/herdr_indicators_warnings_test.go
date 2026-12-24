package chat

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/compose"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// A chat whose tmux server does not run has ended: one INFO row. Every other tmux failure stays an error.
func TestHerdrTabProviderNamesAnEndedChatAsInfo(t *testing.T) {
	gone := fmt.Errorf("read tab client generation: %w: /tmp/s1", gather.ErrServerGone)
	for _, row := range []struct {
		err   error
		ended bool
	}{
		{gone, true},
		{errors.New("list tab tmux clients: exit status 1: error connecting to /tmp/s1 (Permission denied)"), false},
		{errors.New("read tab client generation: exit status 1: can't find session: Chat"), false},
		{errors.New("read tab client generation: exit status 1"), false},
		{fmt.Errorf("read tab client generation: %w: /tmp/s1", gather.ErrServerUnresponsive), false},
		{errors.Join(gone, errors.New("open /tmp/s1: permission denied")), false},
		{fmt.Errorf("read tab client generation: %w", context.Canceled), true},
		{errors.Join(context.Canceled, errors.New("open /tmp/s1: permission denied")), false},
	} {
		errorRows, infoRows := &bytes.Buffer{}, &bytes.Buffer{}
		provider := herdrTabProvider{
			scan: func(context.Context) (FleetScan, error) {
				return FleetScan{Rows: []compose.Row{{ID: "s1", Name: "Chat", Kind: compose.LiveClaude}}}, nil
			},
			inspect: func(context.Context, headless.Chat, time.Time) (headless.Status, error) {
				return headless.Status{State: "idle"}, nil
			},
			views: func(context.Context, headless.Chat, string) ([]herdr.TabDecoration, error) {
				return nil, row.err
			},
			mode: func() (string, error) { return "emoji", nil },
			warn: &tickWarnings{out: errorRows, info: infoRows},
		}
		for range 2 { // two ticks, one row
			if _, err := provider.tabs(context.Background(), "endpoint", true); err != nil {
				t.Fatal(err)
			}
		}
		want, silent := errorRows, infoRows
		if row.ended {
			want, silent = infoRows, errorRows
		}
		if want.String() != "Herdr tab status of s1: "+row.err.Error()+"\n" || silent.Len() != 0 {
			t.Fatalf("views failure %v: errors=%q info=%q", row.err, errorRows, infoRows)
		}
	}
}

// The server ending under a painted tab's proof leaves it unowned with one INFO row; any other failure stays one.
func TestHerdrTabProofOfAnEndedChatIsNoError(t *testing.T) {
	focused := false
	panes := []herdr.TabPane{{
		Pane: "w1:p1", Terminal: "term1", Tab: "w1:t1", Workspace: "w1", Focused: &focused,
		Session: []byte(`{"source":"pfm","agent":"claude","kind":"id","value":"s1"}`),
	}}
	var readErr error
	warnings, ended := &bytes.Buffer{}, &bytes.Buffer{}
	reader := tabViewReader{
		runtime: &config.Runtime{Paths: paths.Values{TmuxDir: "/fixture/tmux"}},
		tmux: func(_ context.Context, _ string, args ...string) (string, error) {
			if args[0] == "list-clients" {
				return "10", nil
			}
			return "", readErr
		},
		resolve: func(context.Context, int) (herdr.Location, bool, error) {
			return herdr.Location{Socket: "endpoint", Pane: "w1:p1", Terminal: "term1"}, true, nil
		},
		warn:      warnings,
		lifecycle: ended,
	}
	target := headless.Chat{ID: "s1", Live: true, Socket: "tmux", Session: "Chat"}
	got, err := reader.views(context.Background(), target, "endpoint", panes)
	if err != nil || len(got) != 1 {
		t.Fatalf("views=%+v err=%v", got, err)
	}
	readErr = fmt.Errorf("tmux show-options: %w", gather.ErrServerGone)
	if valid, err := got[0].Validate(context.Background()); err != nil || valid || warnings.Len() != 0 ||
		ended.String() != "Herdr tab status of s1: read tab client generation: tmux show-options: no tmux server on socket\n" {
		t.Fatalf("gone server valid=%t err=%v warnings=%q info=%q", valid, err, warnings, ended)
	}
	readErr = errors.New("permission denied")
	if valid, err := got[0].Validate(context.Background()); valid || !errors.Is(err, readErr) {
		t.Fatalf("denied read valid=%t err=%v", valid, err)
	}

	// A client's Herdr lookup the shutdown cancels is an INFO row; any other failure of it stays an error row.
	for _, row := range []struct {
		err      error
		shutdown bool
	}{
		{context.Canceled, true},
		{context.DeadlineExceeded, false},
		{errors.New("refused"), false},
	} {
		warnings.Reset()
		ended.Reset()
		readErr = nil
		reader.resolve = func(context.Context, int) (herdr.Location, bool, error) {
			return herdr.Location{}, false, row.err
		}
		got, err := reader.views(context.Background(), target, "endpoint", panes)
		want, silent := warnings, ended
		if row.shutdown {
			want, silent = ended, warnings
		}
		if err != nil || len(got) != 0 || silent.Len() != 0 ||
			want.String() != "Herdr tab client 10 of s1 skipped: "+row.err.Error()+"\n" {
			t.Fatalf("lookup %v: views=%+v err=%v warnings=%q info=%q", row.err, got, err, warnings, ended)
		}
	}
}
