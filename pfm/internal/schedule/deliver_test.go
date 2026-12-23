package schedule

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/action"
	"github.com/rezzminator/professor/pfm/internal/archive"
	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	pfmchat "github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/clock"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/paths"
	pfmstore "github.com/rezzminator/professor/pfm/internal/store"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// processClock puts the test's fake on the process-wide clock: the composer
// wait, the launch watch and the archive lease heartbeat all read it.
func processClock(t *testing.T) *clock.Fake {
	t.Helper()
	fake := clock.NewFake(time.Now())
	testwait.ProcessClock(t, fake)
	return fake
}

// deliverOn runs one Deliver to its end on the fake clock: each wait it parks
// on (the composer poll) is released as the call blocks, so a bound is a count
// of polls, never host time.
func deliverOn(
	t *testing.T,
	fake *clock.Fake,
	deliverer *chatDeliverer,
	request fleetdb.Schedule,
	message string,
) error {
	t.Helper()
	var err error
	testwait.Drive(t, "the delivery to return", fake, func() {
		err = deliverer.Deliver(testwait.Context(t), request, message)
	})
	return err
}

type deliveryRig struct {
	clock         *clock.Fake
	state         string
	openErr       error
	captures      []string
	captured      int
	callErr       error
	called        []string
	captureTarget string

	hidden    bool // the chat is hidden until the unhide seam lifts it
	unhideErr error
	events    []string // "call" and "unhide" in the order they ran
	unhides   []string
	stdout    bytes.Buffer
}

// unhideSeam stands in for the kill store: it lifts a hidden chat once, as the store does.
func (rig *deliveryRig) unhideSeam(_ context.Context, sessionID string) (bool, error) {
	rig.events = append(rig.events, "unhide")
	rig.unhides = append(rig.unhides, sessionID)
	if rig.unhideErr != nil {
		return false, rig.unhideErr
	}
	removed := rig.hidden
	rig.hidden = false
	return removed, nil
}

// deliver is one Deliver of the rig's deliverer, on the rig's fake clock.
func (rig *deliveryRig) deliver(t *testing.T, request fleetdb.Schedule, message string) error {
	t.Helper()
	deliverer := rig.deliverer(t)
	return deliverOn(t, rig.clock, deliverer, request, message)
}

func (rig *deliveryRig) deliverer(t *testing.T) *chatDeliverer {
	t.Helper()
	if rig.clock == nil {
		rig.clock = processClock(t)
	}
	return &chatDeliverer{
		runtime: &pfmconfig.Runtime{Paths: paths.Values{
			StateDB:  filepath.Join(t.TempDir(), "state.db"),
			ProcRoot: t.TempDir(), // an empty process table: a unit test never scans the live one
		}},
		stdout: &rig.stdout,
		unhide: rig.unhideSeam,
		open: func(context.Context, string) (action.OpenResult, error) {
			return action.OpenResult{State: rig.state, Socket: "cc-revived"}, rig.openErr
		},
		capture: func(_ context.Context, target string) (string, error) {
			rig.captureTarget = target
			index := min(rig.captured, len(rig.captures)-1)
			rig.captured++
			return rig.captures[index], nil
		},
		call: func(_ context.Context, _ fleetdb.Schedule, request pfmcall.Request) (pfmcall.Result, error) {
			rig.events = append(rig.events, "call")
			rig.called = append(rig.called, request.Target)
			return pfmcall.Result{Status: "delivered", Typed: true}, rig.callErr
		},
	}
}

func shortenComposerWait(t *testing.T, poll, wait time.Duration) {
	t.Helper()
	oldPoll, oldWait := scheduleComposerPoll, scheduleComposerWait
	scheduleComposerPoll, scheduleComposerWait = poll, wait
	t.Cleanup(func() { scheduleComposerPoll, scheduleComposerWait = oldPoll, oldWait })
}

var testSchedule = fleetdb.Schedule{
	ID: 7, SessionID: "sess-7", Label: "seven", SetByID: "setter-id", SetByLabel: "setter",
}

