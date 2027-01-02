package hookentry

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"runtime"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// hookFixture is one member of a merged run: what its command alone answers.
type hookFixture struct {
	matcher, stdout, stderr, panics string
	code                            int
	async, hangs                    bool
}

// runHookEvent answers payload with members m0, m1, … as the event's jobs; a
// hanging member is left at the deadline once every other one has answered.
func runHookEvent(t *testing.T, event, payload string, members []hookFixture) (code int, stdout, stderr string) {
	t.Helper()
	jobs := make([]claudelaunch.Hook, 0, len(members)+1)
	byName := map[string]hookFixture{}
	hung := 0
	for i, member := range members {
		name := "m" + string(rune('0'+i))
		byName[name] = member
		if member.hangs {
			hung++
		}
		jobs = append(jobs, claudelaunch.Hook{
			Event: event, Matcher: member.matcher, Command: "/bin/pfm " + name, Name: name, Async: member.async,
		})
	}
	jobs = append(jobs, claudelaunch.Hook{Event: "AnotherEvent", Command: "/bin/pfm another", Name: "another"})
	release := make(chan struct{})
	timing := clock.NewFake(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	answered := make(chan struct{})
	var out, warned bytes.Buffer
	go func() {
		defer close(answered)
		code = hookEventWith(timing, jobs, event, strings.NewReader(payload), &out, &warned,
			func(argv []string, stdin io.Reader, stdout, stderr io.Writer) int {
				member, known := byName[argv[0]]
				if !known || member.async {
					t.Errorf("job %q ran, want only the synchronous jobs of %s", argv[0], event)
				}
				if got, err := io.ReadAll(stdin); err != nil || string(got) != payload {
					t.Errorf("job %q read %q, %v, want the whole payload %q", argv[0], got, err, payload)
				}
				_, _ = io.WriteString(stdout, member.stdout)
				_, _ = io.WriteString(stderr, member.stderr)
				if member.hangs {
					<-release
				}
				if member.panics != "" {
					panic(member.panics)
				}
				return member.code
			})
	}()
	if hung != 0 {
		testwait.Until(t, "the merged run to give its answer at the deadline", func() (bool, string) {
			// Only once the hung members alone are still in flight: a member
			// that returns has its answer stored before the deadline fires.
			stacks := make([]byte, 1<<20)
			stacks = stacks[:runtime.Stack(stacks, true)]
			if running := strings.Count(
				string(stacks),
				"created by github.com/rezzminator/professor/pfm/internal/hookentry.startHookJob",
			); running != hung {
				return false, fmt.Sprintf("%d members still running, want %d", running, hung)
			}
			timing.Advance(eventDeadline(event))
			select {
			case <-answered:
				return true, ""
			default:
				return false, "still waiting"
			}
		})
	}
	<-answered
	close(release)
	return code, out.String(), warned.String()
}

// A crashed Go process exits 2, which Claude Code reads as a block: a panicking
// member blocks as its own command did and names itself.
func TestHookEventBlocksOnAPanickingMember(t *testing.T) {
	code, stdout, stderr := runHookEvent(t, "PreToolUse", `{"tool_name":"Bash"}`, []hookFixture{{panics: "boom"}, {}})
	if first, _, _ := strings.Cut(stderr, "\n"); code != 2 || stdout != "" || first != "pfm hook m0: panic: boom" {
		t.Fatalf("answer = %d %q %q, want exit 2 naming m0's panic", code, stdout, stderr)
	}
}

func TestHookEventNamesWhatItCannotRun(t *testing.T) {
	never := func([]string, io.Reader, io.Writer, io.Writer) int { t.Error("a job ran"); return 0 }
	broken := iotest.ErrReader(errors.New("pipe gone"))
	for _, tc := range []struct {
		args   []string
		stdin  io.Reader
		code   int
		stderr string
	}{
		{nil, strings.NewReader(""), 1, "usage: pfm internal hook-event <event> < hook-payload.json\n"},
		{
			[]string{"NoSuchEvent"},
			strings.NewReader("{}"), 1,
			"pfm internal hook-event: no synchronous pfm hook on event \"NoSuchEvent\"\n",
		},
		{
			[]string{"PreToolUse"},
			broken, 0,
			"pfm internal hook-event PreToolUse: read hook payload (fail-open): pipe gone\n",
		},
	} {
		var stdout, stderr bytes.Buffer
		code := HookEvent(clock.NewFake(time.Unix(0, 0)), tc.args, tc.stdin, &stdout, &stderr, never)
		if code != tc.code || stdout.Len() != 0 || stderr.String() != tc.stderr {
			t.Errorf(
				"%v = %d %q %q, want %d, no stdout, %q",
				tc.args,
				code,
				stdout.String(),
				stderr.String(),
				tc.code,
				tc.stderr,
			)
		}
	}
}

// A panic in one command unwinds through its record with the code the crashed
// process exits with, never a pass.
func TestJobRecordsAPanicAsABlock(t *testing.T) {
	_, recorder := obs.Test(t)
	entries := HookEntries{Internal: func([]string, io.Reader, io.Writer, io.Writer) int { panic("boom") }}
	func() {
		defer func() { _ = recover() }()
		entries.Job([]string{internalCommand, "store-guard"}, strings.NewReader(""), io.Discard, io.Discard)
	}()
	records := recorder.Records()
	if len(records) != 1 {
		t.Fatalf("records = %d, want 1: %s", len(records), recorder.Raw())
	}
	if exit, _ := records[0].Field(obs.FieldExit); exit != float64(hookBlockCode) {
		t.Fatalf("recorded exit = %v, want %d: %s", exit, hookBlockCode, recorder.Raw())
	}
}
