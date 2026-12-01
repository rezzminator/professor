package doctor

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

const (
	herdrStatusCommand = "herdr integration status"
	// herdrStatusHeader and herdrStatusTail are the other engines' lines of
	// `herdr integration status` as Herdr prints them: the check judges only
	// claude, codex and opencode and must not trip over the rest.
	herdrStatusHeader = "pi: not installed (/h/.pi/agent/extensions/herdr-agent-state.ts)\n"
	herdrStatusTail   = "copilot: current (v4) (/h/.copilot/hooks/herdr-agent-state.sh)\n" +
		"letta (experimental): not installed (/h/.letta/hooks/herdr-agent-session.sh)\n"
	herdrOKRow = herdrIntegrationRow + " ok codex, opencode: no bundled Herdr integration installed"
)

// herdrClaudeOKRow is the Claude row of a store holding dir's one hook.
func herdrClaudeOKRow(t *testing.T, dir string) string {
	t.Helper()
	settings, err := filepath.EvalSymlinks(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	hook := testjail.HerdrClaudeHook(dir)
	return herdrIntegrationRow + " ok claude: herdr integration hook in " + settings + ": " + hook
}

// herdrStatus renders `herdr integration status` for the three judged engines'
// states (the part after "{engine}: ").
func herdrStatus(claude, codex, opencode string) string {
	return herdrStatusHeader +
		"claude: " + claude + "\n" + "codex: " + codex + "\n" + herdrStatusTail + "opencode: " + opencode + "\n"
}

func herdrFailRow(engine, state string) string {
	return herdrIntegrationRow + " FAIL need=no bundled " + engine + " integration checked=" + herdrStatusCommand +
		` state="` + state + `" — fix: herdr integration uninstall ` + engine + "\n" +
		"doctor: herdr integration " + engine + " installed — a second reporter on pfm panes; run herdr integration uninstall " + engine
}

const (
	notInstalledClaude   = "not installed (/h/.cc/hooks/herdr-agent-state.sh)"
	notInstalledCodex    = "not installed (/h/.codex/herdr-agent-state.sh)"
	notInstalledOpenCode = "not installed (/h/.config/opencode/plugins/herdr-agent-state.js)"
	currentClaude        = "current (v7) (/h/.cc/hooks/herdr-agent-state.sh)"
	currentCodex         = "current (v10) (/h/.codex/herdr-agent-state.sh)"
	outdatedOpenCode     = "outdated (v9) (/h/.config/opencode/plugins/herdr-agent-state.js)"
)

// TestHerdrIntegrationDoctor is the check's table: every verdict for each of
// the three engines, from a faked `herdr integration status`, asserting the
// rendered rows and the counts doctor adds to its exit.
func TestHerdrIntegrationDoctor(t *testing.T) {
	const herdrPath = "/opt/herdr/bin/herdr"
	status := func(out string, code int, stderr string, err error) func(*deps.FakeRunner) {
		return func(runner *deps.FakeRunner) {
			runner.ScriptLookPath("herdr", herdrPath, nil)
			runner.Script(
				[]string{herdrPath, "integration", "status"},
				deps.RunResult{Stdout: []byte(out), Stderr: []byte(stderr), ExitCode: code}, err,
			)
		}
	}
	for _, scenario := range []struct {
		name         string
		script       func(*deps.FakeRunner)
		binEnv       string
		wantRows     []string
		wantWarnings int
		wantFailures int
		wantArgv0    string
	}{
		{
			name:      "herdr not installed",
			script:    func(*deps.FakeRunner) {},
			wantRows:  []string{herdrIntegrationRow + " ok n/a (herdr not installed)"},
			wantArgv0: "",
		},
		{
			name:      "none of the three installed",
			script:    status(herdrStatus(notInstalledClaude, notInstalledCodex, notInstalledOpenCode), 0, "", nil),
			wantRows:  []string{herdrOKRow},
			wantArgv0: herdrPath,
		},
		{
			// Claude's bundled integration is judged per settings store, never
			// by the inherited status line.
			name:      "claude installed is not judged by status",
			script:    status(herdrStatus(currentClaude, notInstalledCodex, notInstalledOpenCode), 0, "", nil),
			wantRows:  []string{herdrOKRow},
			wantArgv0: herdrPath,
		},
		{
			// A second codex line that is installed is never shadowed by an
			// earlier "not installed" one.
			name: "codex installed on a later line",
			script: status(
				"codex: "+notInstalledCodex+"\n"+herdrStatus(notInstalledClaude, currentCodex, notInstalledOpenCode),
				0, "", nil,
			),
			wantRows:     []string{herdrFailRow("codex", currentCodex)},
			wantFailures: 1,
			wantArgv0:    herdrPath,
		},
		{
			name:         "codex installed",
			script:       status(herdrStatus(notInstalledClaude, currentCodex, notInstalledOpenCode), 0, "", nil),
			wantRows:     []string{herdrFailRow("codex", currentCodex)},
			wantFailures: 1,
			wantArgv0:    herdrPath,
		},
		{
			name:         "opencode outdated counts as installed",
			script:       status(herdrStatus(notInstalledClaude, notInstalledCodex, outdatedOpenCode), 0, "", nil),
			wantRows:     []string{herdrFailRow("opencode", outdatedOpenCode)},
			wantFailures: 1,
			wantArgv0:    herdrPath,
		},
		{
			name:   "all three installed",
			script: status(herdrStatus(currentClaude, currentCodex, outdatedOpenCode), 0, "", nil),
			wantRows: []string{
				herdrFailRow("codex", currentCodex),
				herdrFailRow("opencode", outdatedOpenCode),
			},
			wantFailures: 2,
			wantArgv0:    herdrPath,
		},
		{
			name:   "HERDR_BIN_PATH wins over PATH",
			binEnv: "/pane/herdr",
			script: func(runner *deps.FakeRunner) {
				runner.ScriptLookPath("/pane/herdr", "/pane/herdr", nil)
				runner.Script(
					[]string{"/pane/herdr", "integration", "status"},
					deps.RunResult{Stdout: []byte(herdrStatus(notInstalledClaude, currentCodex, notInstalledOpenCode))}, nil,
				)
			},
			wantRows:     []string{herdrFailRow("codex", currentCodex)},
			wantFailures: 1,
			wantArgv0:    "/pane/herdr",
		},
		{
			name:   "HERDR_BIN_PATH not executable",
			binEnv: "/pane/gone",
			script: func(runner *deps.FakeRunner) {
				runner.ScriptLookPath("/pane/gone", "", errors.New("stat /pane/gone: no such file or directory"))
			},
			wantRows: []string{
				herdrIntegrationRow + ` WARN need=herdr binary checked=HERDR_BIN_PATH=/pane/gone ` +
					`error="stat /pane/gone: no such file or directory" — fix: unset HERDR_BIN_PATH or point it at ` +
					`the herdr executable, then rerun pfm doctor`,
			},
			wantWarnings: 1,
		},
		{
			name: "herdr lookup failing past not found",
			script: func(runner *deps.FakeRunner) {
				runner.ScriptLookPath("herdr", "", errors.New(`exec: "herdr": cannot run executable found relative to current directory`))
			},
			wantRows: []string{
				herdrIntegrationRow + ` WARN need=herdr binary checked=herdr on doctor's PATH ` +
					`error="exec: \"herdr\": cannot run executable found relative to current directory" — fix: ` +
					`remove the relative entry from PATH, then rerun pfm doctor`,
			},
			wantWarnings: 1,
		},
		{
			name:   "status exits non-zero",
			script: status("", 2, "error: socket gone\nmore", nil),
			wantRows: []string{
				herdrIntegrationRow + ` WARN need=integration status checked=` + herdrStatusCommand +
					` exit=2 stderr="error: socket gone" — fix: run ` + herdrStatusCommand +
					` by hand and repair what it reports, then rerun pfm doctor`,
			},
			wantWarnings: 1,
			wantArgv0:    herdrPath,
		},
		{
			name:   "status cannot run",
			script: status("", 0, "", errors.New("fork/exec "+herdrPath+": permission denied")),
			wantRows: []string{
				herdrIntegrationRow + ` WARN need=integration status checked=` + herdrStatusCommand +
					` error="fork/exec ` + herdrPath + `: permission denied" — fix: run ` + herdrStatusCommand +
					` by hand and repair what it reports, then rerun pfm doctor`,
			},
			wantWarnings: 1,
			wantArgv0:    herdrPath,
		},
		{
			name:   "status output empty",
			script: status("", 0, "", nil),
			wantRows: []string{
				herdrIntegrationRow + ` WARN need=integration status checked=` + herdrStatusCommand +
					` error="no line for codex, opencode in the output" — fix: run ` + herdrStatusCommand +
					` by hand and repair what it reports, then rerun pfm doctor`,
			},
			wantWarnings: 1,
			wantArgv0:    herdrPath,
		},
		{
			name:   "status output missing one engine's line",
			script: status("claude: "+notInstalledClaude+"\nopencode: "+notInstalledOpenCode+"\n", 0, "", nil),
			wantRows: []string{
				herdrIntegrationRow + ` WARN need=integration status checked=` + herdrStatusCommand +
					` error="no line for codex in the output" — fix: run ` + herdrStatusCommand +
					` by hand and repair what it reports, then rerun pfm doctor`,
			},
			wantWarnings: 1,
			wantArgv0:    herdrPath,
		},
		{
			name:   "an installed engine is reported beside an unparseable one",
			script: status("claude: "+currentClaude+"\nopencode: "+outdatedOpenCode+"\n", 0, "", nil),
			wantRows: []string{
				herdrFailRow("opencode", outdatedOpenCode),
				herdrIntegrationRow + ` WARN need=integration status checked=` + herdrStatusCommand +
					` error="no line for codex in the output" — fix: run ` + herdrStatusCommand +
					` by hand and repair what it reports, then rerun pfm doctor`,
			},
			wantWarnings: 1,
			wantFailures: 1,
			wantArgv0:    herdrPath,
		},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			runner := &deps.FakeRunner{}
			scenario.script(runner)
			env := &paths.MapEnv{Values: map[string]string{}}
			if scenario.binEnv != "" {
				env.Values["HERDR_BIN_PATH"] = scenario.binEnv
			}
			dependencies := Dependencies{Runner: runner, Env: env}
			var stdout bytes.Buffer
			warnings, failures := printHerdrDoctor(context.Background(), &stdout, dependencies, "")

			got := strings.TrimRight(stdout.String(), "\n")
			if want := strings.Join(scenario.wantRows, "\n"); got != want {
				t.Fatalf("rows:\n%s\nwant:\n%s", got, want)
			}
			if warnings != scenario.wantWarnings || failures != scenario.wantFailures {
				t.Fatalf("warnings=%d failures=%d, want %d and %d",
					warnings, failures, scenario.wantWarnings, scenario.wantFailures)
			}
			calls := runner.Calls()
			if scenario.wantArgv0 == "" {
				if len(calls) != 0 {
					t.Fatalf("ran %v with no herdr to run", calls)
				}
				return
			}
			if len(calls) != 1 || strings.Join(calls[0].Argv, " ") != scenario.wantArgv0+" integration status" {
				t.Fatalf("ran %v, want one %s integration status", calls, scenario.wantArgv0)
			}
		})
	}
}

