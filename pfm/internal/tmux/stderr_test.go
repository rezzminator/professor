package tmux

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/obs"
)

// TestExecRunErrorCarriesTmuxStderr: a failed Run names tmux's own reason —
// the trimmed tail of what the client wrote to stderr joined to the exit —
// while the error stays an *ExitError, the record keeps only the shape, and a
// caller that set its own Stderr gets every byte there and the bare exit.
func TestExecRunErrorCarriesTmuxStderr(t *testing.T) {
	long := strings.Repeat("x", 4096) + "tail\n"
	for _, tc := range []struct {
		name       string
		stderr     string
		exit       int
		ownStderr  bool
		wantErr    string // "" is a nil error
		wantCaller string
	}{
		{
			"tmux names the pane it could not find", "can't find pane: %3\n", 1, false,
			"exit status 1: can't find pane: %3", "",
		},
		{"tmux exits with nothing on stderr", "", 1, false, "exit status 1", ""},
		{"tmux exits with only blank stderr", " \n", 1, false, "exit status 1", ""},
		{
			"stderr past the bound keeps its last 4096 bytes", long, 1, false,
			"exit status 1: " + strings.Repeat("x", 4091) + "tail", "",
		},
		{"stderr on a clean exit", "warning\n", 0, false, "", ""},
		{
			"the caller set its own Stderr", "can't find pane: %3\n", 1, true,
			"exit status 1", "can't find pane: %3\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, recorder := obs.Test(t)
			runner := answeringTmux(func(context.Context) (deps.RunResult, error) {
				return deps.RunResult{Stderr: []byte(tc.stderr), ExitCode: tc.exit}, nil
			})
			command := Exec(WithClientRunner(ctx, runner), Binary, "/sockets/cc-1", "respawn-pane", "-t", "%3")
			var own bytes.Buffer
			if tc.ownStderr {
				command.Stderr = &own
			}
			err := command.Run()
			gotErr := ""
			if err != nil {
				gotErr = err.Error()
			}
			if gotErr != tc.wantErr || own.String() != tc.wantCaller {
				t.Fatalf("Run() = %q, caller's Stderr %q; want %q, %q",
					gotErr, own.String(), tc.wantErr, tc.wantCaller)
			}
			var exit *ExitError
			if tc.exit != 0 && (!errors.As(err, &exit) || exit.Code != tc.exit) {
				t.Fatalf("errors.As(%v, *ExitError) lost the exit %d", err, tc.exit)
			}
			errField, _ := oneRecord(t, recorder).Field(obs.FieldErr)
			if tc.exit != 0 && errField != "exit status 1" {
				t.Fatalf(
					"record err = %v, want \"exit status 1\", the shape without stderr: %s",
					errField,
					recorder.Raw(),
				)
			}
		})
	}
}
