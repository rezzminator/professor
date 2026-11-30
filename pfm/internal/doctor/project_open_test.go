package doctor

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/store"
	"github.com/rezzminator/professor/pfm/internal/testwait"
	"github.com/rezzminator/professor/pfm/internal/update"
)

// indexChatIn records one Claude transcript that ran in cwd in the cache
// database, the way a scanned chat does.
func indexChatIn(t *testing.T, cwds ...string) {
	t.Helper()
	database, err := store.Open(store.WithWarningWriter(io.Discard))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := database.Close(); err != nil {
			t.Fatal(err)
		}
	}()
	for index, cwd := range cwds {
		transcript := store.Transcript{
			UUID: "00000000-0000-0000-0000-00000000000" + string(rune('a'+index)),
			Path: filepath.Join(t.TempDir(), "t.jsonl"),
			CWD:  cwd,
		}
		if err := database.UpsertTranscript(context.Background(), transcript); err != nil {
			t.Fatal(err)
		}
	}
}

// TestDoctorWarnsOncePerProjectNamingEveryUnresolvedRow: every adopter project
// a chat ran in — found through the cache database's cwds, a flight worktree
// standing for its project — gets one warning row naming each UPDATED, NEW and
// RETIRED-NAME entry no verb closed; a project with every row closed prints
// none; a project whose baseline cannot be read says so; and none of it moves
// doctor's exit code.
func TestDoctorWarnsOncePerProjectNamingEveryUnresolvedRow(t *testing.T) {
	runtime := buildCleanDoctorHome(t)
	cwd := t.TempDir()
	t.Chdir(cwd)
	var before bytes.Buffer
	beforeCode := runDoctor(nil, &before, &bytes.Buffer{}, runtime)
	// A current directory under no baseline that holds a deprecated rule
	// copy: a project_updates warning line, never a machine warning.
	writeProjectUpdatesFixture(t, cwd, ".claude/rules/git-writes-through-gitter.md", "# a hand copy\n")

	blueprint := newProjectUpdatesStore(t)
	open := scaffoldAdopter(t, blueprint)
	broken := scaffoldAdopter(t, blueprint)
	writeProjectUpdatesFixture(t, broken, ".professor/baseline.json", "{not json")
	// closed was scaffolded from a blueprint that has moved nowhere since.
	closed := scaffoldAdopter(t, newProjectUpdatesStore(t))
	// DEPRECATED: a project copy of a rule that now ships machine-global gets
	// a warning line of its own, naming the file and its successor.
	deprecated := scaffoldAdopter(t, newProjectUpdatesStore(t))
	writeProjectUpdatesFixture(t, deprecated, ".claude/rules/git-writes-through-gitter.md", "# a project copy\n")
	// UPDATED: upstream moved a pinned template; NEW: upstream added one.
	writeProjectUpdatesFixture(t, blueprint, "templates/project/settings.json", "{\"changed\": true}\n")
	writeProjectUpdatesFixture(t, blueprint, "templates/project/commands/added.md", "# added upstream\n")
	if err := os.MkdirAll(filepath.Join(open, "sub", "dir"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(open, ".worktrees", "flight-x"), 0o700); err != nil {
		t.Fatal(err)
	}
	indexChatIn(
		t,
		filepath.Join(open, "sub", "dir"),
		filepath.Join(open, ".worktrees", "flight-x"),
		closed,
		deprecated,
		broken,
		filepath.Join(t.TempDir(), "no-project"),
		filepath.Join(t.TempDir(), "deleted-since"),
	)

	var stdout, stderr bytes.Buffer
	code := runDoctor(nil, &stdout, &stderr, runtime)
	out := stdout.String()
	if code != beforeCode {
		t.Fatalf(
			"doctor code %d with unresolved projects, %d without — the rows must not move it:\n%s",
			code,
			beforeCode,
			out,
		)
	}
	rows := 0
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "doctor: warning project_updates root=") {
			rows++
		}
	}
	if rows != 4 {
		t.Fatalf(
			"project_updates warning rows = %d, want 4 (the open, both deprecated and the unreadable ones):\n%s",
			rows,
			out,
		)
	}
	for _, want := range []string{
		"doctor: warning project_updates root=" + open + " unresolved=2 — ",
		"UPDATED .claude/settings.json",
		"NEW project/commands/added.md",
		"pfm doctor --project-updates --root " + open,
		"doctor: warning project_updates root=" + broken + " UNREADABLE: ",
		"doctor: warning project_updates root=" + deprecated + " DEPRECATED .claude/rules/git-writes-through-gitter.md" +
			" — replaced by the machine-global rule ~/.claude/rules/git-writes-through-gitter.md, so the project loads" +
			" the rule twice — move any project-only lines into their own rule, then delete" +
			" .claude/rules/git-writes-through-gitter.md (it has no pin)\n",
		"doctor: warning project_updates root=" + cwd + " DEPRECATED .claude/rules/git-writes-through-gitter.md — ",
		"doctor: project_updates projects=5 unresolved=4 ",
		"doctor: machine checks clean; project_updates warnings=4\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("doctor output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "root="+closed) {
		t.Errorf("a project with every row closed got a row:\n%s", out)
	}
	if strings.Count(out, "root="+open) != 1 {
		t.Errorf(
			"the open project is named %d times, want once (worktree and subdirectory cwds fold into it):\n%s",
			strings.Count(out, "root="+open),
			out,
		)
	}
}

