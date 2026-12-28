package obs

import (
	"bytes"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"
)

// One comp=hooks record per dispatched subcommand, the decision read from the
// hook's own JSON answer, and its stdout still reaching the caller whole.
func TestHookRecordsNameDecisionReasonAndDuration(t *testing.T) {
	ctx, recorder := Test(t)
	var stdout bytes.Buffer
	tee, _, finish := Hook(ctx, "exit-intercept", &stdout, &bytes.Buffer{})
	answer := `{"decision":"block","reason":"another reload is in flight"}` + "\n"
	if _, err := tee.Write([]byte(answer)); err != nil {
		t.Fatal(err)
	}
	finish(0)
	if stdout.String() != answer {
		t.Fatalf("the hook's stdout did not reach the caller: %q", stdout.String())
	}
	wantRecord(t, onlyRecord(t, recorder), "hooks.run", slog.LevelInfo, fields{
		FieldComp: "hooks", "hook": "exit-intercept", "decision": "block",
		"reason": "another reload is in flight", FieldExit: float64(0), FieldDur: logged,
	})
}

// No JSON answer: the exit code decides (0 allow, 2 block, else error at
// ERROR); Claude Code's PreToolUse permission shape is read too.
func TestHookDecisionFromExitCodeAndPermissionShape(t *testing.T) {
	ctx, recorder := Test(t)
	_, _, finish := Hook(ctx, "launch", &bytes.Buffer{}, &bytes.Buffer{})
	finish(0)
	_, _, finish = Hook(ctx, "clear-kill", &bytes.Buffer{}, &bytes.Buffer{})
	finish(2)
	_, complaint, finish := Hook(ctx, "then", &bytes.Buffer{}, &bytes.Buffer{})
	_, _ = complaint.Write([]byte("probe ended terminal\n  then: retirement unconfirmed  \n\n"))
	finish(1)
	tee, _, finish := Hook(ctx, "store-guard", &bytes.Buffer{}, &bytes.Buffer{})
	_, _ = tee.Write([]byte(`{"hookSpecificOutput":{"hookEventName":"PreToolUse",` +
		`"permissionDecision":"deny","permissionDecisionReason":"denied by policy"}}`))
	finish(0)
	held := records(t, recorder, 4)
	wantFields(t, held[0], fields{"decision": "allow", "reason": nil})
	wantRecord(t, held[1], "hooks.run", slog.LevelInfo, fields{"decision": "block"})
	wantRecord(t, held[2], "hooks.run", slog.LevelError,
		fields{"decision": "error", "reason": "then: retirement unconfirmed"})
	wantFields(t, held[3], fields{"decision": "deny", "reason": "denied by policy"})
}

// A hangup of a native lifetime owner and the source daemon's handover are
// INFO; the same codes from another hook, and its own failure, stay errors.
func TestHookPlannedExitIsNoFailure(t *testing.T) {
	for _, test := range []struct {
		name     string
		exit     int
		decision string
		level    slog.Level
	}{
		{"seat-host", 129, "interrupted", slog.LevelInfo},
		{"claude-launch", 129, "interrupted", slog.LevelInfo},
		{"launch", 129, "interrupted", slog.LevelInfo},
		{"then", 129, "error", slog.LevelError},
		{"statusline-source", 75, "replaced", slog.LevelInfo},
		{"statusline-source", 1, "error", slog.LevelError},
		{"chat-memory", 75, "replaced", slog.LevelInfo},
		{"then", 75, "error", slog.LevelError},
	} {
		t.Run(fmt.Sprintf("%s exits %d", test.name, test.exit), func(t *testing.T) {
			ctx, recorder := Test(t)
			_, complaint, finish := Hook(ctx, test.name, &bytes.Buffer{}, &bytes.Buffer{})
			if _, err := complaint.Write([]byte("why it left\n")); err != nil {
				t.Fatal(err)
			}
			finish(test.exit)
			want := fields{FieldExit: float64(test.exit), "decision": test.decision}
			if test.decision != "interrupted" {
				want["reason"] = "why it left"
			}
			wantRecord(t, recorder.Records()[0], "hooks.run", test.level, want)
		})
	}
}

// A stream past the capture cap passes through whole; non-JSON stdout yields no
// reason, never a fragment of output.
func TestHookCapturesOnlyAHeadOfStdout(t *testing.T) {
	ctx, recorder := Test(t)
	var stdout bytes.Buffer
	tee, _, finish := Hook(ctx, "statusline", &stdout, &bytes.Buffer{})
	big := strings.Repeat("render PLANTED-LINE\n", 1000)
	if _, err := tee.Write([]byte(big)); err != nil {
		t.Fatal(err)
	}
	finish(0)
	if stdout.Len() != len(big) {
		t.Fatalf("passed through %d bytes, want %d", stdout.Len(), len(big))
	}
	keys := make([]string, 0, 8)
	for key := range recorder.Records()[0].Fields {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	if got, want := strings.Join(keys, " "), "comp decision dur_ms exit hook level msg ts"; got != want {
		t.Fatalf("record fields = %q, want %q", got, want)
	}
}
