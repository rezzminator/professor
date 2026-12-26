package picker

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/compose"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/fleet"
	fleetindex "github.com/rezzminator/professor/pfm/internal/index"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/store"
	"github.com/rezzminator/professor/pfm/internal/testwait"
	"github.com/rezzminator/professor/pfm/internal/ui"
	"github.com/rezzminator/professor/pfm/internal/workbench"
)

type slowIndexRunner struct {
	started chan struct{}
	release chan struct{}
	once    sync.Once
	mutex   sync.Mutex
	options []fleetindex.Options
}

type immediateIndexRunner struct {
	mutex   sync.Mutex
	options []fleetindex.Options
	err     error // what every pass answers beside its empty counters
}

func TestCanceledPickerRefreshExitsWithoutReportingARefreshFailure(t *testing.T) {
	jailTest(t)
	database, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := database.Close(); err != nil {
			t.Errorf("close database: %v", err)
		}
	}()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	updates := make(chan ui.Snapshot)
	var stderr bytes.Buffer
	streamFleetRefreshesWith(
		ctx,
		database,
		scanRequest{},
		fleet.PrintWarn(&stderr),
		&stderr,
		updates,
		refreshDependencies{},
	)

	if _, ok := <-updates; ok {
		t.Fatal("canceled refresh left its update channel open")
	}
	if got := stderr.String(); got != "" {
		t.Fatalf("canceled refresh wrote stderr=%q, want a quiet picker shutdown", got)
	}
}

func (runner *immediateIndexRunner) Run(
	_ context.Context,
	options fleetindex.Options,
) (fleetindex.Counters, error) {
	runner.mutex.Lock()
	runner.options = append(runner.options, options)
	runner.mutex.Unlock()
	return fleetindex.Counters{}, runner.err
}

// A pass in which one engine failed and the rest indexed warns and goes on
// listing: the stream neither stops nor reports a refresh failure.
func TestPickerRefreshStreamWarnsOnAPartialIndexAndKeepsRefreshing(t *testing.T) {
	jailTest(t)
	database, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := database.Close(); err != nil {
			t.Errorf("close database: %v", err)
		}
	}()
	ctx, cancel := context.WithCancel(testwait.Context(t))
	defer cancel()
	updates := make(chan ui.Snapshot, 1)
	var stderr bytes.Buffer
	var warned []string
	var warnedMutex sync.Mutex
	fake := clock.NewFake(time.Unix(1_800_000_000, 0))
	runner := &immediateIndexRunner{err: &fleetindex.PartialError{
		Failures: []error{errors.New("index engine oc: store unreadable")},
	}}
	go streamFleetRefreshesWith(
		ctx,
		database,
		scanRequest{},
		func(warning string) {
			warnedMutex.Lock()
			warned = append(warned, warning)
			warnedMutex.Unlock()
		},
		&stderr,
		updates,
		refreshDependencies{
			newIndexer: func(*store.Store) (indexRunner, error) { return runner, nil },
			clock:      fake,
		},
	)
	// The stream's every wait on fake is its pause between passes: three passes publish
	// once each pause has passed.
	for published := 0; published < 3; {
		snapshot, ok := nextRefreshSnapshot(t, "a pass to publish", updates, fake)
		if !ok {
			t.Fatalf("refresh stream closed before its third pass: %s", stderr.String())
		}
		if !snapshot.Refreshing {
			published++
		}
	}
	cancel()
	for range updates {
	}
	warnedMutex.Lock()
	defer warnedMutex.Unlock()
	if len(warned) == 0 || warned[0] != "project index: index engine oc: store unreadable" || stderr.Len() != 0 {
		t.Fatalf(
			"warnings %q, stderr %q; want the partial index warned first and no refresh failure",
			warned,
			stderr.String(),
		)
	}
}