// TestHerdrIntegrationDoctorExit runs the whole doctor against a stub herdr
// the HERDR_BIN_PATH names: an installed bundled integration or a Claude store
// without Herdr's Claude hook raises doctor's failure exit and summary, and the
// stub's healthy status beside the hook leaves it clean, but for the one warning a macOS doctor adds to
// every reachable Herdr: its lifetime fix is unverified there.
func TestHerdrIntegrationDoctorExit(t *testing.T) {
	healthy := herdrStatus(notInstalledClaude, notInstalledCodex, notInstalledOpenCode)
	healthyCode, healthySummary := 0, "doctor: clean\n"
	if herdrLifetimeUnverified {
		healthyCode, healthySummary = 1, "doctor: warnings=1\n"
	}
	for _, scenario := range []struct {
		name      string
		status    string
		claudeOff bool
		code      int
		rows      []string
		summary   string
	}{
		{
			name: "healthy", status: healthy, code: healthyCode, rows: []string{herdrOKRow, "{claude ok}"},
			summary: healthySummary,
		},
		{
			name:    "codex installed",
			status:  herdrStatus(notInstalledClaude, currentCodex, notInstalledOpenCode),
			code:    3,
			rows:    []string{herdrFailRow("codex", currentCodex), "{claude ok}"},
			summary: "doctor: failures=1\n",
		},
		{
			name:      "claude hook missing",
			status:    healthy,
			claudeOff: true,
			code:      3,
			rows: []string{
				herdrOKRow,
				herdrIntegrationRow + " FAIL need=herdr claude integration checked={settings} hooks=none — " +
					"fix: CLAUDE_CONFIG_DIR='{dir}' '{herdr}' integration install claude",
			},
			summary: "doctor: failures=1\n",
		},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			runtime := buildCleanDoctorHome(t)
			dir := runtime.Config.ClaudeConfigDirs()[0]
			settings, err := filepath.EvalSymlinks(filepath.Join(dir, "settings.json"))
			if err != nil {
				t.Fatal(err)
			}
			if !scenario.claudeOff {
				testjail.StageHerdrClaudeHook(t, dir)
			}
			// The fix runs the herdr this host found: the stub HERDR_BIN_PATH names.
			stub := filepath.Join(t.TempDir(), "herdr")
			placeholders := strings.NewReplacer("{dir}", dir, "{settings}", settings, "{herdr}", stub)
			want := make([]string, len(scenario.rows))
			for at, row := range scenario.rows {
				if row == "{claude ok}" {
					row = herdrClaudeOKRow(t, dir)
				}
				want[at] = placeholders.Replace(row)
			}
			t.Setenv("HERDR_BIN_PATH", stub)
			t.Setenv(herdr.EnvSocket, serveHerdrDoctor(t, `{"type":"pong","version":"0.9.5","protocol":22}`))
			stageDoctorHerdrShell(t, runtime.Paths.Home)
			dependencies := testDependencies()
			dependencies.Runner = herdrIntegrationRunner(runtime.Paths.Home, stub, func([]string) deps.RunResult {
				return deps.RunResult{Stdout: []byte(scenario.status)}
			})
			var stdout, stderr bytes.Buffer
			code := Run(nil, &stdout, &stderr, runtime, dependencies)

			var rows []string
			for _, line := range strings.Split(stdout.String(), "\n") {
				if strings.Contains(line, "home=") {
					continue
				}
				if strings.HasPrefix(line, herdrIntegrationRow) ||
					strings.HasPrefix(line, "doctor: herdr integration ") {
					rows = append(rows, line)
				}
			}
			if strings.Join(rows, "\n") != strings.Join(want, "\n") {
				t.Fatalf(
					"rows:\n%s\nwant:\n%s\nstdout:\n%s",
					strings.Join(rows, "\n"),
					strings.Join(want, "\n"),
					stdout.String(),
				)
			}
			if code != scenario.code || !strings.Contains(stdout.String(), scenario.summary) {
				t.Fatalf("code=%d want %d, summary %q; stdout:\n%s\nstderr: %s",
					code, scenario.code, scenario.summary, stdout.String(), stderr.String())
			}
		})
	}
}

