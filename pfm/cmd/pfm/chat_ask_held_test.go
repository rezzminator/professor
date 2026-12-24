package main

import (
	"bytes"
	"fmt"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/headless"
)

func TestReportTurnTellsAHeldStartFromASlowAnswer(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code int
		want string
	}{
		{
			fmt.Errorf("%w: held at a dialog", headless.ErrStartHeld), 6,
			"pfm chat run: the chat cannot start: held at a dialog\n",
		},
		{
			fmt.Errorf("%w: pane w1", headless.ErrTrustDialog), 6,
			"pfm chat run: blocked at Claude Code's folder-trust dialog: pane w1\n",
		},
		{
			headless.ErrAwaitTimeout, 5,
			"pfm chat run: w is still working after 9s — the message was delivered, the answer is not in yet\n",
		},
	} {
		var stdout, stderr bytes.Buffer
		code := reportTurn(headless.Turn{}, tc.err, "run", "w", 9*time.Second, false, &stdout, &stderr)
		if code != tc.code || stderr.String() != tc.want || stdout.Len() != 0 {
			t.Errorf(
				"reportTurn(%v) = %d, %q, %q; want %d, %q",
				tc.err,
				code,
				stdout.String(),
				stderr.String(),
				tc.code,
				tc.want,
			)
		}
	}
}