func TestPickerRefreshStreamRepeatsAtTheBaseInterval(t *testing.T) {
	jailTest(t)
	database, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := database.Close(); err != nil {
			t.Errorf("close database: %v", err)
		}
	}()
	ctx, cancel := context.WithCancel(testwait.Context(t))
	defer cancel()
	updates := make(chan ui.Snapshot, 1)
	var stderr bytes.Buffer
	runner := &immediateIndexRunner{}
	fake := clock.NewFake(time.Unix(1_800_000_000, 0))
	go streamFleetRefreshesWith(
		ctx,
		database,
		scanRequest{},
		fleet.PrintWarn(&stderr),
		&stderr,
		updates,
		refreshDependencies{
			newIndexer: func(*store.Store) (indexRunner, error) {
				return runner, nil
			},
			clock: fake,
		},
	)
	// The opening pass publishes first; a nil activity clock never backs off, so
	// a second pass is due one fleetRefreshInterval after it.
	for settled := false; !settled; {
		snapshot, ok := nextRefreshSnapshot(t, "the opening pass to publish", updates, fake)
		if !ok {
			t.Fatalf("refresh stream closed after initial scan: %s", stderr.String())
		}
		settled = !snapshot.Refreshing
	}
	for settled := false; !settled; {
		snapshot, ok := nextRefreshSnapshot(t, "the recurring pass to publish", updates, fake)
		if !ok {
			t.Fatalf("refresh stream closed before recurring scan: %s", stderr.String())
		}
		settled = !snapshot.Refreshing
	}

	cancel()
	for range updates {
	}
	runner.mutex.Lock()
	options := append([]fleetindex.Options(nil), runner.options...)
	runner.mutex.Unlock()
	if len(options) < 2 {
		t.Fatalf("routine picker index stages = %#v, want initial and recurring priority passes", options)
	}
	for index, option := range options {
		if !option.PriorityOnly || option.Full {
			t.Fatalf("routine picker index stage %d walked the whole corpus: %#v", index, option)
		}
	}
}

// nextRefreshSnapshot receives the stream's next snapshot (open false once it
// closed). A stream that waits only on its own timers has each one it arms
// pass at once on fake: every wait on fake is the stream's pause between
// passes, and what the test waits for is made by the stream itself.
func nextRefreshSnapshot(
	t *testing.T,
	what string,
	updates <-chan ui.Snapshot,
	fake *clock.Fake,
) (snapshot ui.Snapshot, open bool) {
	t.Helper()
	testwait.Until(t, "a snapshot while "+what, func() (bool, string) {
		select {
		case snapshot, open = <-updates:
			return true, ""
		default:
		}
		if step, due := fake.NextDue(); due {
			fake.Advance(step)
		}
		return false, fake.String()
	})
	return snapshot, open
}

func (runner *slowIndexRunner) Run(
	ctx context.Context,
	options fleetindex.Options,
) (fleetindex.Counters, error) {
	runner.mutex.Lock()
	runner.options = append(runner.options, options)
	runner.mutex.Unlock()
	blocked := false
	runner.once.Do(func() {
		close(runner.started)
		blocked = true
	})
	if blocked {
		select {
		case <-runner.release:
		case <-ctx.Done():
			return fleetindex.Counters{}, ctx.Err()
		}
	}
	return fleetindex.Counters{}, nil
}

// seedTranscriptRows indexes rows transcripts named prefix-NNNNNNNN, each with a first prompt and
// the working directory the test runs in.
func seedTranscriptRows(tb testing.TB, database *store.Store, prefix string, rows int) {
	tb.Helper()
	cwd, err := os.Getwd()
	if err != nil {
		tb.Fatal(err)
	}
	if err := database.Batch(
		context.Background(),
		rows,
		func(tx *store.ImmediateTx, start, end int) error {
			for index := start; index < end; index++ {
				if err := tx.UpsertTranscript(context.Background(), store.Transcript{
					UUID:        fmt.Sprintf("%s-%08d", prefix, index),
					Path:        fmt.Sprintf("/jail/%s-%08d.jsonl", prefix, index),
					Size:        1024,
					MTimeNS:     int64(index + 1),
					CWD:         cwd,
					FirstPrompt: fmt.Sprintf("%s row %08d", prefix, index),
					PromptCount: 1,
				}); err != nil {
					return err
				}
			}
			return nil
		},
	); err != nil {
		tb.Fatal(err)
	}
}