// TestDoctorSaysSoWhenTheChatIndexCannotBeRead: with no readable chat index the
// ledger names the failure and still checks the project the current directory
// is in — never a shorter list that reads as "no projects".
func TestDoctorSaysSoWhenTheChatIndexCannotBeRead(t *testing.T) {
	blueprint := newProjectUpdatesStore(t)
	open := scaffoldAdopter(t, blueprint)
	writeProjectUpdatesFixture(t, blueprint, "templates/project/commands/added.md", "# added upstream\n")
	t.Chdir(open)

	var stdout bytes.Buffer
	warnings := printOpenProjectsDoctor(
		context.Background(), &stdout, nil, errors.New("pfm.db is locked"),
		stageRetiredLists(t, t.TempDir(), `{}`), &paths.MapEnv{},
	)
	if got, want := fmt.Sprintf(
		"%d %s",
		warnings,
		rooted(stdout.String(), open),
	), "2 doctor: warning project_updates chat index unreadable (pfm.db is locked); only the chats it did read are checked, plus the current directory\ndoctor: warning project_updates root={root} unresolved=1 — NEW project/commands/added.md — close each with a pfm update verb: pfm doctor --project-updates --root {root}\ndoctor: project_updates projects=1 unresolved=1 (every project a chat ran in; pfm doctor --project-updates --root DIR lists the rows)\n"; got != want {
		t.Errorf("warnings and output = %q, want %q", got, want)
	}
}

// TestDoctorAbsentChatIndexIsNoAdvisoryWarning: a fresh host's chat index was
// never created, so it holds no chat; the row prints, but nothing is counted
// and doctor still ends `clean`.
func TestDoctorAbsentChatIndexIsNoAdvisoryWarning(t *testing.T) {
	t.Chdir(t.TempDir())
	var stdout bytes.Buffer
	absent := fmt.Errorf("cache database /x/pfm-cache.db: %w", fleetdb.ErrAbsent)
	if warnings := printOpenProjectsDoctor(
		context.Background(),
		&stdout,
		nil,
		absent,
		t.TempDir(),
		&paths.MapEnv{},
	); warnings != 0 {
		t.Errorf("warnings=%d, want 0 for an absent chat index:\n%s", warnings, stdout.String())
	}
	if !strings.Contains(stdout.String(), "chat index unreadable (cache database /x/pfm-cache.db: database absent)") {
		t.Errorf("the absent index row is gone:\n%s", stdout.String())
	}
}

// TestDoctorLedgerSkipsInUpdateHealthChild: pfm update's doctor child sets
// the host-only marker and names the skipped ledger, never a silent absence.
func TestDoctorLedgerSkipsInUpdateHealthChild(t *testing.T) {
	t.Chdir(t.TempDir())
	var stdout bytes.Buffer
	env := &paths.MapEnv{Values: map[string]string{update.DoctorHostOnlyEnv: "1"}}
	if warnings := printOpenProjectsDoctor(
		context.Background(),
		&stdout,
		nil,
		errors.New("pfm.db is locked"),
		t.TempDir(),
		env,
	); warnings != 0 {
		t.Errorf("warnings=%d, want 0 when the ledger is skipped", warnings)
	}
	skipped := "doctor: project_updates skipped (machine-update health check: PFM_UPDATE_DOCTOR_HOST_ONLY=1)\n"
	if got := stdout.String(); got != skipped {
		t.Errorf("output=%q, want only the explicit skip line", got)
	}
}

