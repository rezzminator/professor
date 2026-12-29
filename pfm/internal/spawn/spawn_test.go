package spawn

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	"github.com/rezzminator/professor/pfm/internal/clock"
)

// fakeCodex is a Codex TUI as far as this package can tell: it draws a
// composer, offers /rename only when that exact text is typed, opens its
// rename prompt only on Enter, and refuses an empty name — the four states the
// choreography navigates. The flags turn each capability off so the abort
// paths are driven by a TUI that behaves differently, not by a stubbed
// timeout.
type fakeCodex struct {
	pfmcall.Screen // a rename neither pastes nor reads a styled frame
	mutex          sync.Mutex

	offersRename bool
	opensPrompt  bool
	refusesEmpty bool
	// startupModals is how many full-screen overlays stand between boot and
	// the composer, each cleared by one Escape. A real Codex has at least one
	// (hooks review, trust, plugin notices) and they swallow every keystroke
	// sent to them — the state no stub modelled the first time around.
	startupModals   int
	held            string
	clearsOn        string // the one key that clears held; it swallows the rest
	dead            bool
	modalAfterReads int
	reads           int
	// silentRename is Codex 0.154: a rename lands without a word on screen —
	// no "Session renamed to", no name in a status line the user's config
	// leaves out. hintOnlyWhenEmpty is its modal: the placeholder hint shows
	// only while the field is empty, so a PRE-FILLED field (any thread that
	// already has a name) shows the dialog title and the old name alone.
	silentRename      bool
	hintOnlyWhenEmpty bool
	// ledger is a Codex home: a rename the modal takes is appended to its
	// session_index.jsonl exactly as Codex's thread/name/set does, so the
	// tests drive the real proof reader.
	ledger string

	keys     []string
	composer string
	stage    string
	name     string
}

// fakeStatusLine is the idle-composer status row, whose token meter is the
// half of readiness a modal cannot fake.
const fakeStatusLine = "  019f · ~/work/alpha · Full Access · Context 0% used · 0 in · 0 out\n"

func newFakeCodex() *fakeCodex {
	return &fakeCodex{offersRename: true, opensPrompt: true, stage: "composer"}
}

// fakeTarget is the address a fake hands out with itself as the pane door.
func fakeTarget(socket, pane string) pfmcall.Target {
	return pfmcall.Target{SocketPath: socket, Pane: pane}
}

func (fake *fakeCodex) CaptureScreen(_ context.Context, _ pfmcall.Target) (string, error) {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	if fake.dead {
		return "", errors.New("chat exited")
	}
	if fake.held != "" {
		return fake.held, nil
	}
	// modalAfterReads reproduces the exact live failure: Codex paints its
	// composer first and raises its startup modal a beat LATER, so the
	// composer is visible for a flash before the screen is stolen.
	if fake.modalAfterReads > 0 {
		fake.reads++
		if fake.reads > fake.modalAfterReads {
			fake.modalAfterReads = 0
			fake.startupModals++
		}
	}
	if fake.startupModals > 0 {
		// No composer glyph anywhere: this screen eats keystrokes.
		// The selection cursor is the SAME glyph the composer uses — the live
		// false positive this fake exists to reproduce.
		return "codex\n  Hooks\n  1 hook needs review before it can run.\n" +
			"› 2. Trust all and continue\n" +
			"  Press enter to confirm or esc to go back\n", nil
	}
	switch fake.stage {
	case "offered":
		return "codex\n› " + fake.composer +
			"\n  /rename  rename the current thread\n" + fakeStatusLine, nil
	case "prompt":
		// The rename modal paints over the composer, exactly as the real one
		// does — no composer glyph on screen while it is up.
		if fake.hintOnlyWhenEmpty && fake.composer != "" {
			// Codex 0.154's pre-filled dialog, as captured live.
			return "codex\n▌ Rename thread\n▌ Generating a title suggestion…\n▌\n▌ " + fake.composer +
				"\n\nPress enter to confirm or esc to go back\n", nil
		}
		return "codex\n▌ Name thread\n▌\n▌ Type a name and press Enter\n", nil
	case "empty":
		return "codex\n▌ Name thread\n▌ Type a name and press Enter\n" +
			"Thread name cannot be empty.\n", nil
	default:
		header := "codex"
		if fake.name != "" && !fake.silentRename {
			header = "• Session renamed to " + fake.name + ".\ncodex · " + fake.name
		}
		return header + "\n› " + fake.composer + "\n" + fakeStatusLine, nil
	}
}