func herdrReporterWarnRow(dir string, count int, newest, session, at string) string {
	return fmt.Sprintf(
		"%s WARN need=no reporter errors in the last 24h checked=%s count=%d newest=%q session=%s at=%s — "+
			"fix: read %s and repair what it reports; the row clears 24h after the last error",
		herdrReporterRow, dir, count, newest, session, at, filepath.Join(dir, session+herdr.ErrorLogSuffix),
	)
}

// TestHerdrReporterErrorsDoctor is the row's table: every state of the log
// directory, rendered from a log seeded through herdr.AppendError, with the
// counts doctor adds to its exit.
func TestHerdrReporterErrorsDoctor(t *testing.T) {
	now := time.Date(2026, 10, 16, 12, 0, 0, 0, time.UTC)
	logLine := func(session string, at time.Time, message string) func(t *testing.T, dir string) {
		return func(t *testing.T, dir string) {
			t.Helper()
			if err := herdr.AppendError(dir, session, at, message); err != nil {
				t.Fatal(err)
			}
		}
	}
	seed := func(steps ...func(t *testing.T, dir string)) func(t *testing.T, dir string) {
		return func(t *testing.T, dir string) {
			t.Helper()
			for _, step := range steps {
				step(t, dir)
			}
		}
	}
	for _, scenario := range []struct {
		name         string
		seed         func(t *testing.T, dir string)
		wantRow      func(t *testing.T, dir string) string
		wantWarnings int
	}{
		{
			name:    "missing log directory",
			seed:    func(*testing.T, string) {},
			wantRow: func(*testing.T, string) string { return herdrReporterRow + " ok none in the last 24h" },
		},
		{
			name: "empty log directory",
			seed: func(t *testing.T, dir string) {
				t.Helper()
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
			},
			wantRow: func(*testing.T, string) string { return herdrReporterRow + " ok none in the last 24h" },
		},
		{
			name: "informational teardown is not a reporter error",
			seed: func(t *testing.T, dir string) {
				t.Helper()
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := herdr.AppendInfo(dir, "cc-info", now, "normal end"); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "cc-gone.log"), []byte(now.Format(time.RFC3339)+"\tINFO\tend after server disappeared\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			},
			wantRow: func(*testing.T, string) string { return herdrReporterRow + " ok none in the last 24h" },
		},
		{
			name:    "only errors older than 24h",
			seed:    logLine("cc-1", now.Add(-25*time.Hour), "lock timed out"),
			wantRow: func(*testing.T, string) string { return herdrReporterRow + " ok none in the last 24h" },
		},
		{
			name: "one error",
			seed: logLine("cc-1", now.Add(-time.Hour), "name pane w1:p1: herdr refused code 7"),
			wantRow: func(_ *testing.T, dir string) string {
				return herdrReporterWarnRow(dir, 1, "name pane w1:p1: herdr refused code 7", "cc-1", "2026-10-16T11:00:00Z")
			},
			wantWarnings: 1,
		},
		{
			name: "many errors across sessions name the newest and count all",
			seed: seed(
				logLine("cc-1", now.Add(-23*time.Hour), "first"),
				logLine("cc-2", now.Add(-time.Minute), "newest\nmessage"),
				logLine("cc-1", now.Add(-time.Hour), "middle"),
				logLine("cc-3", now.Add(-48*time.Hour), "expired"),
			),
			wantRow: func(_ *testing.T, dir string) string {
				return herdrReporterWarnRow(dir, 3, "newest message", "cc-2", "2026-10-16T11:59:00Z")
			},
			wantWarnings: 1,
		},
		{
			name: "malformed line is named, never read as none",
			seed: func(t *testing.T, dir string) {
				t.Helper()
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "cc-1.log"), []byte("garbage\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			},
			wantRow: func(_ *testing.T, dir string) string {
				return fmt.Sprintf(
					"%s WARN need=complete reporter error history checked=%s retained-count=0 error=%q — "+
						"fix: inspect retained logs; discarded errors leave the requested window after %dh",
					herdrReporterRow, dir,
					fmt.Sprintf("herdr error log: history incomplete since %s: %s holds 1 malformed line(s)",
						now.Add(-herdrReporterWindow).Format(time.RFC3339), filepath.Join(dir, "cc-1.log")),
					herdrReporterWindowHours,
				)
			},
			wantWarnings: 1,
		},
		{
			name: "log directory is a file",
			seed: func(t *testing.T, dir string) {
				t.Helper()
				if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(dir, nil, 0o600); err != nil {
					t.Fatal(err)
				}
			},
			wantRow: func(t *testing.T, dir string) string {
				t.Helper()
				_, err := herdr.RecentErrors(dir, time.Time{})
				if err == nil || !strings.HasPrefix(err.Error(), "herdr error log: read "+dir+": ") {
					t.Fatalf("RecentErrors over a file = %v, want a read error naming %s", err, dir)
				}
				return fmt.Sprintf(
					"%s WARN need=readable reporter error log checked=%s error=%q — "+
						"fix: repair or delete the log the error names, then rerun pfm doctor",
					herdrReporterRow, dir, err.Error(),
				)
			},
			wantWarnings: 1,
		},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "herdr")
			scenario.seed(t, dir)
			var stdout bytes.Buffer
			warnings := printHerdrReporterErrors(&stdout, dir, now)
			if got, want := strings.TrimRight(stdout.String(), "\n"), scenario.wantRow(t, dir); got != want {
				t.Fatalf("row:\n%s\nwant:\n%s", got, want)
			}
			if warnings != scenario.wantWarnings {
				t.Fatalf("warnings=%d, want %d", warnings, scenario.wantWarnings)
			}
		})
	}
}