// TestDoctorLedgerFoldsSpellingsAndNamesWhatItCannotInspect: doctor run from
// inside a flight worktree (which carries its own copy of the baseline) and a
// chat recorded under a symlinked spelling both name the one project they
// belong to; a directory or baseline that cannot be inspected for any cause
// but absence (a symlink loop) is an UNREADABLE row counted among the
// projects, never dropped from the list.
func TestDoctorLedgerFoldsSpellingsAndNamesWhatItCannotInspect(t *testing.T) {
	blueprint := newProjectUpdatesStore(t)
	open := scaffoldAdopter(t, blueprint)
	writeProjectUpdatesFixture(t, blueprint, "templates/project/commands/added.md", "# added upstream\n")
	baseline, err := os.ReadFile(filepath.Join(open, ".professor", "baseline.json"))
	if err != nil {
		t.Fatal(err)
	}
	worktree := filepath.Join(open, ".worktrees", "flight-x")
	writeProjectUpdatesFixture(t, worktree, ".professor/baseline.json", string(baseline))
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(open, alias); err != nil {
		t.Fatal(err)
	}
	looped := t.TempDir()
	if err := os.MkdirAll(filepath.Join(looped, ".professor"), 0o700); err != nil {
		t.Fatal(err)
	}
	loopedBaseline := filepath.Join(looped, ".professor", "baseline.json")
	if err := os.Symlink(loopedBaseline, loopedBaseline); err != nil {
		t.Fatal(err)
	}
	loopedCwd := filepath.Join(t.TempDir(), "loop")
	if err := os.Symlink(loopedCwd, loopedCwd); err != nil {
		t.Fatal(err)
	}
	t.Chdir(worktree)

	roots, unreadable := adopterRoots([]string{worktree, alias, open, looped, loopedCwd})
	if len(roots) != 1 || roots[0] != open {
		t.Errorf("roots = %q, want only %q (worktree and symlinked spellings fold into it)", roots, open)
	}
	if len(unreadable) != 2 || !strings.Contains(strings.Join(unreadable, ""), "cwd="+looped+" UNREADABLE: ") ||
		!strings.Contains(strings.Join(unreadable, ""), "cwd="+loopedCwd+" UNREADABLE: ") {
		t.Errorf("unreadable rows = %q, want one for %s and one for %s", unreadable, looped, loopedCwd)
	}

	var stdout bytes.Buffer
	home := stageRetiredLists(t, t.TempDir(), `{}`)
	printOpenProjectsDoctor(context.Background(), &stdout, nil, nil, home, &paths.MapEnv{})
	if strings.Count(stdout.String(), "root=") != 1 ||
		!strings.Contains(stdout.String(), "root="+open+" unresolved=1 ") {
		t.Errorf("doctor run inside the worktree must name its project once:\n%s", stdout.String())
	}
}