func (fake *fakeCodex) SendLiteral(_ context.Context, _ pfmcall.Target, text string) error {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	fake.keys = append(fake.keys, "literal:"+text)
	fake.composer += text
	if fake.stage == "composer" &&
		fake.offersRename &&
		strings.HasPrefix(fake.composer, codexRenameCommand) {
		fake.stage = "offered"
	}
	return nil
}

func (fake *fakeCodex) SendKey(_ context.Context, _ pfmcall.Target, key string) error {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	fake.keys = append(fake.keys, "key:"+key)
	if fake.held != "" {
		if key == fake.clearsOn {
			fake.held = ""
		}
		return nil
	}
	switch key {
	case "Enter":
		switch fake.stage {
		case "offered":
			// The real rename modal opens PRE-FILLED with the thread's
			// current name, so a spawn that types straight into it appends.
			fake.composer = fake.name
			if fake.opensPrompt {
				fake.stage = "prompt"
			} else {
				fake.composer = ""
				fake.stage = "composer"
			}
		case "prompt":
			if fake.composer == "" && fake.refusesEmpty {
				fake.stage = "empty"
				return nil
			}
			fake.name = fake.composer
			fake.recordRename()
			fake.composer = ""
			fake.stage = "composer"
		default:
			fake.composer = ""
		}
	case "BSpace":
		runes := []rune(fake.composer)
		if len(runes) > 0 {
			fake.composer = string(runes[:len(runes)-1])
		}
	case "Escape":
		if fake.startupModals > 0 {
			fake.startupModals--
			return nil
		}
		fake.composer = ""
		fake.stage = "composer"
	}
	return nil
}

// collapseClears folds a run of BSpace presses into one "clear" token: the
// count is a bound on the field's length, not a contract.
func collapseClears(keys []string) []string {
	collapsed := make([]string, 0, len(keys))
	for _, key := range keys {
		if key == "key:BSpace" {
			if len(collapsed) > 0 && collapsed[len(collapsed)-1] == "clear" {
				continue
			}
			collapsed = append(collapsed, "clear")
			continue
		}
		collapsed = append(collapsed, key)
	}
	return collapsed
}

// testTimings bound every wait by a count of polls: each run gets its own
// stepping clock, so a bound runs out after so many polls, never after so much
// host time.
func testTimings() Timings {
	return Timings{
		Poll:  time.Millisecond,
		Boot:  200 * time.Millisecond,
		Step:  200 * time.Millisecond,
		Typed: time.Nanosecond,
		Clock: newSpawnStepClock(),
	}
}

const newName = "_KILL codex worker"

