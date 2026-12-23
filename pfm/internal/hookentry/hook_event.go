package hookentry

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/obs"
)

// hookEventDeadline bounds the wait for the slowest job, under the shortest
// timeout Claude Code gives a hook (30 s, a prompt's): a job still running then
// is reported and left, and the others' answers are delivered.
const hookEventDeadline = 25 * time.Second

// The events a job's matcher reads its own payload field on (hookMatchValue).
const (
	preToolUseEvent    = "PreToolUse"
	subagentStartEvent = "SubagentStart"
)

// hookBlockCode is the exit code Claude Code reads as a block, its stderr the reason.
const hookBlockCode = 2

// HookJob runs one hook by the argv its own command carries after the binary.
type HookJob func(argv []string, stdin io.Reader, stdout, stderr io.Writer) int

// HookEntries are the bodies a hook command runs by its argv after the binary:
// Internal by `internal`, Usage by the usage hook's own verb.
type HookEntries struct{ Internal, Usage HookJob }

// Run is `pfm internal {args}`: one entry inside its obs hook record, or a hook
// event, each of whose jobs keeps its own record and the shared process none.
func (entries HookEntries) Run(
	timing clock.Clock,
	args []string,
	stdin io.Reader,
	stdout, stderr io.Writer,
) int {
	if len(args) != 0 && args[0] == claudelaunch.HookEventCommand {
		return HookEvent(timing, args[1:], stdin, stdout, stderr, entries.Job)
	}
	return entries.Job(append([]string{internalCommand}, args...), stdin, stdout, stderr)
}

// Job runs one hook command inside its obs hook record.
func (entries HookEntries) Job(argv []string, stdin io.Reader, stdout, stderr io.Writer) (exitCode int) {
	entry, name, args := entries.Usage, argv[0], argv[1:]
	if name == internalCommand {
		entry, name = entries.Internal, obs.Verb(args)
	}
	stdout, stderr, finishHook := obs.Hook(context.Background(), name, stdout, stderr)
	defer func() { finishHook(exitCode) }()
	return entry(args, stdin, stdout, stderr)
}

// HookEvent is `pfm internal hook-event {event}`: every synchronous pfm hook of
// the event whose matcher takes the payload, side by side in this process, each
// on its own copy of the payload with its own output, then one answer that says
// what the separate commands said (combineAnswers). A job that fails, panics or
// outlives the deadline changes no other job's answer.
func HookEvent(
	timing clock.Clock,
	args []string,
	stdin io.Reader,
	stdout, stderr io.Writer,
	run HookJob,
) int {
	if len(args) != 1 {
		fmt.Fprintln(stderr, "usage: pfm internal hook-event <event> < hook-payload.json")
		return 1
	}
	return hookEventWith(timing, claudelaunch.HookJobs(""), args[0], stdin, stdout, stderr, run)
}

func hookEventWith(
	timing clock.Clock,
	jobs []claudelaunch.Hook,
	event string,
	stdin io.Reader,
	stdout, stderr io.Writer,
	run HookJob,
) int {
	payload, err := io.ReadAll(stdin)
	if err != nil {
		fmt.Fprintf(stderr, "pfm internal hook-event %s: read hook payload (fail-open): %v\n", event, err)
		return 0
	}
	jobs = slices.DeleteFunc(slices.Clone(jobs), func(job claudelaunch.Hook) bool {
		return job.Async || job.Event != event
	})
	known := len(jobs) != 0
	if value, readable := hookMatchValue(event, payload); readable {
		// An undecodable payload reaches every job, which reports it by its own rule.
		jobs = slices.DeleteFunc(jobs, func(job claudelaunch.Hook) bool { return !job.Selects(value) })
	}
	if !known {
		fmt.Fprintf(stderr, "pfm internal hook-event: no synchronous pfm hook on event %q\n", event)
		return 1
	}
	running := make([]*hookRun, len(jobs))
	for i, job := range jobs {
		running[i] = startHookJob(job, payload, run)
	}
	deadline := timing.After(hookEventDeadline)
	expired := false
	answers := make([]hookJobAnswer, len(jobs))
	for i, job := range running {
		if !expired {
			select {
			case <-job.done:
			case <-deadline:
				expired = true
			}
		}
		answers[i] = job.answer()
	}
	answer := combineAnswers(event, answers)
	_, _ = stderr.Write(answer.stderr)
	if _, err := stdout.Write(answer.stdout); err != nil {
		fmt.Fprintf(stderr, "pfm internal hook-event %s: write the answer: %v\n", event, err)
		return cmp.Or(answer.code, 1)
	}
	return answer.code
}