// TestDoctorLedgerBoundsAProjectThatNeverAnswers: a project whose baseline is
// a FIFO blocks its report forever; the ledger gives it an UNREADABLE
// timed-out row at the deadline and still prints every other project's row,
// its retired-name hits folded per file.
func TestDoctorLedgerBoundsAProjectThatNeverAnswers(t *testing.T) {
	blueprint := newProjectUpdatesStore(t)
	open := scaffoldAdopter(t, blueprint)
	writeProjectUpdatesFixture(t, blueprint, "templates/project/commands/added.md", "# added upstream\n")
	writeProjectUpdatesFixture(t, open, "scripts/legacy.sh", "#!/bin/sh\nclaude -p '/wave:refine'\n")
	stuck := t.TempDir()
	if err := os.MkdirAll(filepath.Join(stuck, ".professor"), 0o700); err != nil {
		t.Fatal(err)
	}
	fifo := filepath.Join(stuck, ".professor", "baseline.json")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		// Release the abandoned reader: a writer that opens and closes gives it EOF.
		if writer, err := os.OpenFile(fifo, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			_ = writer.Close()
		}
	})
	previous := openProjectDeadline
	openProjectDeadline = 2 * time.Second
	t.Cleanup(func() { openProjectDeadline = previous })

	fake := clock.NewFake(time.Now())
	t.Cleanup(swapOpenProjectTimer(fake))
	home := stageRetiredLists(t, t.TempDir(), waveRetired)
	built := make(chan []string, 1)
	go func() { built <- buildOpenProjectRows([]string{open, stuck}, home) }()
	// The deadline fires only once the answering project's row is in: its
	// worker has exited and the ledger is parked on the stuck one alone. A
	// clock stepped while the answering worker still waits on git or a read
	// would time out a project that answers.
	testwait.Until(t, "the answering project's row to be in and the ledger parked on the stuck project",
		ledgerParkedOnOneWorker)
	fake.Advance(openProjectDeadline)
	rows, _ := testwait.Receive(t, "the ledger to give up on the stuck project", built)
	want := "doctor: warning project_updates root=" + open + " unresolved=2 — NEW project/commands/added.md · " +
		"RETIRED-NAME scripts/legacy.sh×1 — close each with a pfm update verb: pfm doctor --project-updates --root " +
		open + "\n"
	if rows[0] != want {
		t.Errorf("the answering project's row = %q, want %q", rows[0], want)
	}
	if rows[1] != "doctor: warning project_updates root="+stuck+" UNREADABLE: report not built within 2s\n" {
		t.Errorf("the stuck project's row = %q, want the timed-out UNREADABLE row", rows[1])
	}
}

func TestDoctorUpdateHealthSkipsOnlyTheHostLedger(t *testing.T) {
	t.Setenv("PFM_UPDATE_DOCTOR_HOST_ONLY", "1")
	runtime := buildCleanDoctorHome(t)
	stageRetiredClone(t, runtime.Paths.Home, waveRetired)
	t.Chdir(t.TempDir())
	blueprint := newProjectUpdatesStore(t)
	project := scaffoldAdopter(t, blueprint)
	writeProjectUpdatesFixture(t, project, "notes.md", "run /wave\n")
	indexChatIn(t, project)
	var health, report bytes.Buffer
	runDoctor(nil, &health, &bytes.Buffer{}, runtime)
	if got, want := doctorRows(
		health.String(),
		"doctor: project_updates",
	), "doctor: project_updates skipped (machine-update health check: PFM_UPDATE_DOCTOR_HOST_ONLY=1)\n"; got != want {
		t.Errorf("update health rows = %q, want %q", got, want)
	}
	code := runDoctor([]string{"--project-updates", "--root", project}, &report, &bytes.Buffer{}, runtime)
	if got, want := fmt.Sprintf(
		"%d %s",
		code,
		rooted(report.String(), project),
	), "1 professor: {root}  blueprint self-hosted@unknown → self-hosted@unknown\n  current       3\n  ignored       0\n  UPDATED       0\n  NEW           0\n  GONE-UPSTREAM 0\n  MOVED         0\n  LOCAL-DELETED 0\n  DEPRECATED    0\n  RETIRED-NAME  1\n    notes.md:1   /wave — retired command, now the flights:foreman agent\n  every row ends in a verb; re-run this report until it ends `clean` — a row left open is not a decision:\n    · UPDATED         port the intent of each upstream commit, then pfm update pin <local>; keeping your version on purpose: pfm update pin <local> --keep \"<what you did not take, and why>\"\n    · NEW             adopt, then pfm update pin --template <template> <local>; not for this project: pfm update ignore <template>\n    · GONE-UPSTREAM   pfm update drop <local>\n    · LOCAL-DELETED   restore the file, or pfm update drop <local> then pfm update ignore <template> (a dropped pin's template reads NEW); MOVED and DEPRECATED: the verbs on the row\n    · RETIRED-NAME    edit the line to its successor; a mention that must stay: pfm update accept <path> --reason \"<why>\" [--name <name>]\n    · INCOMPLETE      inspect the unscanned text; accept reviewed coverage: pfm update accept <path> --coverage --reason \"<why>\"; read failures must be fixed\n  run the verbs one at a time: each rewrites .professor/baseline.json\nREVIEW REQUIRED — 1 items; nothing was written.\n"; got != want {
		t.Errorf("explicit report = %q, want %q", got, want)
	}
}