func TestScheduleDelivererCallsALiveChatByItsSessionId(t *testing.T) {
	rig := &deliveryRig{state: "live", captures: []string{""}}
	if err := rig.deliver(t, testSchedule, "msg"); err != nil {
		t.Fatal(err)
	}
	if len(rig.called) != 1 || rig.called[0] != "sess-7" || rig.captured != 0 {
		t.Fatalf("called=%v captured=%d, want one call at the session id and no composer wait",
			rig.called, rig.captured)
	}
}

func TestScheduleDelivererWaitsForThreeConsecutiveComposerReads(t *testing.T) {
	shortenComposerWait(t, time.Second, 5*time.Minute)
	rig := &deliveryRig{state: "opened", captures: []string{"booting", "❯ ", "booting", "❯ ", "❯ ", "❯ "}}
	if err := rig.deliver(t, testSchedule, "msg"); err != nil {
		t.Fatal(err)
	}
	if rig.captured != 6 || len(rig.called) != 1 || rig.called[0] != "sess-7" ||
		rig.captureTarget != "sess-7" {
		t.Fatalf("captured=%d called=%v socket=%q, want 6 reads and a call at the revived session",
			rig.captured, rig.called, rig.captureTarget)
	}
}

func TestScheduleDelivererRefusesAFolderTrustDialog(t *testing.T) {
	shortenComposerWait(t, time.Second, 5*time.Minute)
	for _, screen := range []string{
		"Yes, I trust this folder\nNo, exit\n❯ 1. Yes",
		"❯ No, exit\n  Yes, I trust this repository",
	} {
		rig := &deliveryRig{state: "opened", captures: []string{screen}}
		err := rig.deliver(t, testSchedule, "msg")
		if err == nil ||
			err.Error() != "revived chat on cc-revived is held at the folder-trust dialog; nothing typed" ||
			len(rig.called) != 0 {
			t.Fatalf("err=%v called=%v, want the trust-dialog refusal and nothing typed", err, rig.called)
		}
	}
}

func TestScheduleDelivererTimesOutWithoutAComposer(t *testing.T) {
	shortenComposerWait(t, time.Second, 30*time.Second)
	rig := &deliveryRig{state: "opened", captures: []string{"still booting"}}
	err := rig.deliver(t, testSchedule, "msg")
	if err == nil ||
		err.Error() != "revived chat on socket cc-revived showed no composer within 30s; it stays running and the next tick will call it" ||
		len(rig.called) != 0 {
		t.Fatalf("err=%v called=%v", err, rig.called)
	}
}

func TestScheduleDelivererReportsResolveAndCallFailures(t *testing.T) {
	rig := &deliveryRig{openErr: errors.New("chat is not indexed")}
	err := rig.deliver(t, testSchedule, "msg")
	if err == nil || err.Error() != "resolve chat sess-7 (seven): chat is not indexed" {
		t.Fatalf("open failure err=%v", err)
	}
	rig = &deliveryRig{state: "live", callErr: errors.New("pane gone")}
	err = rig.deliver(t, testSchedule, "msg")
	if err == nil || !strings.Contains(err.Error(), "pane gone") {
		t.Fatalf("call failure err=%v", err)
	}
}

func TestScheduleDelivererUnhidesAHiddenChatAfterTheCall(t *testing.T) {
	rig := &deliveryRig{state: "live", captures: []string{""}, hidden: true}
	if err := rig.deliver(t, testSchedule, "msg"); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(rig.events, ","); got != "call,unhide" || rig.unhides[0] != "sess-7" {
		t.Fatalf("events=%q unhides=%v, want the prompt typed first, then the session id un-hidden", got, rig.unhides)
	}
	if want := "unhid chat sess-7\n"; rig.stdout.String() != want {
		t.Fatalf("stdout = %q, want %q", rig.stdout.String(), want)
	}
}

func TestScheduleDelivererLeavesAVisibleChatAlone(t *testing.T) {
	rig := &deliveryRig{state: "live", captures: []string{""}}
	if err := rig.deliver(t, testSchedule, "msg"); err != nil {
		t.Fatal(err)
	}
	if rig.stdout.Len() != 0 || len(rig.called) != 1 {
		t.Fatalf("stdout=%q called=%v, want a delivery and no unhid line for a visible chat",
			rig.stdout.String(), rig.called)
	}
}