// hookMatchValue is what Claude Code matches the event's hooks on.
func hookMatchValue(event string, payload []byte) (value string, readable bool) {
	var fields struct {
		Tool   string `json:"tool_name"`
		Source string `json:"source"`
		Agent  string `json:"agent_type"`
		Reason string `json:"reason"`
	}
	if json.Unmarshal(payload, &fields) != nil {
		return "", false
	}
	switch event {
	case preToolUseEvent:
		return fields.Tool, true
	case clearNameStartEvent:
		return fields.Source, true
	case subagentStartEvent:
		return fields.Agent, true
	case "SessionEnd":
		return fields.Reason, true
	}
	return "", true
}

// hookRun is one job in flight. Its output is read under the lock, so a job the
// deadline left behind writes to no one.
type hookRun struct {
	name   string
	mu     sync.Mutex
	stdout bytes.Buffer
	stderr bytes.Buffer
	code   int
	ended  bool
	done   chan struct{}
}

type hookRunWriter struct {
	run    *hookRun
	buffer *bytes.Buffer
}

func (writer hookRunWriter) Write(data []byte) (int, error) {
	writer.run.mu.Lock()
	defer writer.run.mu.Unlock()
	return writer.buffer.Write(data)
}

func startHookJob(job claudelaunch.Hook, payload []byte, run HookJob) *hookRun {
	started := &hookRun{name: job.Name, done: make(chan struct{})}
	stdout := hookRunWriter{run: started, buffer: &started.stdout}
	stderr := hookRunWriter{run: started, buffer: &started.stderr}
	argv := strings.Fields(job.Command)[1:]
	go func() {
		defer close(started.done)
		// A crashed Go process exits 2: the crash keeps the block it had alone.
		code := hookBlockCode
		defer func() {
			if crash := recover(); crash != nil {
				fmt.Fprintf(stderr, "pfm hook %s: panic: %v\n%s", job.Name, crash, debug.Stack())
			}
			started.mu.Lock()
			defer started.mu.Unlock()
			started.code, started.ended = code, true
		}()
		code = run(argv, bytes.NewReader(payload), stdout, stderr)
	}()
	return started
}

func (run *hookRun) answer() hookJobAnswer {
	run.mu.Lock()
	defer run.mu.Unlock()
	if !run.ended {
		line := fmt.Sprintf("pfm hook %s: no answer after %s, left behind (fail-open)\n", run.name, hookEventDeadline)
		return hookJobAnswer{code: 1, stderr: append(bytes.Clone(run.stderr.Bytes()), line...)}
	}
	return hookJobAnswer{
		code: run.code, stdout: bytes.Clone(run.stdout.Bytes()), stderr: bytes.Clone(run.stderr.Bytes()),
	}
}

// ToolGuard runs the PreToolUse guard the subcommand names: store-guard,
// pcm-guard, orchestrator-wait or, for any other name, git-guard.
func ToolGuard(name string, input io.Reader, stdout, stderr io.Writer) int {
	switch name {
	case "store-guard":
		return StoreGuard(input, stdout, stderr)
	case "pcm-guard":
		return PcmGuard(input, stdout, stderr)
	case "orchestrator-wait":
		return OrchestratorWait(input, stdout, stderr)
	}
	return GitGuard(input, stdout, stderr)
}