// The rename goes through Codex's own dialog, one step proven before the next, and a screen that is not the
// one a step needs gets no name and no Enter: the warning says what the chat is left with.
func TestRenameCodex(t *testing.T) {
	const held = "Codex is still holding a startup screen — nothing was typed into it, so the chat is unnamed and " +
		"unprompted; attach it and clear the screen by hand"
	unoffered := []string{"literal:/rename", "clear"}
	for _, test := range []struct {
		name     string
		setup    func(*untrustedCodex)
		rename   string
		want     string // the thread's name after it
		warning  string
		wantKeys []string
	}{
		{
			name: "named", rename: newName, want: newName, setup: func(*untrustedCodex) {},
			wantKeys: []string{"literal:/rename", "key:Enter", "clear", "literal:" + newName, "key:Enter"},
		},
		{name: "a startup dialog", rename: newName, warning: held, setup: func(fake *untrustedCodex) { fake.startupModals = 1 }},
		{
			name: "a dialog painted over the first composer", rename: newName, warning: held,
			setup: func(fake *untrustedCodex) { fake.modalAfterReads = 2 },
		},
		{name: "a folder trust question", rename: newName, warning: held, setup: func(fake *untrustedCodex) { fake.trustAsked = true }},
		{
			name: "a Codex without /rename", rename: newName, wantKeys: slices.Repeat(unoffered, renameAttempts),
			warning: "this Codex build did not offer /rename — the chat is running unnamed",
			setup:   func(fake *untrustedCodex) { fake.offersRename = false },
		},
		{
			name: "a dialog that never opens", rename: newName,
			warning:  "Codex never asked for a thread name — the chat is running unnamed",
			wantKeys: slices.Repeat([]string{"literal:/rename", "key:Enter", "key:Escape"}, renameAttempts),
			setup:    func(fake *untrustedCodex) { fake.opensPrompt = false },
		},
		{
			name: "an empty name", warning: "Codex refused the name as empty — the chat is running unnamed",
			wantKeys: slices.Repeat([]string{
				"literal:/rename", "key:Enter", "clear", "literal:", "key:Enter", "key:Enter", "key:Enter", "key:Escape",
			}, renameAttempts),
			setup: func(fake *untrustedCodex) { fake.refusesEmpty = true },
		},
		{
			name: "no thread, its folder untrusted", rename: newName, warning: "Codex has no active thread to rename",
			wantKeys: []string{"literal:/rename", "key:Enter"},
			setup:    func(fake *untrustedCodex) { fake.noThread = true },
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			fake := &untrustedCodex{fakeCodex: newFakeCodex()}
			test.setup(fake)
			warning, err := RenameCodex(
				context.Background(), fake, fakeTarget("cx-1-2-3", "%1"), test.rename, testTimings(), Trace{},
			)
			if err != nil || warning != test.warning || fake.name != test.want || fake.composer != "" {
				t.Errorf("RenameCodex() = %q, %v; thread %q, composer %q; want %q, thread %q, composer empty",
					warning, err, fake.name, fake.composer, test.warning, test.want)
			}
			if got := collapseClears(fake.keys); !slices.Equal(got, test.wantKeys) {
				t.Errorf("keystrokes\n got: %q\nwant: %q", got, test.wantKeys)
			}
		})
	}
}

// dyingCodex is fakeCodex whose pane dies on its Nth Enter, as a Codex that
// exits mid-rename: every later capture fails as a gone pane's does.
type dyingCodex struct {
	*fakeCodex
	entersLeft int
}

func (fake *dyingCodex) SendKey(ctx context.Context, target pfmcall.Target, key string) error {
	err := fake.fakeCodex.SendKey(ctx, target, key)
	if key == "Enter" {
		fake.entersLeft--
		if fake.entersLeft == 0 {
			fake.mutex.Lock()
			fake.dead = true
			fake.mutex.Unlock()
		}
	}
	return err
}

// TestCodexRenameWarningSaysTheScreenWasUnread: when the screen that would
// carry Codex's reason cannot be read, the rename warning says so — "could
// not look" never reads as "Codex showed nothing".
func TestCodexRenameWarningSaysTheScreenWasUnread(t *testing.T) {
	for _, test := range []struct {
		name        string
		diesOnEnter int
		wantWarning string
	}{
		{
			name:        "dies as the rename prompt opens",
			diesOnEnter: 1,
			wantWarning: "Codex never asked for a thread name — the chat is running unnamed (its screen could not be read: chat exited)",
		},
		{
			name:        "dies as the name is confirmed",
			diesOnEnter: 2,
			wantWarning: "Codex never confirmed the rename — the chat may be unnamed (its screen could not be read: chat exited)",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			fake := &dyingCodex{fakeCodex: newFakeCodex(), entersLeft: test.diesOnEnter}
			renamed, warning, unverifiable := renameCodexThread(
				context.Background(), fake, fakeTarget("cx-1-2-3", "cx-1-2-3"), "worker",
				testTimings(), tracer{}, nil, time.Now(),
			)
			if renamed || unverifiable || warning != test.wantWarning {
				t.Fatalf("renameCodexThread() = %t, %q, %t; want false, %q, false",
					renamed, warning, unverifiable, test.wantWarning)
			}
		})
	}
}