func TestHerdrReporterErrorsDoctorRetainsRotatedHistory(t *testing.T) {
	now := time.Date(2026, 10, 16, 12, 0, 0, 0, time.UTC)
	for _, withError := range []bool{true, false} {
		t.Run(fmt.Sprintf("error=%t", withError), func(t *testing.T) {
			dir := t.TempDir()
			if withError {
				if err := herdr.AppendError(
					dir,
					"cc-rotation",
					now.Add(-time.Hour),
					"retained reporter fault",
				); err != nil {
					t.Fatal(err)
				}
			}
			path := filepath.Join(dir, "cc-rotation"+herdr.ErrorLogSuffix)
			for rotation := 1; rotation <= 3; rotation++ {
				for {
					if err := herdr.AppendInfo(
						dir,
						"cc-rotation",
						now,
						strings.Repeat("i", herdr.ErrorMessageBytes),
					); err != nil {
						t.Fatal(err)
					}
					info, err := os.Stat(path)
					if err != nil {
						t.Fatal(err)
					}
					if info.Size() >= herdr.ErrorLogBytes {
						break
					}
				}
				if err := herdr.AppendInfo(dir, "cc-rotation", now, "normal teardown after rotation"); err != nil {
					t.Fatal(err)
				}
				var stdout bytes.Buffer
				warnings := printHerdrReporterErrors(&stdout, dir, now)
				row := stdout.String()
				if !withError {
					if warnings != 0 || strings.TrimSpace(row) != herdrReporterRow+" ok none in the last 24h" {
						t.Fatalf("INFO-only rotation %d: warnings=%d row=%s", rotation, warnings, row)
					}
					continue
				}
				if warnings != 1 || !strings.Contains(row, " WARN ") || strings.Contains(row, " ok ") {
					t.Fatalf("rotation %d hid recent error history: warnings=%d row=%s", rotation, warnings, row)
				}
				if rotation == 1 {
					if !strings.Contains(row, `count=1 newest="retained reporter fault" session=cc-rotation`) ||
						!strings.Contains(row, path+".1") {
						t.Fatalf("retained error and its rotated path not visible: %s", row)
					}
				} else if !strings.Contains(row, "incomplete") {
					t.Fatalf("rotation %d omitted retention incompleteness: %s", rotation, row)
				}
			}
			if withError {
				if err := herdr.AppendError(dir, "cc-new", now, "retained beside a gap"); err != nil {
					t.Fatal(err)
				}
				var partial bytes.Buffer
				if warnings := printHerdrReporterErrors(&partial, dir, now); warnings != 1 ||
					!strings.Contains(partial.String(), "incomplete") ||
					!strings.Contains(partial.String(), `message="retained beside a gap"`) {
					t.Fatalf("incompleteness hid retained errors: %s", partial.String())
				}
			}
			var stdout bytes.Buffer
			if warnings := printHerdrReporterErrors(&stdout, dir, now.Add(25*time.Hour)); warnings != 0 {
				t.Fatalf("expired retention gap still warns: %s", stdout.String())
			}
		})
	}
}

