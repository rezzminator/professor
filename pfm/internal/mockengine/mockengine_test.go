package mockengine

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/mockengine/control/controltest"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// helperEnv makes THIS test binary the engine: a symlink named claude, codex,
// opencode or omp pointing at it re-enters TestMain, which dispatches to Run with
// the symlink's name as argv[0] — exactly how a real engine is found on PATH.
const helperEnv = "MOCK_ENGINE_HELPER"

func TestMain(m *testing.M) {
	if os.Getenv(helperEnv) == "1" {
		os.Exit(Main(context.Background(), os.Args[0], os.Args[1:], os.Stdin, os.Stdout, os.Stderr, os.Getenv))
	}
	os.Exit(testjail.Run(m))
}

// fixture is one jailed host: a PATH dir holding the four engine names, a
// Claude config dir, a Codex home, an OpenCode data root, a fake /proc and a
// sid dir, plus the scenario file every mock process in it reads.
type fixture struct {
	t         *testing.T
	root      string
	bin       string
	home      string
	configDir string
	codexHome string
	procRoot  string
	sidDir    string
	recordDir string
	scenario  string
	work      string
	// control is the FIFO write names as every scenario's Scenario.Control: the mock's clock is the test's.
	control string
	// statusRefresh is the statusLine.refreshInterval installHooks writes, in
	// seconds: pfm's own 5 unless a test waits on the interval itself.
	statusRefresh float64
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	root := t.TempDir()
	fix := &fixture{
		t:         t,
		root:      root,
		bin:       filepath.Join(root, "bin"),
		home:      filepath.Join(root, "home"),
		configDir: filepath.Join(root, "cc"),
		codexHome: filepath.Join(root, "codex"),
		procRoot:  filepath.Join(root, "proc"),
		sidDir:    filepath.Join(root, "sid"),
		recordDir: filepath.Join(root, "record"),
		scenario:  filepath.Join(root, "scenario.json"),
		work:      filepath.Join(root, "work", "repo"),
		control:   filepath.Join(root, "control"),

		statusRefresh: 5,
	}
	for _, directory := range []string{
		fix.bin, fix.home, fix.configDir, fix.codexHome, fix.procRoot, fix.sidDir, fix.recordDir, fix.work,
		filepath.Join(root, "tmux-"+strconv.Itoa(os.Getuid())),
	} {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"claude", "codex", "opencode", "omp"} {
		if err := os.Symlink(self, filepath.Join(fix.bin, name)); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv(helperEnv, "1")
	t.Setenv("PATH", fix.bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("HOME", fix.home)
	t.Setenv("CLAUDE_CONFIG_DIR", fix.configDir)
	t.Setenv("CODEX_HOME", fix.codexHome)
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_PANE", "")
	t.Setenv("TMUX_TMPDIR", root)
	t.Setenv(EnvScenario, fix.scenario)
	t.Setenv(EnvEngine, "")
	// pfm's own readers resolve their jail through internal/paths.
	t.Setenv(paths.EnvHome, fix.home)
	t.Setenv(paths.EnvCacheDB, filepath.Join(root, "state", "pfm-cache.db"))
	t.Setenv(paths.EnvStateDB, filepath.Join(fix.home, ".local", "state", "pfm", "pfm.db"))
	t.Setenv(paths.EnvSIDDir, fix.sidDir)
	t.Setenv(paths.EnvClaudeRoots, filepath.Join(fix.configDir, "projects"))
	t.Setenv(paths.EnvCodexHome, fix.codexHome)
	t.Setenv(paths.EnvTmuxDir, filepath.Join(root, "tmux-"+strconv.Itoa(os.Getuid())))
	t.Setenv(paths.EnvProcRoot, fix.procRoot)
	fix.write(Scenario{})
	return fix
}

// write installs a scenario, filling the jail bindings, record dir, and test
// busy time so every mock lands its evidence without waiting between turns.
func (fix *fixture) write(scenario Scenario) {
	fix.t.Helper()
	if scenario.Jail == (Jail{}) {
		scenario.Jail = Jail{ProcRoot: fix.procRoot, SIDDir: fix.sidDir}
	}
	if scenario.RecordDir == "" {
		scenario.RecordDir = fix.recordDir
	}
	if scenario.BusyMS == nil {
		scenario.BusyMS = intPtr(0)
	}
	if scenario.Control == "" {
		scenario.Control = fix.control
	}
	if err := scenario.Write(fix.scenario); err != nil {
		fix.t.Fatal(err)
	}
	if err := os.Remove(fix.scenario + cursorSuffix); err != nil && !os.IsNotExist(err) {
		fix.t.Fatal(err)
	}
}

// next steps the mock's clock to the wait it is parked on and fails unless that wait was want long.
func (fix *fixture) next(want time.Duration) {
	fix.t.Helper()
	if got := controltest.Next(fix.t, fix.control); got != want {
		fix.t.Fatalf("the mock's clock stepped %s to its armed wait, want %s", got, want)
	}
}

// tickUntil polls check, stepping the mock's clock to its next armed wait (a refresh tick) after each
// look that finds it unmet: the mock moves only as the test looks.
func (fix *fixture) tickUntil(condition string, check func() (bool, string)) {
	fix.t.Helper()
	testwait.Until(fix.t, condition, func() (bool, string) {
		met, state := check()
		if !met {
			controltest.Next(fix.t, fix.control)
		}
		return met, state
	})
}

// nudge hands the mock's looking wait (a busy footer, a gate file) one look.
func (fix *fixture) nudge() {
	fix.t.Helper()
	controltest.Nudge(fix.t, fix.control)
}

func TestFixtureWriteSetsBusyOnlyWhenUnset(t *testing.T) {
	fix := newFixture(t)
	for _, row := range []struct {
		name     string
		busy     *int
		wantBusy int
	}{
		{name: "unset", wantBusy: 0},
		{name: "set", busy: intPtr(37), wantBusy: 37},
	} {
		t.Run(row.name, func(t *testing.T) {
			fix.write(Scenario{BusyMS: row.busy})
			got, err := LoadScenario(fix.scenario, engineClaude)
			if err != nil {
				t.Fatal(err)
			}
			if got.BusyMS == nil || *got.BusyMS != row.wantBusy {
				t.Fatalf("written busy = %v, want %d", got.BusyMS, row.wantBusy)
			}
		})
	}
}

// env is the process environment a mock run in-process reads.
func (fix *fixture) env(extra map[string]string) func(string) string {
	return func(name string) string {
		if value, ok := extra[name]; ok {
			return value
		}
		return os.Getenv(name)
	}
}

// screen is a stdout sink that keeps the frame after the last full repaint —
// what tmux capture-pane would show of a TUI that clears the screen each time.
type screen struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

var (
	clearScreen = "\x1b[2J\x1b[H"
	ansiEscape  = regexp.MustCompile(`\x1b\[[0-?]*[\x20-\x2f]*[\x40-\x7e]`)
)

func (out *screen) Write(content []byte) (int, error) {
	out.mu.Lock()
	defer out.mu.Unlock()
	return out.buf.Write(content)
}

// frame returns the current visible pane text, ANSI stripped.
func (out *screen) frame() string {
	out.mu.Lock()
	defer out.mu.Unlock()
	text := out.buf.String()
	if at := strings.LastIndex(text, clearScreen); at >= 0 {
		text = text[at+len(clearScreen):]
	}
	return ansiEscape.ReplaceAllString(text, "")
}

// all returns everything ever written, ANSI stripped.
func (out *screen) all() string {
	out.mu.Lock()
	defer out.mu.Unlock()
	return ansiEscape.ReplaceAllString(out.buf.String(), "")
}

// tui runs the engine in-process over a pipe-driven composer. Keys are typed
// through the returned writer; the frame is the pane.
type tui struct {
	t      *testing.T
	stdin  *os.File
	out    *screen
	stderr *bytes.Buffer
	done   chan int
	cancel context.CancelFunc
	exited bool
}

func (fix *fixture) startTUI(engine string, args []string, extraEnv map[string]string) *tui {
	fix.t.Helper()
	reader, writer, err := os.Pipe()
	if err != nil {
		fix.t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	session := &tui{
		t: fix.t, stdin: writer, out: &screen{}, stderr: &bytes.Buffer{}, done: make(chan int, 1), cancel: cancel,
	}
	go func() {
		defer func() {
			if err := reader.Close(); err != nil {
				fix.t.Errorf("close tui stdin reader: %v", err)
			}
		}()
		session.done <- Main(ctx, engine, args, reader, session.out, session.stderr, fix.env(extraEnv))
	}()
	fix.t.Cleanup(func() {
		cancel()
		_ = writer.Close()
		if session.exited {
			return
		}
		testwait.Receive(fix.t, "mock "+engine+" to exit after cancel", session.done)
	})
	return session
}

func (session *tui) typeLine(text string) {
	session.t.Helper()
	if _, err := session.stdin.WriteString(text + "\r"); err != nil {
		session.t.Fatalf("type %q: %v", text, err)
	}
}

func (session *tui) typeRaw(text string) {
	session.t.Helper()
	if _, err := session.stdin.WriteString(text); err != nil {
		session.t.Fatalf("type raw %q: %v", text, err)
	}
}

// waitFrame polls the pane until want(frame) holds; it fails naming the last
// frame and stderr when it never does.
func (session *tui) waitFrame(what string, want func(string) bool) string {
	session.t.Helper()
	frame := ""
	testwait.Until(session.t, "the pane to show "+what, func() (bool, string) {
		frame = session.out.frame()
		return want(frame), fmt.Sprintf("frame:\n%s\nstderr=%q", frame, session.stderr.String())
	})
	return frame
}

// waitExit waits for Run to return and gives back its exit code.
func (session *tui) waitExit() int {
	session.t.Helper()
	code, _ := testwait.Receive(session.t, "the mock to exit", session.done)
	session.exited = true
	return code
}

// waitFile polls until path exists and want(content) holds.
func waitFile(t *testing.T, path string, want func(string) bool) string {
	t.Helper()
	last := ""
	testwait.Until(t, path+" to hold what was wanted", func() (bool, string) {
		content, err := os.ReadFile(path)
		if err != nil {
			return false, err.Error()
		}
		last = string(content)
		return want(last), "content:\n" + last
	})
	return last
}

func runOnce(fix *fixture, engine string, args []string, stdin string) (code int, stdout, stderr string) {
	fix.t.Helper()
	var out, errs bytes.Buffer
	code = Main(context.Background(), engine, args, strings.NewReader(stdin), &out, &errs, fix.env(nil))
	return code, out.String(), errs.String()
}

// play is a fixture standing in its work directory with scenario written.
func play(t *testing.T, scenario Scenario) *fixture {
	t.Helper()
	fix := newFixture(t)
	t.Chdir(fix.work)
	fix.write(scenario)
	return fix
}

// open starts engine with args and waits for its composer.
func (fix *fixture) open(engine string, args []string) *tui {
	fix.t.Helper()
	session := fix.startTUI(engine, args, nil)
	composer := "❯"
	if engine == engineCodex {
		composer = "›"
	}
	session.see(composer)
	return session
}

// claude is open("claude") under pfm's launch argv after extra.
func (fix *fixture) claude(extra ...string) *tui {
	fix.t.Helper()
	return fix.open(engineClaude, claudeArgs(extra...))
}

func (fix *fixture) codex() *tui {
	fix.t.Helper()
	return fix.open(engineCodex, codexArgs())
}

// see waits for the pane to hold every part.
func (session *tui) see(parts ...string) string {
	session.t.Helper()
	return session.waitFrame(fmt.Sprintf("%q", parts), func(frame string) bool {
		for _, part := range parts {
			if !strings.Contains(frame, part) {
				return false
			}
		}
		return true
	})
}

// ask types line and waits for the pane to hold want.
func (session *tui) ask(line, want string) string {
	session.t.Helper()
	session.typeLine(line)
	return session.see(want)
}

func (session *tui) wantExit(want int) {
	session.t.Helper()
	if code := session.waitExit(); code != want {
		session.t.Fatalf("exit = %d, want %d; stderr=%q frame:\n%s", code, want, session.stderr.String(),
			session.out.frame())
	}
}

func (session *tui) quit() {
	session.t.Helper()
	session.typeLine("/exit")
	session.wantExit(0)
}

// writeFile writes content at path, making its directory.
func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func wantAbsent(t *testing.T, why, path string) {
	t.Helper()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("%s: stat %s: %v, want it absent", why, path, err)
	}
}

// decode unmarshals one JSON document.
func decode[T any](t *testing.T, content string) T {
	t.Helper()
	var value T
	if err := json.Unmarshal([]byte(content), &value); err != nil {
		t.Fatalf("decode %q: %v", content, err)
	}
	return value
}

func lines(content string) []string { return strings.Split(strings.TrimSpace(content), "\n") }

// rooted is content with the fixture's temporary root spelled {root}.
func (fix *fixture) rooted(content string) string {
	return strings.ReplaceAll(content, fix.root, "{root}")
}

// refuses runs engine once and wants the exit code and the whole stderr, the root spelled {root}.
func (fix *fixture) refuses(engine string, args []string, code int, stderr string) {
	fix.t.Helper()
	got, _, errs := runOnce(fix, engine, args, "")
	if got != code || fix.rooted(errs) != stderr {
		fix.t.Fatalf("%s %q: exit %d stderr = %q, want exit %d %q", engine, args, got, fix.rooted(errs), code, stderr)
	}
}

// A run that only answers: its stdout, no session state, and the refusals before any scenario is read.
func TestMainAnswersWithoutStartingAnEngine(t *testing.T) {
	const versioned = "/opt/tools/versions/2.1.238"
	for _, tc := range []struct {
		name, engine string
		args         []string
		env          map[string]string
		version      string
		want         string
	}{
		{"claude version", "claude", []string{"--version"}, nil, "", DefaultClaudeVersion},
		{"codex version", "codex", []string{"--version"}, nil, "", DefaultCodexVersion},
		{"opencode version", "opencode", []string{"--version"}, nil, "", DefaultOpenCodeVersion},
		{"omp version", "omp", []string{"--version"}, nil, "", DefaultOMPVersion},
		{"scripted version", "claude", []string{"--version"}, nil, "2.1.238 (Claude Code)", "2.1.238 (Claude Code)"},
		{
			"codex bypass flag", "codex",
			[]string{"--dangerously-bypass-approvals-and-sandbox", "--version"},
			nil, "",
			DefaultCodexVersion,
		},
		{"codex config flag", "codex", []string{"-c", "k=v", "--version"}, nil, "", DefaultCodexVersion},
		{"claude settings flag", "claude", []string{"--settings", "x", "--version"}, nil, "", DefaultClaudeVersion},
		{
			"engine env names a versioned path", versioned,
			[]string{"--version"},
			map[string]string{EnvEngine: "claude"},
			"", DefaultClaudeVersion,
		},
		{"agents listing", "claude", []string{"agents", "--json"}, nil, "", "[]"},
		{
			"claude help", "claude",
			[]string{"--help"},
			nil, "",
			"Usage: claude [options] [command] [prompt]\n\nCommands:\n  agents [options]  Manage background agents",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fix := newFixture(t)
			fix.write(Scenario{Version: tc.version})
			var out, errs bytes.Buffer
			code := Main(context.Background(), tc.engine, tc.args, strings.NewReader(""), &out, &errs, fix.env(tc.env))
			if code != 0 || strings.TrimSpace(out.String()) != tc.want || errs.Len() != 0 {
				t.Fatalf("exit=%d stdout=%q stderr=%q, want %q", code, out.String(), errs.String(), tc.want)
			}
			wantAbsent(t, "a run that only answers", filepath.Join(fix.codexHome, "sessions"))
			wantAbsent(t, "a run that only answers", filepath.Join(fix.configDir, "projects"))
		})
	}
}

func TestMainRefusesBeforeAnyEngine(t *testing.T) {
	fix := newFixture(t)
	fix.refuses("/opt/tools/2.1.238", []string{"--version"}, ExitUsage, fmt.Sprintf(
		"mock-engine: argv[0] \"2.1.238\" names no engine (claude|codex|opencode|omp) and %s=\"\" selects none\n",
		EnvEngine,
	))
	if err := os.Remove(fix.scenario); err != nil {
		t.Fatal(err)
	}
	fix.refuses("claude", []string{"--version"}, ExitUsage,
		"mock-engine: read scenario {root}/scenario.json: open {root}/scenario.json: no such file or directory\n")
}

// jsonRecords returns, one per line, every object at any depth of the JSONL content whose field
// holds value: the whole object as compact JSON, or only its pick member when pick is set.
func jsonRecords(t *testing.T, content, field string, value any, pick string) string {
	t.Helper()
	var found []string
	var walk func(node any)
	walk = func(node any) {
		switch node := node.(type) {
		case map[string]any:
			if node[field] == value {
				var picked any = node
				if pick != "" {
					picked = node[pick]
				}
				encoded, err := json.Marshal(picked)
				if err != nil {
					t.Fatalf("encode %v: %v", picked, err)
				}
				found = append(found, string(encoded))
			}
			for _, child := range node {
				walk(child)
			}
		case []any:
			for _, child := range node {
				walk(child)
			}
		}
	}
	for _, line := range lines(content) {
		walk(decode[any](t, line))
	}
	return strings.Join(found, "\n")
}

// recordTypes lists each JSONL record's type, with its payload's type after a slash when it has one.
func recordTypes(t *testing.T, content string) string {
	t.Helper()
	var types []string
	for _, line := range lines(content) {
		record := decode[struct {
			Type    string `json:"type"`
			Payload struct {
				Type string `json:"type"`
			} `json:"payload"`
		}](t, line)
		types = append(types, strings.TrimSuffix(record.Type+"/"+record.Payload.Type, "/"))
	}
	return strings.Join(types, " ")
}
