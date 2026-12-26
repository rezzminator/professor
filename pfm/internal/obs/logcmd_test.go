package obs

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// logNow is the fixed instant every fixture record and fake clock starts at.
var logNow = time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)

// lockedBuffer is a buffer the follow goroutine writes while the test reads.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// runLogCommand runs `pfm log args` over the file at path at logNow.
func runLogCommand(path string, args ...string) (code int, stdout, stderr string) {
	var out, errs bytes.Buffer
	code = ReadActivity(context.Background(), args, &out, &errs, path, clock.NewFake(logNow))
	return code, out.String(), errs.String()
}

// printed is the messages of the records `pfm log args` printed, which must exit 0.
func printed(t *testing.T, path string, args ...string) string {
	t.Helper()
	code, stdout, stderr := runLogCommand(path, args...)
	if code != 0 {
		t.Fatalf("ReadActivity(%v) = %d, want 0; stderr = %q", args, code, stderr)
	}
	recorder := &Recorder{}
	if _, err := recorder.Write([]byte(stdout)); err != nil {
		t.Fatal(err)
	}
	var messages []string
	for _, record := range recorder.Records() {
		messages = append(messages, record.Message)
	}
	return strings.Join(messages, " ")
}

// fixtureLog writes a small activity file and returns its path.
func fixtureLog(t *testing.T, lines ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "pfm.jsonl")
	must(t, os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600))
	return path
}

// logLine renders one record the way the handler would have written it.
func logLine(stamp time.Time, level, message, command, chat string) string {
	return fmt.Sprintf(
		`{"ts":%q,"level":%q,"msg":%q,"cmd":%q,"pid":1,"version":"1.2.3","chat":%q}`,
		stamp.UTC().Format(time.RFC3339Nano), level, message, command, chat,
	)
}

func TestReadActivityFiltersBySinceLevelChatAndCmd(t *testing.T) {
	path := fixtureLog(t,
		logLine(logNow.Add(-time.Hour), "INFO", "old", "reload", "cc-1"),
		logLine(logNow.Add(-time.Minute), "INFO", "info", "reload", "cc-1"),
		logLine(logNow.Add(-time.Minute), "WARN", "warn", "reap", "cc-2"),
		logLine(logNow.Add(-time.Minute), "ERROR", "error", "reload", "cc-2"),
	)
	for _, row := range []struct {
		args []string
		want string
	}{
		{nil, "old info warn error"},
		{[]string{"--since", "10m"}, "info warn error"},
		{[]string{"--level", "warn"}, "warn error"},
		// `warning` is read by the same parser as every other level surface.
		{[]string{"--level", "warning"}, "warn error"},
		{[]string{"--chat", "cc-2"}, "warn error"},
		{[]string{"--cmd", "reload"}, "old info error"},
	} {
		if got := printed(t, path, row.args...); got != row.want {
			t.Errorf("pfm log %v printed %q, want %q", row.args, got, row.want)
		}
	}
}

func TestReadActivityFollowReadsRecordsAppendedAfterItStarted(t *testing.T) {
	now := logNow
	parked := func(fake *clock.Fake) func() (bool, string) {
		return func() (bool, string) { return fake.Pending() > 0, fmt.Sprintf("pending=%d", fake.Pending()) }
	}
	path := fixtureLog(t, logLine(now, "INFO", "before.follow", "reload", "cc-1"))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var stdout lockedBuffer
	var stderr bytes.Buffer
	fake := clock.NewFake(logNow)
	done := make(chan int, 1)
	go func() { done <- ReadActivity(ctx, []string{"--follow"}, &stdout, &stderr, path, fake) }()
	testwait.Until(t, "follow parked on its poll timer", parked(fake))

	file, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o600)
	must(t, err)
	// The record lands in two writes: the reader holds the torn first half
	// until the rest arrives and never prints half of it.
	record := logLine(now, "INFO", "after.follow", "reload", "cc-1") + "\n"
	half := len(record) / 2
	if _, err := file.WriteString(record[:half]); err != nil {
		t.Fatal(err)
	}
	fake.Advance(followPoll)
	testwait.Until(t, "follow parked again after reading the torn half", parked(fake))
	if got, want := stdout.String(), logLine(now, "INFO", "before.follow", "reload", "cc-1")+"\n"; got != want {
		t.Fatalf("stdout after the torn half = %q, want only the first record %q", got, want)
	}
	if _, err := file.WriteString(record[half:]); err != nil {
		t.Fatal(err)
	}
	must(t, file.Close())
	testwait.Until(t, "--follow printed the appended record", func() (bool, string) {
		fake.Advance(followPoll)
		out := stdout.String()
		return strings.Contains(out, "after.follow"), out
	})
	cancel()
	code, _ := testwait.Receive(t, "ReadActivity --follow returned after its context was cancelled", done)
	if code != 0 {
		t.Fatalf("ReadActivity --follow = %d, want 0; stderr = %q", code, stderr.String())
	}
}