// The first frame a 5,000-row cache paints before any index pass has run: its number is the
// cost the picker's open pays, measured here and never judged by a test.
func BenchmarkCachedFirstPaint(b *testing.B) {
	jailTest(b)
	database, err := store.Open()
	if err != nil {
		b.Fatal(err)
	}
	defer func() {
		if err := database.Close(); err != nil {
			b.Errorf("close database: %v", err)
		}
	}()
	seedTranscriptRows(b, database, "cached", 5_000)
	b.ResetTimer()
	for range b.N {
		cached, err := scanFleetCached(context.Background(), database, scanRequest{})
		if err != nil {
			b.Fatal(err)
		}
		if view := ui.NewModel(cached.Snapshot).View(); view.Content == "" {
			b.Fatal("cached first frame is empty")
		}
	}
}

func TestCachedFirstPaintWhileIndexRefreshIsSlow(t *testing.T) {
	jailTest(t)
	database, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := database.Close(); err != nil {
			t.Errorf("close database: %v", err)
		}
	}()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	const rows = 5_000
	seedTranscriptRows(t, database, "cached", rows)

	request := scanRequest{}
	cached, err := scanFleetCached(context.Background(), database, request)
	if err != nil {
		t.Fatal(err)
	}
	// Every seeded chat plus the new row: the default view lists them all.
	if len(cached.Snapshot.Rows) != rows+1 ||
		cached.Snapshot.KilledCount != 0 ||
		cached.Snapshot.SuppressedCount != 0 {
		t.Fatalf(
			"cached snapshot rows/killed/empty=%d/%d/%d, want %d/0/0",
			len(cached.Snapshot.Rows),
			cached.Snapshot.KilledCount,
			cached.Snapshot.SuppressedCount,
			rows+1,
		)
	}
	model := ui.NewModel(cached.Snapshot)
	if view := model.View(); view.Content == "" {
		t.Fatal("cached first frame is empty")
	}

	runner := &slowIndexRunner{
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	updates := make(chan ui.Snapshot, 1)
	refreshContext, cancel := context.WithCancel(context.Background())
	before := runtime.NumGoroutine()
	var stderr bytes.Buffer
	go streamFleetRefreshesWith(
		refreshContext,
		database,
		request,
		fleet.PrintWarn(&stderr),
		&stderr,
		updates,
		refreshDependencies{
			newIndexer: func(*store.Store) (indexRunner, error) {
				return runner, nil
			},
			// The test reads the opening passes only: the cadence timer parks on a fake that never moves.
			clock: clock.NewFake(time.Unix(1_800_000_000, 0)),
		},
	)
	gathered, ok := <-updates
	if !ok {
		t.Fatalf("refresh ended before gather: %s", stderr.String())
	}
	testwait.Receive(t, "the slow project index to start asynchronously", runner.started)
	follow := model.SelectedKey()
	updated, command := model.Update(ui.RefreshMsg{Snapshot: gathered})
	if command != nil {
		t.Fatal("gather refresh returned a command")
	}
	model = updated.(ui.Model)
	if model.SelectedKey() != follow {
		t.Fatalf("gather refresh moved cursor from %q to %q", follow, model.SelectedKey())
	}
	close(runner.release)
	for {
		snapshot, ok := <-updates
		if !ok {
			t.Fatalf("refresh stream ended before indexed frame: %s", stderr.String())
		}
		updated, _ = model.Update(ui.RefreshMsg{Snapshot: snapshot})
		model = updated.(ui.Model)
		if model.SelectedKey() != follow {
			t.Fatalf("index refresh moved cursor from %q to %q", follow, model.SelectedKey())
		}
		if !snapshot.Refreshing {
			break
		}
	}
	cancel()
	for range updates {
	}
	runner.mutex.Lock()
	options := append([]fleetindex.Options(nil), runner.options...)
	runner.mutex.Unlock()
	if len(options) != 1 ||
		!options[0].PriorityOnly ||
		options[0].PriorityCWD != cwd {
		t.Fatalf("async index stages = %#v", options)
	}
	runtime.GC()
	after := runtime.NumGoroutine()
	if after > before+1 {
		t.Fatalf("async refresh leaked goroutines: before=%d after=%d", before, after)
	}
	t.Logf(
		"STRESS cached_rows=%d slow_index_async=true refreshes=3 priority_only=true cursor_follow=true goroutines=%d/%d",
		rows,
		before,
		after,
	)
}

