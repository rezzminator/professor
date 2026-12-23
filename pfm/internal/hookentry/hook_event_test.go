package hookentry

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/clock"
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
	hanging := false
	for i, member := range members {
		name := "m" + string(rune('0'+i))
		byName[name] = member
		hanging = hanging || member.hangs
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
	if hanging {
		testwait.Until(t, "the merged run to give its answer at the deadline", func() (bool, string) {
			timing.Advance(hookEventDeadline)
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