// An absent log is named and exits 0; a failed read exits 1; a damaged record
// is printed and counted, never dropped.
func TestReadActivitySeparatesAnAbsentLogFromAnUnreadableOne(t *testing.T) {
	code, _, stderr := runLogCommand(filepath.Join(t.TempDir(), "pfm.jsonl"))
	if code != 0 || !strings.Contains(stderr, "no activity log at") {
		t.Fatalf("an absent log: exit %d, stderr %q; want 0 and the absence named", code, stderr)
	}
	if code, _, _ := runLogCommand(t.TempDir()); code != 1 {
		t.Fatalf("an unreadable log exited %d, want 1", code)
	}
	damaged := fixtureLog(t, "{not json}", logLine(logNow, "INFO", "good.record", "ls", ""))
	code, stdout, stderr := runLogCommand(damaged)
	if code != 0 || !strings.Contains(stdout, "{not json}") || !strings.Contains(stderr, "could not be decoded") {
		t.Fatalf("a damaged record: exit %d, stdout %q, stderr %q; want it printed and counted", code, stdout, stderr)
	}
}

// compLine renders one component-scoped record.
func compLine(stamp time.Time, message, comp string) string {
	return fmt.Sprintf(
		`{"ts":%q,"level":"INFO","msg":%q,"cmd":"chat","pid":1,"version":"1.2.3","comp":%q}`,
		stamp.UTC().Format(time.RFC3339Nano), message, comp,
	)
}

// `pfm log --comp mcp` keeps one component's records.
func TestReadActivityFiltersByComp(t *testing.T) {
	path := fixtureLog(t,
		compLine(logNow, "mcp.record", "mcp"),
		compLine(logNow, "db.record", "db"),
		logLine(logNow, "INFO", "unscoped.record", "chat", ""),
	)
	if got := printed(t, path, "--comp", "mcp"); got != "mcp.record" {
		t.Errorf("--comp mcp printed %q, want mcp.record", got)
	}
	if !strings.Contains(LogUsage, "--comp mcp") {
		t.Errorf("LogUsage = %q, want --comp in it", LogUsage)
	}
}

// A bad argument exits 2, naming what would be accepted.
func TestReadActivityRefusesAnUnknownLevelAndExtraArguments(t *testing.T) {
	path := fixtureLog(t, logLine(logNow, "INFO", "record", "ls", ""))
	for _, row := range []struct {
		args  []string
		named []string
	}{
		{[]string{"--level", "chatty"}, []string{strings.Join(LevelNames, ", ")}},
		{[]string{"--comp", "database"}, []string{`"database"`, strings.Join(Components, ", ")}},
		{[]string{"extra"}, nil},
	} {
		code, _, stderr := runLogCommand(path, row.args...)
		if code != 2 {
			t.Errorf("pfm log %v exited %d, want 2", row.args, code)
		}
		for _, named := range row.named {
			if !strings.Contains(stderr, named) {
				t.Errorf("pfm log %v: stderr = %q, want %q named", row.args, stderr, named)
			}
		}
	}
}

// The whole log (kept warnings and errors, closed segments, current) is read
// oldest first; --since leaves out a file last written before it.
func TestReadActivityReadsTheKeptArchiveTheSegmentsAndTheCurrentInTimeOrder(t *testing.T) {
	now := logNow
	path := fixtureLog(t, logLine(now, "INFO", "current", "ls", ""))
	files := []struct {
		name, line string
		age        time.Duration
	}{
		{"pfm.kept/2026-11-10.jsonl", logLine(now.Add(-50*time.Hour), "WARN", "kept.old", "ls", ""), 50 * time.Hour},
		{
			"pfm.kept/2026-11-11.jsonl",
			logLine(now.Add(-30*time.Minute), "ERROR", "kept.new", "ls", ""),
			30 * time.Minute,
		},
		{
			"pfm.segments/2026-11-12T09-00-00.000Z.jsonl",
			logLine(now.Add(-10*time.Minute), "INFO", "segment", "ls", ""),
			10 * time.Minute,
		},
	}
	for _, file := range files {
		full := filepath.Join(filepath.Dir(path), file.name)
		must(t, os.MkdirAll(filepath.Dir(full), 0o700))
		must(t, os.WriteFile(full, []byte(file.line+"\n"), 0o600))
		must(t, os.Chtimes(full, now.Add(-file.age), now.Add(-file.age)))
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{nil, files[0].line + "\n" + files[1].line + "\n" + files[2].line + "\n" + logLine(now, "INFO", "current", "ls", "") + "\n"},
		{[]string{"--since", "1h", "--level", "warn"}, files[1].line + "\n"},
	} {
		code, stdout, stderr := runLogCommand(path, tc.args...)
		if code != 0 || stdout != tc.want {
			t.Fatalf("%v: exit %d, stderr %q, printed\n%s\nwant\n%s", tc.args, code, stderr, stdout, tc.want)
		}
	}
}