func TestAsyncCallerRefreshStormPreservesCursorAndGoroutines(t *testing.T) {
	jailTest(t)
	database, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := database.Close(); err != nil {
			t.Errorf("close database: %v", err)
		}
	}()
	const rows = 256
	seedTranscriptRows(t, database, "storm", rows)
	request := scanRequest{}
	cached, err := scanFleetCached(context.Background(), database, request)
	if err != nil {
		t.Fatal(err)
	}
	cached.Snapshot.InitialCursorID = cached.Snapshot.Rows[len(cached.Snapshot.Rows)/2].ID
	model := ui.NewModel(cached.Snapshot)
	follow := model.SelectedKey()
	before := runtime.NumGoroutine()
	const storms = 100
	for storm := 0; storm < storms; storm++ {
		stormContext, cancelStorm := context.WithCancel(context.Background())
		updates := make(chan ui.Snapshot, 1)
		stormStderr := &bytes.Buffer{}
		go streamFleetRefreshesWith(
			stormContext,
			database,
			request,
			fleet.PrintWarn(stormStderr),
			stormStderr,
			updates,
			refreshDependencies{
				newIndexer: func(*store.Store) (indexRunner, error) {
					return &immediateIndexRunner{}, nil
				},
				clock: clock.NewFake(time.Unix(1_800_000_000, 0)),
			},
		)
		for {
			snapshot, ok := <-updates
			if !ok {
				t.Fatalf("storm %d refresh stream ended early: %s", storm, stormStderr.String())
			}
			updated, command := model.Update(ui.RefreshMsg{Snapshot: snapshot})
			if command != nil {
				t.Fatalf("storm %d refresh returned command", storm)
			}
			model = updated.(ui.Model)
			if model.SelectedKey() != follow {
				t.Fatalf(
					"storm %d moved cursor from %q to %q",
					storm,
					follow,
					model.SelectedKey(),
				)
			}
			if !snapshot.Refreshing {
				break
			}
		}
		cancelStorm()
		for range updates {
		}
	}
	runtime.GC()
	after := runtime.NumGoroutine()
	if after > before+1 {
		t.Fatalf("refresh storm leaked goroutines: before=%d after=%d", before, after)
	}
	t.Logf(
		"STRESS async_caller_storms=%d messages=%d cursor_follow=true goroutines=%d/%d",
		storms,
		storms*3,
		before,
		after,
	)
}

// TestPrimaryAccountSetGetDirectly exercises the fleet API used by the
// main-package primary-get and primary-set adapters without coupling picker
// tests back to those binary dispatchers.
func TestPrimaryAccountSetGetDirectly(t *testing.T) {
	home := t.TempDir()
	values := paths.Values{
		Home:    home,
		StateDB: filepath.Join(home, ".local", "state", "pfm", "pfm.db"),
	}
	machine := config.Defaults(home, []string{
		filepath.Join(home, ".cc", "1", "projects"),
		filepath.Join(home, ".cc", "2", "projects"),
	})
	rt := config.Runtime{Config: machine, Paths: values}

	if err := fleet.SetPrimaryAccount(rt.Paths, rt.Config, 2); err != nil {
		t.Fatalf("SetPrimaryAccount(2): %v", err)
	}
	if got, err := fleet.PrimaryAccount(rt.Paths, rt.Config); err != nil || got != 2 {
		t.Fatalf("PrimaryAccount() = %d, %v, want the persisted account 2, nil", got, err)
	}

	// An off-roster account is refused, and refused BEFORE anything
	// persists — the CLI reports the failure rather than the shim's old
	// fail-open silence.
	if err := fleet.SetPrimaryAccount(rt.Paths, rt.Config, 9); err == nil {
		t.Fatal("SetPrimaryAccount(9) accepted an off-roster account")
	}
	if got, err := fleet.PrimaryAccount(rt.Paths, rt.Config); err != nil || got != 2 {
		t.Fatalf("PrimaryAccount() after refused switch = %d, %v, want 2, nil", got, err)
	}
}