func TestScheduleDelivererDoesNotUnhideAChatItFailedToDeliverTo(t *testing.T) {
	rig := &deliveryRig{state: "live", callErr: errors.New("pane gone"), hidden: true}
	if err := rig.deliver(t, testSchedule, "msg"); err == nil {
		t.Fatal("want the call failure")
	}
	if len(rig.unhides) != 0 || !rig.hidden || rig.stdout.Len() != 0 {
		t.Fatalf(
			"unhides=%v hidden=%v stdout=%q, want the undelivered chat left hidden",
			rig.unhides,
			rig.hidden,
			rig.stdout.String(),
		)
	}
}

// failingWriter is a stdout whose every write fails.
type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("broken pipe") }

func TestScheduleDelivererUnhideFailureStillDeliversAndIsReportedWithIdAndCause(t *testing.T) {
	cases := []struct {
		name       string
		removed    bool
		unhideErr  error
		stdoutFail bool
		wantStdout string
		wantIn     []string
	}{
		{
			name: "store refuses", unhideErr: errors.New("database is locked"),
			wantIn: []string{"unhide chat sess-7", "database is locked"},
		},
		{
			name:       "kill removed, then the store fails",
			removed:    true,
			unhideErr:  errors.New("close the kill store: busy"),
			wantStdout: "unhid chat sess-7\n",
			wantIn:     []string{"unhide chat sess-7", "close the kill store: busy"},
		},
		{
			name: "kill removed, stdout fails", removed: true, stdoutFail: true,
			wantIn: []string{"report unhid chat sess-7", "broken pipe"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rig := &deliveryRig{state: "live", hidden: true}
			deliverer := rig.deliverer(t)
			deliverer.unhide = func(context.Context, string) (bool, error) { return tc.removed, tc.unhideErr }
			if tc.stdoutFail {
				deliverer.stdout = failingWriter{}
			}
			err := deliverer.Deliver(context.Background(), testSchedule, "msg")
			var warning *DeliveryWarning
			if !errors.As(err, &warning) || len(rig.called) != 1 || rig.stdout.String() != tc.wantStdout {
				t.Fatalf("err=%v called=%v stdout=%q, want a delivery warning after one call and stdout %q",
					err, rig.called, rig.stdout.String(), tc.wantStdout)
			}
			for _, want := range tc.wantIn {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("warning = %q, want it to contain %q", err.Error(), want)
				}
			}
		})
	}
}

// TestScheduleDelivererRealUnhideLiftsAKillInTheFleetStore runs the production
// seam over a scratch fleet store: the same operation `pfm chat unkill` runs.
func TestScheduleDelivererRealUnhideLiftsAKillInTheFleetStore(t *testing.T) {
	testjail.Fleet(t)
	const id = "22222222-2222-4222-8222-222222222222"
	ctx := context.Background()
	database, err := pfmstore.Open()
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Kill(ctx, pfmstore.Killed{ID: id, KilledAt: 1_800_000_000}); err != nil {
		t.Fatal(err)
	}
	if err := database.Close(); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	deliverer := newChatDeliverer(
		&pfmconfig.Runtime{Paths: paths.Values{ProcRoot: t.TempDir()}},
		&bytes.Buffer{},
		&stderr,
	)
	for _, want := range []bool{true, false} {
		removed, err := deliverer.unhide(ctx, id)
		if err != nil || removed != want {
			t.Fatalf("unhide removed=%v err=%v stderr=%q, want removed=%v", removed, err, stderr.String(), want)
		}
	}
}

func TestWriteReportPrintsAWarnedScheduleOnStderrAndExitsOne(t *testing.T) {
	hidden := fleetdb.Schedule{ID: 4, SessionID: "sess-hidden", Label: "hidden"}
	report := Report{
		Fired:  []fleetdb.Schedule{hidden},
		Warned: []Failure{{Schedule: hidden, Err: errors.New("unhide chat sess-hidden: database is locked")}},
	}
	var stdout, stderr bytes.Buffer
	code := writeReport(report, &stdout, &stderr)
	wantStderr := "pfm internal schedule-fire: schedule 4 (hidden, sess-hidden): delivered, " +
		"but unhide chat sess-hidden: database is locked\n"
	if code != 1 || stdout.String() != "fired schedule 4 → hidden\n" || stderr.String() != wantStderr {
		t.Fatalf("code=%d stdout=%q stderr=%q, want the fired line, the warning on stderr and rc 1",
			code, stdout.String(), stderr.String())
	}
}