func TestWindowName(t *testing.T) {
	for _, testCase := range []struct{ in, want string }{
		{"_KILL worker 3", "_KILL worker 3"},
		{"a:b.c", "a-b-c"},
		{"  spaced   out\t", "spaced out"},
		{"", "chat"},
		{strings.Repeat("x", 60), strings.Repeat("x", 40)},
	} {
		if got := WindowName(testCase.in); got != testCase.want {
			t.Fatalf("WindowName(%q) = %q, want %q", testCase.in, got, testCase.want)
		}
	}
}

// recordRename appends the rename to the fake's Codex ledger, the way Codex
// 0.154 records one it never announces on screen. Called with the mutex held.
func (fake *fakeCodex) recordRename() {
	if fake.ledger == "" {
		return
	}
	file, err := os.OpenFile(
		filepath.Join(fake.ledger, "session_index.jsonl"),
		os.O_APPEND|os.O_CREATE|os.O_WRONLY,
		0o600,
	)
	if err != nil {
		panic(err)
	}
	defer func() {
		if err := file.Close(); err != nil {
			panic(fmt.Errorf("close fake Codex rename ledger: %w", err))
		}
	}()
	fmt.Fprintf(file, "{\"id\":\"fake-thread\",\"thread_name\":%q,\"updated_at\":%q}\n",
		fake.name, time.Now().UTC().Format(time.RFC3339Nano))
}

// useCodexHomes points this process's rename proof at homes for one test.
func useCodexHomes(t *testing.T, homes ...string) {
	t.Helper()
	UseCodexHomes(homes)
	t.Cleanup(func() { codexHomes.Store(nil) })
}

func countKey(keys []string, want string) int {
	count := 0
	for _, key := range keys {
		if key == want {
			count++
		}
	}
	return count
}

// TestCodexSilentRenameIsProvenFromTheIndex is the regression for the live
// PING_PROBE launch on Codex 0.154: the rename landed on the first try
// (session_index.jsonl recorded it three seconds in), but 0.154 no longer
// prints "Session renamed to", so pfm called it unconfirmed, retried /rename
// into a pre-filled modal whose hint never showed, and reported "Codex never
// asked for a thread name" about a chat that was named all along. Codex's own
// ledger is the proof; the screen is only a second witness.
func TestCodexSilentRenameIsProvenFromTheIndex(t *testing.T) {
	fake := newFakeCodex()
	fake.silentRename = true
	fake.hintOnlyWhenEmpty = true
	fake.ledger = t.TempDir()
	useCodexHomes(t, fake.ledger)
	warning, err := RenameCodex(
		context.Background(), fake, fakeTarget("cx-1-2-3", "%1"), newName, testTimings(), Trace{},
	)
	if err != nil || warning != "" || fake.name != newName {
		t.Fatalf("RenameCodex() = %q, %v, thread name %q, keys = %v", warning, err, fake.name, fake.keys)
	}
	if got := countKey(fake.keys, "literal:"+codexRenameCommand); got != 1 {
		t.Fatalf(
			"%s typed %d times, want once — a proven rename is never retried: %v",
			codexRenameCommand,
			got,
			fake.keys,
		)
	}
}

// TestCodexRenameOfANamedThreadFindsItsRetitledModal: renaming a thread that
// already has a name (the post-/clear re-apply, any retry) opens the modal
// PRE-FILLED, and on 0.154 a filled field shows its title, not the hint. The
// modal is found by its title, so the rename goes through.
func TestCodexRenameOfANamedThreadFindsItsRetitledModal(t *testing.T) {
	fake := newFakeCodex()
	fake.name = "old name"
	fake.silentRename = true
	fake.hintOnlyWhenEmpty = true
	fake.ledger = t.TempDir()
	useCodexHomes(t, fake.ledger)
	warning, err := RenameCodex(
		context.Background(),
		fake,
		fakeTarget("cx-1-2-3", "cx-1-2-3"),
		"new name",
		testTimings(),
		Trace{},
	)
	if err != nil {
		t.Fatalf("RenameCodex() error = %v", err)
	}
	if warning != "" || fake.name != "new name" {
		t.Fatalf("warning = %q, thread name = %q, keys = %v", warning, fake.name, fake.keys)
	}
}