// TestHerdrReporterErrorsDoctorExit runs the whole doctor over a home whose
// log directory holds a fresh reporter error: the row prints from the home's
// own log directory and raises doctor's warning exit.
func TestHerdrReporterErrorsDoctorExit(t *testing.T) {
	runtime := buildCleanDoctorHome(t)
	dir := paths.HerdrLockDir(runtime.Paths.Home)
	if err := herdr.AppendError(dir, "cc-9", time.Now(), "agent.rename refused"); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := runDoctor(nil, &stdout, &stderr, runtime)
	got := fmt.Sprintf(
		"%d %s%s",
		code,
		doctorRows(stdout.String(), herdrReporterRow),
		doctorRows(stdout.String(), "doctor: warnings="),
	)
	if got, want := regexp.MustCompile(` at=\S+ `).
		ReplaceAllString(rooted(got, runtime.Paths.Home), " at={time} "),
		"1 doctor: herdr-reporter-errors: WARN need=no reporter errors in the last 24h checked={root}/.local/state/pfm/herdr count=1 newest=\"agent.rename refused\" session=cc-9 at={time} — fix: read {root}/.local/state/pfm/herdr/cc-9.log and repair what it reports; the row clears 24h after the last error\ndoctor: warnings=1\n"; got != want {
		t.Errorf("code and reporter rows = %q, want %q", got, want)
	}
}