// archiveRig is a deliverer over a real archive in a temp dir. Its open seam
// stands in for the index: a chat is "indexed" exactly when its transcript sits
// at its original path, so the order of restore and open is decided by real files.
type archiveRig struct {
	clock    *clock.Fake
	values   paths.Values
	id       string
	original string
	opens    int
	openErr  error
	reopen   error // every open after the first fails with it
	indexed  bool  // the index holds the chat whatever the files say
	hidden   bool  // the chat is hidden until the unhide seam lifts it
	events   []string
	called   []string
	messages []string
	stdout   bytes.Buffer
}

type noProcesses struct{}

func (noProcesses) PIDs() ([]int, error)                   { return nil, nil }
func (noProcesses) Cmdline(int) ([]string, error)          { return nil, nil }
func (noProcesses) Environ(int) (map[string]string, error) { return nil, nil }
func (noProcesses) FDLinks(int) ([]gather.FDLink, error)   { return nil, nil }
func (noProcesses) Stat(int) (gather.ProcStat, error)      { return gather.ProcStat{}, nil }

type killedSet struct{ rows []archive.KilledChat }

func (set *killedSet) Killed(context.Context) ([]archive.KilledChat, error) { return set.rows, nil }
func (set *killedSet) Unkill(context.Context, string) error                 { return nil }