type ledgerDeadlineRunner struct {
	deps.Runner
	entered   chan struct{}
	cancelled chan error
	release   chan struct{}
}

func (runner *ledgerDeadlineRunner) Run(ctx context.Context, _ []string, _ deps.RunOptions) (deps.RunResult, error) {
	select {
	case runner.entered <- struct{}{}:
	default:
	}
	select {
	case <-ctx.Done():
		runner.cancelled <- ctx.Err()
		return deps.RunResult{}, ctx.Err()
	case <-runner.release:
		return deps.RunResult{}, errors.New("fixture released")
	}
}

func TestDoctorLedgerCancelsGitWithItsDeadline(t *testing.T) {
	root := scaffoldAdopter(t, newProjectUpdatesStore(t))
	runner := &ledgerDeadlineRunner{
		entered: make(chan struct{}, 1), cancelled: make(chan error, 1), release: make(chan struct{}),
	}
	t.Cleanup(func() { close(runner.release) })
	t.Cleanup(update.StubRunnerForTest(runner))
	previous := openProjectDeadline
	openProjectDeadline = 100 * time.Millisecond
	t.Cleanup(func() { openProjectDeadline = previous })
	fake := clock.NewFake(time.Now())
	t.Cleanup(swapOpenProjectTimer(fake))
	home := stageRetiredLists(t, t.TempDir(), `{}`)
	built := make(chan []string, 1)
	go func() { built <- buildOpenProjectRows([]string{root}, home) }()
	// The deadline fires once the ledger's git is running: fired earlier, the
	// worker would skip the project and never reach git.
	testwait.Receive(t, "the ledger to start the project's git", runner.entered)
	fake.Advance(openProjectDeadline)
	rows, _ := testwait.Receive(t, "the ledger to give up on the project whose git never answers", built)
	want := "doctor: warning project_updates root=" + root + " UNREADABLE: report not built within 100ms\n"
	if len(rows) != 1 || rows[0] != want {
		t.Fatalf("ledger rows=%q, want [%q]", rows, want)
	}
	err, _ := testwait.Receive(t, "the ledger git context to be cancelled with its deadline", runner.cancelled)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("git cancellation=%v, want deadline exceeded", err)
	}
}

// ledgerParkedOnOneWorker is true once buildOpenProjectRows has started every
// worker, the one worker left is parked reading the stuck project's baseline,
// and the ledger is parked: the worker that left sent its row and the ledger
// took it. A worker still short of the FIFO would miss the cleanup's release
// and outlive the test. Its state names what each look saw.
func ledgerParkedOnOneWorker() (bool, string) {
	const (
		ledger     = "/doctor.buildOpenProjectRows"
		dispatcher = "/doctor.buildOpenProjectRows.func1"
		worker     = "/doctor.buildOpenProjectRows.func1.1"
		baseline   = "/professor.Load"
	)
	parked := func(g *testwait.Goroutine, function string) bool {
		if g.Status == "running" || g.Status == "runnable" {
			return false
		}
		for _, frame := range g.Frames {
			if strings.HasSuffix(frame.Function, function) {
				return true
			}
		}
		return false
	}
	var dispatching int
	var workers []string
	ledgerParked, readingBaseline := false, false
	goroutines := testwait.Goroutines(true)
	for index := range goroutines {
		g := &goroutines[index]
		if len(g.Frames) == 0 {
			continue
		}
		switch function := g.Frames[len(g.Frames)-1].Function; {
		case strings.HasSuffix(function, worker):
			workers = append(workers, g.Header)
			readingBaseline = parked(g, baseline)
		case strings.HasSuffix(function, dispatcher):
			dispatching++
		}
		ledgerParked = ledgerParked || parked(g, ledger)
	}
	return dispatching == 0 && len(workers) == 1 && readingBaseline && ledgerParked,
		fmt.Sprintf("dispatcher goroutines %d, workers %v (the last parked in %s: %t), ledger parked %t",
			dispatching, workers, baseline, readingBaseline, ledgerParked)
}

// swapOpenProjectTimer puts the clock the ledger's deadline runs on and returns the restore.
func swapOpenProjectTimer(c clock.Clock) func() {
	previous := openProjectTimer
	openProjectTimer = c
	return func() { openProjectTimer = previous }
}