func TestHerdrDoctorChecksEveryManagedHome(t *testing.T) {
	for _, engine := range []string{"claude", "codex"} {
		t.Run(engine, func(t *testing.T) {
			runtime := buildCleanDoctorHome(t)
			testjail.StageHerdrClaudeHook(t, runtime.Config.ClaudeConfigDirs()[0])
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			second := filepath.Join(root, "second")
			clean := herdrStatus(notInstalledClaude, notInstalledCodex, notInstalledOpenCode)
			conflict := clean
			stub := filepath.Join(t.TempDir(), "herdr")
			// A second Claude dir with a settings store of its own is its own
			// store: missing Herdr's hook there fails with its own fix, run
			// through the herdr HERDR_BIN_PATH names.
			want := herdrIntegrationRow + " FAIL need=herdr claude integration checked=" +
				filepath.Join(second, "settings.json") + " hooks=none — fix: CLAUDE_CONFIG_DIR='" + second +
				"' '" + stub + "' integration install claude\n"
			if engine == "claude" {
				runtime.Config.Accounts = append(runtime.Config.Accounts, config.Account{ID: 2, ConfigDir: second})
			} else {
				runtime.Config.CodexAccounts = append(
					runtime.Config.CodexAccounts,
					config.CodexAccount{ID: 2, Home: second},
				)
				conflict = strings.Replace(clean, "codex: not installed", "codex: current (v10)", 1)
				want = "FAIL need=no bundled codex integration checked=herdr integration status engine=codex home=" + second
			}
			t.Setenv("HERDR_BIN_PATH", stub)
			t.Setenv("HERDR_SOCKET_PATH", serveHerdrDoctor(t, `{"type":"pong","version":"0.9.5","protocol":22}`))
			stageDoctorHerdrShell(t, runtime.Paths.Home)
			dependencies := testDependencies()
			dependencies.Runner = herdrIntegrationRunner(runtime.Paths.Home, stub, func(env []string) deps.RunResult {
				if home, _ := childEnvValue(env, "CODEX_HOME"); home == second {
					return deps.RunResult{Stdout: []byte(conflict)}
				}
				return deps.RunResult{Stdout: []byte(clean)}
			})
			var stdout, stderr bytes.Buffer
			code := Run(nil, &stdout, &stderr, runtime, dependencies)
			if code != 3 || !strings.Contains(stdout.String(), want) {
				t.Fatalf("missed %s second home: code=%d want row %q\nstdout=%s stderr=%s",
					engine, code, want, stdout.String(), stderr.String())
			}
		})
	}
}