// TestCodexRenameThatCannotBeVerifiedSaysSo: when the ledger cannot be read
// and the screen shows nothing, the verdict is "could not verify" — never
// "unnamed" about a chat that may well be named — and the rename is not
// typed again into a modal that would only repeat the same blind step.
func TestCodexRenameThatCannotBeVerifiedSaysSo(t *testing.T) {
	fake := newFakeCodex()
	fake.silentRename = true
	// A ledger path that exists but cannot be read as a file.
	home := t.TempDir()
	if err := os.Mkdir(filepath.Join(home, "session_index.jsonl"), 0o700); err != nil {
		t.Fatal(err)
	}
	useCodexHomes(t, home)
	warning, err := RenameCodex(
		context.Background(), fake, fakeTarget("cx-1-2-3", "%1"), newName, testTimings(), Trace{},
	)
	if err != nil || !strings.Contains(warning, "could not verify") ||
		!strings.Contains(warning, "session_index.jsonl") || strings.Contains(warning, "unnamed") {
		t.Fatalf("RenameCodex() = %q, %v, want the unverifiable rename named with its cause", warning, err)
	}
	if got := countKey(fake.keys, "literal:"+codexRenameCommand); got != 1 {
		t.Fatalf("%s typed %d times, want once: %v", codexRenameCommand, got, fake.keys)
	}
}

// TestRenameModalOpenReadsOnlyTheDialog pins the dialog detector against the
// live 0.154 capture, and against its dangerous false positive: the title as
// transcript text under a live composer. Taking that for the dialog would
// clear and type the name into the composer — a prompt sent to the model.
func TestRenameModalOpenReadsOnlyTheDialog(t *testing.T) {
	livePrefilled := "────────────────\n\n▌ Rename thread\n▌ Generating a title suggestion…\n▌\n▌ PING_PROBE\n\n" +
		"Press enter to confirm or esc to go back\n"
	for _, test := range []struct {
		name    string
		capture string
		want    bool
	}{
		{name: "0.154 pre-filled dialog", capture: livePrefilled, want: true},
		{name: "empty-field dialog", capture: "codex\n▌ Name thread\n▌\n▌ Type a name and press Enter\n", want: true},
		{name: "title quoted in transcript under a live composer", capture: "• the dialog says\n▌ Rename thread\n› \n" + fakeStatusLine, want: false},
		{name: "title inside prose, no dialog", capture: "Rename thread is the dialog title\n", want: false},
		{name: "the /rename offer", capture: "codex\n› /rename\n  /rename  rename the current thread\n" + fakeStatusLine, want: false},
	} {
		if got := renameModalOpen(test.capture); got != test.want {
			t.Errorf("%s: renameModalOpen = %v, want %v", test.name, got, test.want)
		}
	}
}

// spawnStepClock is the clock of a spawn whose screen changes only when it is
// read: Now stands still and Sleep moves it on by the duration and returns, so
// a poll loop runs to its count at once. The embedded fake carries the timers
// no spawn wait arms.
type spawnStepClock struct {
	clock.Clock
	mu  sync.Mutex
	now time.Time
}

func newSpawnStepClock() *spawnStepClock {
	start := time.Unix(1_786_838_400, 0)
	return &spawnStepClock{Clock: clock.NewFake(start), now: start}
}

func (step *spawnStepClock) Now() time.Time {
	step.mu.Lock()
	defer step.mu.Unlock()
	return step.now
}

func (step *spawnStepClock) Sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	step.mu.Lock()
	defer step.mu.Unlock()
	step.now = step.now.Add(d)
	return nil
}