// TestPrimaryWritebackIgnoresTheUnsetSentinel fixtures the crash `pfm ls`
// hit live: 0 is ui.Outcome's zero value for PrimaryAccount, never a real
// account (accounts start at 1), so it must never reach fleet.SetPrimaryAccount
// — which correctly rejects it, but aborting the whole `pfm ls` run over a
// value nobody chose is the bug. A cancelled picker and a no-op reselect of
// the already-current account must skip the write for the same reason: there
// is nothing deliberate to persist.
func TestPrimaryWritebackIgnoresTheUnsetSentinel(t *testing.T) {
	cases := []struct {
		name        string
		kind        ui.OutcomeKind
		account     int
		current     int
		wantShould  bool
		wantAccount int
	}{
		{"unset sentinel on an otherwise-real outcome", ui.OutcomeSelected, 0, 2, false, 0},
		{"cancelled never writes, even with a real account", ui.OutcomeCancelled, 3, 1, false, 0},
		{"unchanged primary has nothing to persist", ui.OutcomeSelected, 2, 2, false, 0},
		{"a deliberate switch persists", ui.OutcomeSelected, 3, 1, true, 3},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			account, should := primaryWriteback(testCase.kind, testCase.account, testCase.current)
			if should != testCase.wantShould || account != testCase.wantAccount {
				t.Fatalf(
					"primaryWriteback(%v, %d, %d) = (%d, %v), want (%d, %v)",
					testCase.kind, testCase.account, testCase.current,
					account, should,
					testCase.wantAccount, testCase.wantShould,
				)
			}
		})
	}
}

// TestPrimaryWritebackSentinelNeverHitsTheRosterCheck proves the failure mode
// end to end: routing the unset sentinel through fleet.SetPrimaryAccount (what
// runLS did before primaryWriteback existed) reproduces the exact live
// error, "primary account 0 is not in the configured roster" — and confirms
// primaryWriteback's whole point is keeping that call from ever happening.
func TestPrimaryWritebackSentinelNeverHitsTheRosterCheck(t *testing.T) {
	home := t.TempDir()
	values := paths.Values{Home: home, StateDB: filepath.Join(home, ".local", "state", "pfm", "pfm.db")}
	machine := config.Defaults(home, []string{
		filepath.Join(home, ".cc", "1", "projects"),
		filepath.Join(home, ".cc", "2", "projects"),
		filepath.Join(home, ".cc", "3", "projects"),
	})

	if err := fleet.SetPrimaryAccount(values, machine, 0); err == nil {
		t.Fatal("fleet.SetPrimaryAccount(0) accepted the sentinel — roster check regressed")
	}

	current, err := fleet.PrimaryAccount(values, machine)
	if err != nil {
		t.Fatal(err)
	}
	if _, should := primaryWriteback(ui.OutcomeSelected, 0, current); should {
		t.Fatal("primaryWriteback let the unset sentinel through — runLS would still crash")
	}
}