func TestHerdrDoctorLabelsScopedErrorsAndRepair(t *testing.T) {
	for _, bad := range []string{"installed", "command failed", "unreadable output"} {
		t.Run(bad, func(t *testing.T) {
			runtime := buildCleanDoctorHome(t)
			testjail.StageHerdrClaudeHook(t, runtime.Config.ClaudeConfigDirs()[0])
			second := filepath.Join(t.TempDir(), "second home")
			runtime.Config.CodexAccounts = append(
				runtime.Config.CodexAccounts,
				config.CodexAccount{ID: 2, Home: second},
			)
			clean := herdrStatus(notInstalledClaude, notInstalledCodex, notInstalledOpenCode)
			scoped := deps.RunResult{
				Stdout: []byte(herdrStatus(notInstalledClaude, currentCodex, notInstalledOpenCode)),
			}
			if bad == "command failed" {
				scoped = deps.RunResult{Stderr: []byte("permission denied\n"), ExitCode: 7}
			}
			if bad == "unreadable output" {
				scoped = deps.RunResult{Stdout: []byte("unexpected status format\n")}
			}
			stub := filepath.Join(t.TempDir(), "herdr")
			t.Setenv("HERDR_BIN_PATH", stub)
			dependencies := testDependencies()
			dependencies.Runner = herdrIntegrationRunner(runtime.Paths.Home, stub, func(env []string) deps.RunResult {
				if home, _ := childEnvValue(env, "CODEX_HOME"); home == second {
					return scoped
				}
				return deps.RunResult{Stdout: []byte(clean)}
			})
			dependencies = normalizeDependencies(dependencies)
			var stdout bytes.Buffer
			// Exercise the production config handoff without involving backend probing.
			warnings, failures := printHerdrDoctor(
				t.Context(), &stdout, dependencies, runtime.Paths.Home, runtime.Config,
			)
			if bad == "installed" && failures != 1 {
				t.Fatalf("failures=%d stdout=%s", failures, stdout.String())
			}
			if bad != "installed" && warnings != 1 {
				t.Fatalf("warnings=%d stdout=%s", warnings, stdout.String())
			}
			if got := stdout.String(); !strings.Contains(got, "home="+second) ||
				!strings.Contains(got, "CODEX_HOME='"+second+"' herdr integration") {
				t.Fatalf("scoped error/repair lost its home: %s", got)
			}
		})
	}
}

// herdrRunner is the FakeRunner standing in for the herdr at stub: its
// `integration status` answers what status returns for the call's
// environment and any other argument exits 9; every other command answers as
// healthyDoctorRunner does.
type herdrRunner struct {
	*deps.FakeRunner
	stub   string
	status func(env []string) deps.RunResult
}

func herdrIntegrationRunner(home, stub string, status func(env []string) deps.RunResult) deps.Runner {
	fake := healthyDoctorRunner(home)
	fake.ScriptLookPath(stub, stub, nil)
	return herdrRunner{FakeRunner: fake, stub: stub, status: status}
}

func (runner herdrRunner) Run(ctx context.Context, argv []string, opts deps.RunOptions) (deps.RunResult, error) {
	if len(argv) > 0 && argv[0] == runner.stub {
		if slices.Equal(argv, []string{runner.stub, "integration", "status"}) {
			return runner.status(opts.Env), nil
		}
		return deps.RunResult{ExitCode: 9}, nil
	}
	return runner.FakeRunner.Run(ctx, argv, opts)
}