// newArchiveRig lays a Claude transcript in a temp tree. With archived, the
// archive package itself moves it out of the tree and records the manifest.
func newArchiveRig(t *testing.T, archived bool) *archiveRig {
	t.Helper()
	fake := processClock(t)
	root := t.TempDir()
	values := paths.Values{
		Home: filepath.Join(root, "home"),
		Roots: map[pfmengine.ID][]string{
			pfmengine.Claude: {filepath.Join(root, "home", ".cc", "1", "projects")},
			pfmengine.Codex:  {filepath.Join(root, "home", ".codex")},
		},
		SIDDir:     filepath.Join(root, "sid"),
		ArchiveDir: filepath.Join(root, "home", ".claude-archive"),
		TmuxDir:    filepath.Join(root, "tmux"),
		ProcRoot:   filepath.Join(root, "proc"),
	}
	const id = "11111111-1111-4111-8111-111111111111"
	original := filepath.Join(values.Roots[pfmengine.Claude][0], "-work-x", id+".jsonl")
	for _, directory := range []string{filepath.Dir(original), values.SIDDir, filepath.Join(values.Home, ".claude")} {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(original, []byte("{\"type\":\"user\"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if archived {
		archiveChat(t, values, id, original)
	}
	return &archiveRig{clock: fake, values: values, id: id, original: original}
}

// archiveChat moves a killed chat's transcript out of the tree through the
// archive package itself, recording its manifest row.
func archiveChat(t *testing.T, values paths.Values, id, original string) {
	t.Helper()
	runner, err := archive.New(archive.Dependencies{
		Paths: values, Proc: noProcesses{},
		Kills: &killedSet{rows: []archive.KilledChat{{ID: id, Engine: pfmengine.Claude}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	report, err := runner.Run(context.Background(), archive.Options{Apply: true})
	if err != nil || len(report.Moves) != 1 || !report.Moves[0].Applied {
		t.Fatalf("archive the chat: report=%+v err=%v", report, err)
	}
	if _, err := os.Stat(original); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("archived chat still at %s: %v", original, err)
	}
}

func (rig *archiveRig) deliverer(t *testing.T) *chatDeliverer {
	t.Helper()
	return &chatDeliverer{
		runtime: &pfmconfig.Runtime{Paths: paths.Values{
			StateDB:  filepath.Join(t.TempDir(), "state.db"),
			ProcRoot: t.TempDir(), // an empty process table: a unit test never scans the live one
		}},
		stdout:     &rig.stdout,
		archiveDir: rig.values.ArchiveDir,
		unhide: func(_ context.Context, _ string) (bool, error) {
			rig.events = append(rig.events, "unhide")
			removed := rig.hidden
			rig.hidden = false
			return removed, nil
		},
		open: func(_ context.Context, sessionID string) (action.OpenResult, error) {
			rig.opens++
			rig.events = append(rig.events, "open")
			if rig.openErr != nil {
				return action.OpenResult{}, rig.openErr
			}
			if rig.reopen != nil && rig.opens > 1 {
				return action.OpenResult{}, rig.reopen
			}
			if _, err := os.Stat(rig.original); err != nil && !rig.indexed {
				return action.OpenResult{}, fmt.Errorf("chat %q is %w", sessionID, pfmchat.ErrNotIndexed)
			}
			return action.OpenResult{State: "opened", Socket: "cc-revived"}, nil
		},
		capture: func(context.Context, string) (string, error) { return "❯ ", nil },
		call: func(_ context.Context, _ fleetdb.Schedule, request pfmcall.Request) (pfmcall.Result, error) {
			rig.events = append(rig.events, "call")
			rig.called = append(rig.called, request.Target)
			rig.messages = append(rig.messages, request.Message)
			return pfmcall.Result{Status: "delivered", Typed: true}, nil
		},
	}
}

// deliver is one Deliver of the rig's deliverer, on the rig's fake clock.
func (rig *archiveRig) deliver(t *testing.T, message string) error {
	t.Helper()
	deliverer := rig.deliverer(t)
	return deliverOn(t, rig.clock, deliverer, rig.schedule(), message)
}

func (rig *archiveRig) schedule() fleetdb.Schedule {
	return fleetdb.Schedule{ID: 9, SessionID: rig.id, Label: "nine"}
}

func TestScheduleDelivererRestoresAnArchivedChatThenDeliversIt(t *testing.T) {
	shortenComposerWait(t, time.Second, 5*time.Minute)
	rig := newArchiveRig(t, true)
	if err := rig.deliver(t, "msg"); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if _, err := os.Stat(rig.original); err != nil {
		t.Fatalf("the archived chat was not put back at %s: %v", rig.original, err)
	}
	if rig.opens != 2 || len(rig.called) != 1 || rig.called[0] != rig.id || rig.messages[0] != "msg" {
		t.Fatalf("opens=%d called=%v messages=%v, want a restore between two opens and the prompt unchanged",
			rig.opens, rig.called, rig.messages)
	}
	if want := "restored archived chat " + rig.id + "\n"; rig.stdout.String() != want {
		t.Fatalf("stdout = %q, want %q", rig.stdout.String(), want)
	}
}

func TestScheduleDelivererUnhidesAnArchivedChatItRestored(t *testing.T) {
	shortenComposerWait(t, time.Second, 5*time.Minute)
	rig := newArchiveRig(t, true)
	rig.hidden = true
	if err := rig.deliver(t, "msg"); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if got := strings.Join(rig.events, ","); got != "open,open,call,unhide" || rig.hidden {
		t.Fatalf("events=%q hidden=%v, want restore between two opens, then call, then unhide", got, rig.hidden)
	}
	if want := "restored archived chat " + rig.id + "\nunhid chat " + rig.id + "\n"; rig.stdout.String() != want {
		t.Fatalf("stdout = %q, want %q", rig.stdout.String(), want)
	}
}

func TestScheduleDelivererRestoreFailureIsARecordedFailureAndTheScheduleStaysDue(t *testing.T) {
	rig := newArchiveRig(t, true)
	rows, err := archive.ReadManifest(rig.values.ArchiveDir)
	if err != nil || len(rows) != 1 {
		t.Fatalf("manifest rows=%v err=%v", rows, err)
	}
	if err := os.Remove(rows[0].Archived); err != nil {
		t.Fatal(err)
	}
	store := openStore(t)
	now := time.Unix(1_800_000_000, 0)
	id, err := store.CreateSchedule(context.Background(), fleetdb.Schedule{
		SessionID: rig.id, Engine: "claude", Label: "nine", Prompt: "ping", Interval: time.Hour,
		Created: now.Add(-2 * time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}

	report, err := Fire(context.Background(), store, rig.deliverer(t), filepath.Join(t.TempDir(), "fire.lock"), now)
	if err != nil {
		t.Fatalf("Fire: %v", err)
	}
	if len(report.Fired) != 0 || len(report.Failed) != 1 || len(rig.called) != 0 {
		t.Fatalf("report=%+v called=%v, want one failure and nothing typed", report, rig.called)
	}
	stuck := mustSchedule(t, store, id)
	for _, want := range []string{"restore archived chat " + rig.id, "archived file for " + rig.id + " is missing"} {
		if !strings.Contains(stuck.LastError, want) {
			t.Fatalf("LastError = %q, want it to contain %q", stuck.LastError, want)
		}
	}
	if !stuck.NextFire.Before(now.Add(time.Second)) || rig.stdout.Len() != 0 {
		t.Fatalf("schedule=%+v stdout=%q, want still due and no restored line", stuck, rig.stdout.String())
	}
}

func TestScheduleDelivererNamesAChatInNeitherTheIndexNorTheArchive(t *testing.T) {
	rig := newArchiveRig(t, false)
	if err := os.Remove(rig.original); err != nil {
		t.Fatal(err)
	}
	err := rig.deliver(t, "msg")
	if err == nil || !strings.Contains(err.Error(), "resolve chat "+rig.id+" (nine)") ||
		!strings.Contains(err.Error(), "is not indexed") || !strings.Contains(err.Error(), "not in the archive") ||
		len(rig.called) != 0 || rig.stdout.Len() != 0 {
		t.Fatalf("err=%v called=%v stdout=%q, want the not-indexed failure that also says not in the archive",
			err, rig.called, rig.stdout.String())
	}
}

func TestScheduleDelivererLeavesTheArchiveAloneUnlessTheChatIsNotIndexed(t *testing.T) {
	for name, openErr := range map[string]error{
		"scan failure": errors.New("open index: disk I/O error"),
		"indexed":      nil,
	} {
		t.Run(name, func(t *testing.T) {
			shortenComposerWait(t, time.Second, 5*time.Minute)
			rig := newArchiveRig(t, true)
			rig.openErr, rig.indexed = openErr, openErr == nil
			err := rig.deliver(t, "msg")
			if (openErr != nil) != (err != nil) {
				t.Fatalf("err = %v for open error %v", err, openErr)
			}
			rows, readErr := archive.ReadManifest(rig.values.ArchiveDir)
			if readErr != nil || len(rows) != 1 {
				t.Fatalf("manifest rows=%v err=%v", rows, readErr)
			}
			if _, statErr := os.Stat(rows[0].Archived); statErr != nil || rig.stdout.Len() != 0 {
				t.Fatalf("archive touched: stat=%v stdout=%q", statErr, rig.stdout.String())
			}
		})
	}
}

// TestScheduleDelivererRestoredButUnopenedChatDeliversOnTheNextFire pins a
// restore whose reopen fails: the failure names both facts, nothing is typed,
// and the next fire finds the chat back in place and delivers without
// restoring it a second time.
func TestScheduleDelivererRestoredButUnopenedChatDeliversOnTheNextFire(t *testing.T) {
	shortenComposerWait(t, time.Second, 5*time.Minute)
	rig := newArchiveRig(t, true)
	rig.reopen = errors.New("open the fleet database: database is locked")
	err := rig.deliver(t, "msg")
	restored := "restored archived chat " + rig.id + " but it still cannot be opened"
	if err == nil || !strings.Contains(err.Error(), restored) ||
		!strings.Contains(err.Error(), "database is locked") || len(rig.called) != 0 {
		t.Fatalf("err=%v called=%v, want the reopen failure after the restore and nothing typed", err, rig.called)
	}
	if _, statErr := os.Stat(rig.original); statErr != nil {
		t.Fatalf("the restore was not kept at %s: %v", rig.original, statErr)
	}
	rig.reopen = nil
	if err := rig.deliver(t, "msg"); err != nil {
		t.Fatalf("next fire: %v", err)
	}
	if rig.opens != 3 || len(rig.called) != 1 || rig.stdout.String() != "restored archived chat "+rig.id+"\n" {
		t.Fatalf("opens=%d called=%v stdout=%q, want one restore and one delivery on the next fire",
			rig.opens, rig.called, rig.stdout.String())
	}
}