func pickerWorkbenchFixture(t *testing.T) (string, string, *store.Store, paths.Values) {
	t.Helper()
	jailTest(t)
	root := filepath.Join(t.TempDir(), "acme")
	dir := filepath.Join(root, "docs", "scribe")
	for _, sub := range []string{filepath.Join(root, ".git"), filepath.Join(root, ".professor"), filepath.Join(dir, ".professor")} {
		if err := os.MkdirAll(sub, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for path, body := range map[string]string{
		filepath.Join(root, ".professor", "baseline.json"): "{}",
		paths.WorkbenchManifest(dir):                       `{"prompt":"scribe.md","title":"Scribe"}`,
		filepath.Join(dir, ".professor", "scribe.md"):      "You are scribe.",
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	database, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Error(err)
		}
	})
	values, err := config.ResolvePaths()
	if err != nil {
		t.Fatal(err)
	}
	return root, dir, database, values
}

func TestPickerWorkbenchCachedFirstFrame(t *testing.T) {
	root, dir, database, values := pickerWorkbenchFixture(t)
	if err := workbench.WriteCache(
		paths.WorkbenchCache(values),
		[]workbench.Bench{workbench.LoadBench(dir, root)},
		nil,
	); err != nil {
		t.Fatal(err)
	}
	cached, err := scanFleetCached(context.Background(), database, scanRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range cached.Snapshot.Rows {
		if row.Workbench == dir && row.Kind == compose.NewClaude && row.Project == "acme › Scribe" {
			return
		}
	}
	t.Fatalf("first frame lacks cached bench: %#v", cached.Snapshot.Rows)
}

func TestPickerWorkbenchRefreshDiscoversAndCaches(t *testing.T) {
	for _, corrupt := range []bool{false, true} {
		t.Run(fmt.Sprint(corrupt), func(t *testing.T) {
			root, dir, database, values := pickerWorkbenchFixture(t)
			t.Chdir(t.TempDir())
			if corrupt {
				if err := os.WriteFile(
					filepath.Join(filepath.Dir(values.CacheDB), "workbenches.json"),
					[]byte("{broken"),
					0o600,
				); err != nil {
					t.Fatal(err)
				}
			}
			if err := database.UpsertTranscript(
				context.Background(),
				store.Transcript{UUID: "A", Path: "/jail/A.jsonl", CWD: root, Size: 10, PromptCount: 1, MTimeNS: 900},
			); err != nil {
				t.Fatal(err)
			}
			cached, err := scanFleetCached(context.Background(), database, scanRequest{})
			if err != nil {
				t.Fatal(err)
			}
			request := scanRequest{RepoRoots: cached.Output.RepoRoots()}
			ctx, cancel := context.WithCancel(context.Background())
			updates := make(chan ui.Snapshot, 1)
			var stderr bytes.Buffer
			go streamFleetRefreshesWith(
				ctx,
				database,
				request,
				fleet.PrintWarn(&stderr),
				&stderr,
				updates,
				refreshDependencies{
					newIndexer: func(*store.Store) (indexRunner, error) { return &immediateIndexRunner{}, nil },
					// The test reads the opening pass only: the cadence timer parks on a fake that never moves.
					clock: clock.NewFake(time.Unix(1_800_000_000, 0)),
				},
			)
			var first ui.Snapshot
			select {
			case first = <-updates:
			case <-testwait.Context(t).Done():
				cancel()
				for range updates {
				}
				t.Fatal("refresh timed out")
			}
			cancel()
			for range updates {
			}
			found := false
			for _, row := range first.Rows {
				if row.Workbench == dir && row.Kind == compose.NewClaude {
					found = true
				}
			}
			if !found {
				t.Fatalf("first refresh lacks discovered bench: %#v; %s", first.Rows, stderr.String())
			}
			benches, faults, err := workbench.ReadCache(paths.WorkbenchCache(values))
			if err != nil || len(benches) != 1 || benches[0].Dir != dir || len(faults) != 0 {
				t.Fatalf("refresh cache = %v, %v, %v", benches, faults, err)
			}
		})
	}
}

func TestPickerWorkbenchRefreshWalkErrors(t *testing.T) {
	root, dir, database, values := pickerWorkbenchFixture(t)
	t.Chdir(root)
	fault := workbench.WalkError{
		Root: root,
		Path: filepath.Join(root, "docs", "locked"),
		Err:  errors.New("permission denied"),
	}
	ctx, cancel := context.WithCancel(context.Background())
	updates := make(chan ui.Snapshot, 1)
	var stderr bytes.Buffer
	go streamFleetRefreshesWith(
		ctx,
		database,
		scanRequest{},
		fleet.PrintWarn(&stderr),
		&stderr,
		updates,
		refreshDependencies{
			newIndexer: func(*store.Store) (indexRunner, error) { return &immediateIndexRunner{}, nil },
			discover: func(ctx context.Context, roots []string) ([]workbench.Bench, []workbench.WalkError, error) {
				benches, _, err := workbench.Discover(ctx, roots)
				return benches, []workbench.WalkError{fault}, err
			},
			// The loop the first pass starts arms its cadence on this clock,
			// which nothing moves: the test reads only the first snapshot.
			clock: clock.NewFake(time.Unix(1_800_000_000, 0)),
		},
	)
	var first ui.Snapshot
	select {
	case first = <-updates:
	case <-testwait.Context(t).Done():
		cancel()
		for range updates {
		}
		t.Fatal("refresh timed out")
	}
	cancel()
	for range updates {
	}
	found := false
	for _, row := range first.Rows {
		if row.Kind == compose.WorkbenchInvalid && row.Project == "acme" && row.Name == fault.Error() {
			found = true
		}
	}
	if !found {
		t.Fatalf("refresh lacks walk error: %#v; %s", first.Rows, stderr.String())
	}
	benches, faults, err := workbench.ReadCache(paths.WorkbenchCache(values))
	if err != nil || len(benches) != 1 || benches[0].Dir != dir || len(faults) != 1 ||
		faults[0].Error() != fault.Error() {
		t.Fatalf("walk error cache = %v, %v, %v", benches, faults, err)
	}
}

// A repo root whose managed root cannot be resolved still names the directory
// the walk could not read, so the picker's error row says where to look.
func TestPickerWorkbenchRefreshNamesUnresolvableRoot(t *testing.T) {
	_, _, _, values := pickerWorkbenchFixture(t)
	t.Chdir(t.TempDir())
	looped := filepath.Join(t.TempDir(), "zeta")
	if err := os.MkdirAll(looped, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(".professor", filepath.Join(looped, ".professor")); err != nil {
		t.Fatal(err)
	}
	none := func(context.Context, []string) ([]workbench.Bench, []workbench.WalkError, error) {
		return nil, nil, nil
	}
	if err := refreshWorkbenches(context.Background(), scanRequest{RepoRoots: []string{looped}}, none); err != nil {
		t.Fatal(err)
	}
	_, faults, err := workbench.ReadCache(paths.WorkbenchCache(values))
	if err != nil || len(faults) != 1 || faults[0].Root != looped || faults[0].Path != looped ||
		!strings.Contains(faults[0].Error(), "could not read "+looped+": ") {
		t.Fatalf("cached faults = %#v, %v; want one naming %s", faults, err, looped)
	}
}

func TestPickerWorkbenchRefreshCachesDeletedDirectory(t *testing.T) {
	root, dir, _, values := pickerWorkbenchFixture(t)
	cwd := t.TempDir()
	t.Chdir(cwd)
	if err := os.Remove(cwd); err != nil {
		t.Fatal(err)
	}
	if err := refreshWorkbenches(context.Background(), scanRequest{RepoRoots: []string{root}}, nil); err != nil {
		t.Fatalf("refresh with a deleted discovery directory: %v", err)
	}
	benches, faults, err := workbench.ReadCache(paths.WorkbenchCache(values))
	if err != nil || len(benches) != 1 || benches[0].Dir != dir {
		t.Fatalf("cached benches = %#v, %v; want %s", benches, err, dir)
	}
	if len(faults) != 1 || faults[0].Root != "." || faults[0].Path != "." ||
		!strings.Contains(faults[0].Error(), "read workbench discovery directory") {
		t.Fatalf("cached faults = %#v; want one naming the unreadable discovery directory", faults)
	}

	// A walk that finished is saved even when the picker left meanwhile.
	leaving, leave := context.WithCancel(context.Background())
	if err := os.Remove(paths.WorkbenchCache(values)); err != nil {
		t.Fatal(err)
	}
	err = refreshWorkbenches(leaving, scanRequest{RepoRoots: []string{root}},
		func(_ context.Context, roots []string) ([]workbench.Bench, []workbench.WalkError, error) {
			found, faults, err := workbench.Discover(context.Background(), roots)
			leave()
			return found, faults, err
		})
	saved, _, readErr := workbench.ReadCache(paths.WorkbenchCache(values))
	if err != nil || readErr != nil || !reflect.DeepEqual(saved, benches) {
		t.Fatalf("cache after a whole walk as the picker left = %#v, %v, %v; want %#v", saved, err, readErr, benches)
	}

	// A picker on its way out stops the walk, and the cache keeps the last whole one.
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	err = refreshWorkbenches(ended, scanRequest{RepoRoots: []string{root}}, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("refresh cut short = %v, want %v", err, context.Canceled)
	}
	kept, _, err := workbench.ReadCache(paths.WorkbenchCache(values))
	if err != nil || !reflect.DeepEqual(kept, benches) {
		t.Fatalf("cache after a refresh cut short = %#v, %v; want %#v", kept, err, benches)
	}
}

// An `@` path that is missing or runs through a file is no place; one that
// could not be looked at is an error the picker names, never "no match".
func TestIsDirectorySeparatesNoPlaceFromAFailedLook(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name    string
		path    string
		want    bool
		wantErr bool
	}{
		{"a directory", root, true, false},
		{"a missing path", filepath.Join(root, "missing"), false, false},
		{"a file", file, false, false},
		{"a path through a file", filepath.Join(file, "child"), false, false},
		{"a name too long to look at", filepath.Join(root, strings.Repeat("n", 300)), false, true},
	} {
		got, err := isDirectory(test.path)
		if got != test.want || (err != nil) != test.wantErr {
			t.Errorf("%s: isDirectory = %t, %v; want %t, error %t", test.name, got, err, test.want, test.wantErr)
		}
	}
}

// The first refresh pass composes from the load the first frame handed it: the
// handed chat is in the opening snapshot though the index never held it.
func TestPickerFirstPassComposesFromTheHandedLoad(t *testing.T) {
	root := jailTest(t)
	database, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := database.Close(); err != nil {
			t.Errorf("close database: %v", err)
		}
	}()
	ctx, cancel := context.WithCancel(testwait.Context(t))
	defer cancel()
	updates := make(chan ui.Snapshot, 1)
	var stderr bytes.Buffer
	go streamFleetRefreshesWith(ctx, database, scanRequest{
		View: compose.AllView,
		indexed: &fleet.Data{Transcripts: []store.Transcript{{
			UUID: "handed", Path: filepath.Join(root, "handed.jsonl"), Size: 1, PromptCount: 1, CustomTitle: "HANDED",
		}}},
	}, fleet.PrintWarn(&stderr), &stderr, updates, refreshDependencies{
		newIndexer: func(*store.Store) (indexRunner, error) { return &immediateIndexRunner{}, nil },
		clock:      clock.NewFake(time.Unix(1_800_000_000, 0)),
	})
	var names []string
	select {
	case snapshot := <-updates:
		for _, row := range snapshot.Rows {
			if row.ID == "handed" {
				names = append(names, row.Name)
			}
		}
	case <-ctx.Done():
		t.Fatalf("no opening snapshot: %s", stderr.String())
	}
	cancel()
	for range updates {
	}
	if want := []string{"HANDED"}; !slices.Equal(names, want) {
		t.Fatalf("opening snapshot names %q for the handed chat, want %q (%s)", names, want, stderr.String())
	}
}
