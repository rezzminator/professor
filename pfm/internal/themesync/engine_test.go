package themesync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

const (
	fixtureHerdr = "onboarding = false\n\n[theme]\nname = \"solarized\"\nauto_switch = false\n\n" +
		"# VS Code terminal shortcuts\n[keys]\nnew_tab = [\"prefix+c\"]\n"
	fixtureVscode  = "{\n  \"workbench.colorTheme\": \"Sonar\"\n}\n"
	herdrBinary    = "/opt/bin/herdr"
	defaultsBinary = "/usr/bin/defaults"
	settingsRel    = ".claude/settings.json"
	tokyoNightRel  = ".claude/themes/tokyo-night.json"

	herdrRegistryRel = ".config/herdr/plugins.json"
	herdrManifestRel = ".config/herdr/pfm-indicators/herdr-plugin.toml"
)

type fakeTmux struct {
	mu         sync.Mutex // the engine asks from concurrent goroutines
	servers    map[string]map[string]string
	failShow   map[string]bool
	failApply  map[string]error
	applyCalls int
}

func newFakeTmux(sockets ...string) *fakeTmux {
	fake := &fakeTmux{
		servers:   map[string]map[string]string{},
		failShow:  map[string]bool{},
		failApply: map[string]error{},
	}
	for _, socket := range sockets {
		fake.addServer(socket)
	}
	return fake
}

func (fake *fakeTmux) addServer(socket string) {
	fake.servers[socket] = map[string]string{
		"status-style": "bg=green,fg=black", "window-status-style": "default", "window-status-current-style": "reverse",
		"pane-border-style": "default", "pane-active-border-style": "fg=green", "message-style": "bg=yellow,fg=black",
		"message-command-style": "bg=black,fg=yellow", "mode-style": "bg=yellow,fg=black",
	}
}

func (fake *fakeTmux) Sockets(context.Context) ([]string, error) {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	var sockets []string
	for socket := range fake.servers {
		sockets = append(sockets, socket)
	}
	sort.Strings(sockets)
	return sockets, nil
}

func (fake *fakeTmux) Show(_ context.Context, socket, name string) (string, error) {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	options, ok := fake.servers[socket]
	if !ok || fake.failShow[socket] {
		return "", fmt.Errorf("tmux %s: server unreachable", socket)
	}
	value, ok := options[name]
	if !ok {
		return "", fmt.Errorf("invalid option: %s: %w", name, ErrTmuxOptionUnset)
	}
	return value, nil
}

func (fake *fakeTmux) ShowAll(ctx context.Context, socket string, names []string) (map[string]string, error) {
	return showEach(ctx, fake.Show, socket, names)
}

// showEach is a fake's ShowAll over its own Show.
func showEach(
	ctx context.Context, show func(context.Context, string, string) (string, error), socket string, names []string,
) (map[string]string, error) {
	values := map[string]string{}
	for _, name := range names {
		value, err := show(ctx, socket, name)
		if errors.Is(err, ErrTmuxOptionUnset) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", name, err)
		}
		values[name] = value
	}
	return values, nil
}

func (fake *fakeTmux) Apply(_ context.Context, socket string, commands [][]string) error {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	fake.applyCalls++
	if err := fake.failApply[socket]; err != nil {
		return err
	}
	options, ok := fake.servers[socket]
	if !ok {
		return fmt.Errorf("tmux %s: server unreachable", socket)
	}
	for _, command := range commands {
		switch {
		case len(command) == 4 && command[0] == "set-option" && command[1] == "-g":
			options[command[2]] = command[3]
		case len(command) == 3 && command[0] == "set-option" && command[1] == "-gu":
			delete(options, command[2])
		default:
			return fmt.Errorf("fakeTmux: unexpected command %v", command)
		}
	}
	return nil
}

type harness struct {
	t        *testing.T
	home     string
	stateDir string
	tmux     *fakeTmux
	env      Env

	appearanceOut  string // "Dark" or "" (missing key)
	appearanceFail string
	herdrReload    deps.RunResult
	// herdrReloadHandle, when set, answers each reload in place of herdrReload.
	herdrReloadHandle func(context.Context, deps.RunCall) (deps.RunResult, error)
	herdrLink         deps.RunResult
	herdrUnlink       deps.RunResult
	// processes are the argvs of the process table the vscode row reads.
	processes          [][]string
	herdrOnPath        bool
	runner             *deps.FakeRunner
	launchctlPrintFail bool
	// platform is the profile the run serves: darwinPlatform unless a Linux
	// test sets linuxPlatform and rearms.
	platform *platform
	// unitsInactive scripts `systemctl --user is-active` answering inactive.
	unitsInactive bool
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("HERDR_CONFIG_PATH", "")
	if err := os.Unsetenv("HERDR_CONFIG_PATH"); err != nil {
		t.Fatal(err)
	}
	harness := &harness{
		t:             t,
		home:          home,
		stateDir:      DefaultStateDir(home),
		tmux:          newFakeTmux("cc-a", "cc-b"),
		appearanceOut: "Dark",
		herdrOnPath:   true,
		platform:      darwinPlatform,
		herdrReload: deps.RunResult{
			Stdout: []byte(`{"result":{"type":"config_reload","status":"applied","diagnostics":[]}}`),
		},
	}
	harness.write(tokyoNightRel, shippedClaudeTheme(t, tokyoNightName))
	harness.write(settingsRel, `{"theme":"custom:tokyo-night","model":"opus"}`)
	harness.write(".config/herdr/config.toml", fixtureHerdr)
	harness.write(herdrRegistryRel, `[{"plugin_id":"professor.indicators","name":"x"}]`)
	harness.write("Library/Application Support/Code/User/settings.json", fixtureVscode)
	harness.rearm()
	return harness
}

func (h *harness) path(rel string) string { return filepath.Join(h.home, filepath.FromSlash(rel)) }

func (h *harness) write(rel, content string) {
	h.t.Helper()
	if err := os.MkdirAll(filepath.Dir(h.path(rel)), 0o755); err != nil {
		h.t.Fatal(err)
	}
	if err := os.WriteFile(h.path(rel), []byte(content), 0o644); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) read(rel string) string {
	h.t.Helper()
	content, err := os.ReadFile(h.path(rel))
	if err != nil {
		h.t.Fatal(err)
	}
	return string(content)
}

func (h *harness) exists(rel string) bool {
	_, err := os.Stat(h.path(rel))
	return err == nil
}

// rearm rebuilds the scripted runner from the harness's current knobs.
func (h *harness) rearm() {
	runner := new(deps.FakeRunner)
	runner.ScriptLookPath("defaults", defaultsBinary, nil)
	defaults := []string{defaultsBinary, "read", "-g", "AppleInterfaceStyle"}
	switch {
	case h.appearanceFail != "":
		runner.Script(defaults, deps.RunResult{ExitCode: 1, Stderr: []byte(h.appearanceFail)}, nil)
	case h.appearanceOut == "":
		runner.Script(
			defaults,
			deps.RunResult{ExitCode: 1, Stderr: []byte("... AppleInterfaceStyle does not exist\n")},
			nil,
		)
	default:
		runner.Script(defaults, deps.RunResult{Stdout: []byte(h.appearanceOut + "\n")}, nil)
	}
	if h.herdrOnPath {
		runner.ScriptLookPath("herdr", herdrBinary, nil)
		if h.herdrReloadHandle != nil {
			runner.Handle([]string{herdrBinary, "server", "reload-config"}, h.herdrReloadHandle)
		} else {
			runner.Script([]string{herdrBinary, "server", "reload-config"}, h.herdrReload, nil)
		}
		runner.Script([]string{herdrBinary, "plugin", "link"}, h.herdrLink, nil)
		runner.Script([]string{herdrBinary, "plugin", "unlink"}, h.herdrUnlink, nil)
	}
	domain := fmt.Sprintf("gui/%d", os.Getuid())
	runner.Script([]string{"launchctl", "bootout"}, deps.RunResult{}, nil)
	runner.Script([]string{"launchctl", "bootstrap", domain}, deps.RunResult{}, nil)
	printResult := deps.RunResult{}
	if h.launchctlPrintFail {
		printResult.ExitCode = 113
	}
	runner.Script([]string{"launchctl", "print"}, printResult, nil)
	active := deps.RunResult{Stdout: []byte("active\nactive\n")}
	if h.unitsInactive {
		active = deps.RunResult{ExitCode: 3, Stdout: []byte("inactive\nactive\n")}
	}
	runner.Script([]string{"systemctl", "--user"}, deps.RunResult{}, nil)
	runner.Script([]string{"systemctl", "--user", "is-active"}, active, nil)
	h.runner = runner
	h.env = Env{
		Home: h.home, StateDir: h.stateDir, PfmBinary: "/opt/bin/pfm", Runner: runner, Tmux: h.tmux,
		Platform: h.platform, Proc: h.procTable(),
	}
}

// procTable stages h.processes as a Linux proc tree, pid 1 upward, each
// argv its NUL-separated cmdline (empty for a kernel thread's), a nil argv a
// pid whose cmdline is gone, and opens it.
func (h *harness) procTable() gather.ProcFS {
	h.t.Helper()
	root := h.t.TempDir()
	for index, argv := range h.processes {
		dir := filepath.Join(root, fmt.Sprint(index+1))
		if err := os.Mkdir(dir, 0o755); err != nil {
			h.t.Fatal(err)
		}
		if argv == nil {
			continue
		}
		cmdline := strings.Join(argv, "\x00")
		if cmdline != "" {
			cmdline += "\x00"
		}
		if err := os.WriteFile(filepath.Join(dir, "cmdline"), []byte(cmdline), 0o644); err != nil {
			h.t.Fatal(err)
		}
	}
	table, err := gather.OpenProcFS(root)
	if err != nil {
		h.t.Fatal(err)
	}
	return table
}

func (h *harness) on() Report {
	h.t.Helper()
	report, err := On(context.Background(), h.env)
	if err != nil {
		h.t.Fatalf("On: %v", err)
	}
	return report
}

func (h *harness) sync(force bool) Report {
	h.t.Helper()
	report, err := Sync(context.Background(), h.env, force)
	if err != nil {
		h.t.Fatalf("Sync: %v", err)
	}
	return report
}

func (h *harness) status() Report {
	h.t.Helper()
	report, err := ReadBack(context.Background(), h.env)
	if err != nil {
		h.t.Fatalf("ReadBack: %v", err)
	}
	return report
}

func (h *harness) state() themeState {
	h.t.Helper()
	state, _, err := stateStore{dir: h.stateDir}.load()
	if err != nil {
		h.t.Fatal(err)
	}
	return state
}

func (h *harness) ackVscode(generation int) {
	h.t.Helper()
	ack := fmt.Sprintf(
		`{"generation":%d,"appliedAt":"2026-10-16T03:00:00Z","keys":["terminal.background"],"error":""}`,
		generation,
	)
	h.write(".local/state/pfm/theme/vscode-ack.json", ack)
}

func row(t *testing.T, report Report, surface string) SurfaceResult {
	t.Helper()
	for _, result := range report.Surfaces {
		if result.Surface == surface {
			return result
		}
	}
	t.Fatalf("report has no %q row: %+v", surface, report.Surfaces)
	return SurfaceResult{}
}

// wantVerdict asserts a surface row's verdict and its whole detail, every
// test's temporary directory in it (up to its numbered t.TempDir) written {tmp}.
func wantVerdict(t *testing.T, report Report, surface string, want Verdict, detail string) {
	t.Helper()
	got := row(t, report, surface)
	gotDetail := testjail.TempPath(`/[^\s"':]*?/\d{3}\b`).ReplaceAllString(got.Detail, "{tmp}")
	if got.Verdict != want || gotDetail != detail {
		t.Errorf("%s row = %s %q, want %s %q", surface, got.Verdict, gotDetail, want, detail)
	}
}

func TestOnReadBackOffRoundTrip(t *testing.T) {
	h := newHarness(t)
	claudeBefore := h.read(settingsRel) + h.read(tokyoNightRel)
	herdrBefore, vscodeBefore := h.read(
		".config/herdr/config.toml",
	), h.read(
		"Library/Application Support/Code/User/settings.json",
	)

	report := h.on()
	if !report.Enabled || report.Generation != 1 || !report.Changed || report.Servers != 2 {
		t.Fatalf("On = enabled %v gen %d changed %v servers %d, want enabled gen 1 changed 2 servers",
			report.Enabled, report.Generation, report.Changed, report.Servers)
	}
	if report.Source == nil || report.Source.Value != "custom:tokyo-night" ||
		report.Source.Title != "Tokyo Night · neon pink" || report.Source.Side != Dark {
		t.Fatalf("On source = %+v, want custom:tokyo-night titled Tokyo Night · neon pink", report.Source)
	}
	wantVerdict(t, report, "claude", VerdictSource, "~/.claude · custom:tokyo-night · Tokyo Night · neon pink")
	wantVerdict(t, report, "tmux", VerdictInSync, "2 servers")
	for _, surface := range []string{"herdr", "follower"} {
		wantVerdict(t, report, surface, VerdictInSync, "")
	}
	wantVerdict(t, report, "vscode", VerdictPending, "applies when VS Code starts")
	if !h.state().Enabled || !h.exists("Library/LaunchAgents/com.professor.pfm.theme.plist") {
		t.Fatal("On wrote no enabled state or no follower plist")
	}
	for _, socket := range []string{"cc-a", "cc-b"} {
		got := h.tmux.servers[socket]
		for name, want := range map[string]string{
			"@pfm-c-bg": "#0f0f1a", "@pfm-state-working": "#2d9bff", "@pfm-state-blocked": "#ffd23f",
			"@pfm-state-done": "#00ffa3", "@pfm-state-idle": "#9b8fd6", "@pfm-theme": "custom:tokyo-night",
		} {
			if got[name] != want {
				t.Errorf("%s %s = %q, want %q", socket, name, got[name], want)
			}
		}
	}
	status := h.status()
	wantVerdict(t, status, "tmux", VerdictInSync, "2 servers")
	wantVerdict(t, status, "herdr", VerdictInSync, "")
	wantVerdict(t, status, "vscode", VerdictPending, "applies when VS Code starts")
	h.ackVscode(1)
	wantVerdict(t, h.status(), "vscode", VerdictInSync, "")

	off, err := Off(context.Background(), h.env)
	if err != nil {
		t.Fatal(err)
	}
	if !off.OK() || off.Enabled {
		t.Fatalf("Off = %+v, want every surface restored", off)
	}
	wantVerdict(t, off, "claude", VerdictSource, "never written")
	if got := h.read(settingsRel) + h.read(tokyoNightRel); got != claudeBefore {
		t.Error("the Claude settings or theme file changed across on and off")
	}
	if h.read(".config/herdr/config.toml") != herdrBefore {
		t.Error("herdr config.toml is not byte-identical after off")
	}
	if got := h.tmux.servers["cc-a"]; got["status-style"] != "bg=green,fg=black" || got["@pfm-theme"] != "" {
		t.Errorf("tmux cc-a after off = %v, want the prior styles and no @pfm-* options", got)
	}
	if h.exists("Library/LaunchAgents/com.professor.pfm.theme.plist") {
		t.Error("off left the follower plist")
	}
	var contract vscodeContract
	if err := json.Unmarshal(
		[]byte(h.read(".local/state/pfm/theme/current.json")),
		&contract,
	); err != nil ||
		contract.Enabled {
		t.Errorf("current.json after off = %+v (%v), want disabled", contract, err)
	}
	if h.read("Library/Application Support/Code/User/settings.json") != vscodeBefore {
		t.Error("pfm edited the VS Code settings.json")
	}
}

func TestSyncWithNothingChangedWritesAndRunsNothing(t *testing.T) {
	h := newHarness(t)
	h.on()
	h.ackVscode(1)
	before, err := os.Stat(filepath.Join(h.stateDir, StateFileName))
	if err != nil {
		t.Fatal(err)
	}
	applies := h.tmux.applyCalls
	report := h.sync(false)
	if report.Changed || !report.OK() || report.Generation != 1 {
		t.Fatalf(
			"Sync with nothing changed = changed %v ok %v gen %d, want a silent gen 1",
			report.Changed,
			report.OK(),
			report.Generation,
		)
	}
	after, _ := os.Stat(filepath.Join(h.stateDir, StateFileName))
	if !os.SameFile(before, after) || h.tmux.applyCalls != applies {
		t.Error("a sync that changed nothing wrote state.json or applied a tmux server")
	}
}

func TestSyncFollowsASourceChangeAndBumpsOneGeneration(t *testing.T) {
	h := newHarness(t)
	h.on()
	h.write(settingsRel, `{"theme":"light"}`)
	report := h.sync(false)
	if report.Generation != 2 || !report.Changed || report.Appearance != Light || report.Source.Value != "light" {
		t.Fatalf(
			"Sync = gen %d changed %v appearance %s source %+v, want gen 2 light",
			report.Generation,
			report.Changed,
			report.Appearance,
			report.Source,
		)
	}
	if got := h.tmux.servers["cc-a"]["@pfm-c-bg"]; got != "#ffffff" {
		t.Errorf("tmux @pfm-c-bg = %q, want the light theme's #ffffff", got)
	}
	if block := h.read(".config/herdr/config.toml"); !strings.Contains(block, `name = "tokyo-night-day"`) ||
		!strings.Contains(block, `panel_bg = "#ffffff"`) || !strings.Contains(block, "gen 2 >>>") {
		t.Errorf("herdr config not at the light theme, gen 2:\n%s", block)
	}
	if !strings.Contains(h.read(".local/state/pfm/theme/current.json"), `"generation": 2`) {
		t.Error("the VS Code contract is not at generation 2")
	}
}

func TestAutoSourceFollowsTheSystemAppearance(t *testing.T) {
	h := newHarness(t)
	h.write(settingsRel, `{"theme":"auto"}`)
	h.on()
	herdr := h.read(".config/herdr/config.toml")
	if !strings.Contains(herdr, "auto_switch = true") || !strings.Contains(herdr, "[theme.custom.light]") ||
		h.tmux.servers["cc-a"]["@pfm-c-bg"] != "#000000" {
		t.Fatalf("auto under a dark system is not herdr auto plus tmux dark:\n%s", herdr)
	}
	h.appearanceOut = ""
	h.rearm()
	report := h.sync(false)
	if report.Generation != 2 || report.Appearance != Light || h.tmux.servers["cc-a"]["@pfm-c-bg"] != "#ffffff" {
		t.Fatalf("a system flip gave gen %d appearance %s tmux bg %q, want gen 2 light #ffffff",
			report.Generation, report.Appearance, h.tmux.servers["cc-a"]["@pfm-c-bg"])
	}
}

// An auto theme whose system side cannot be read keeps the side last applied:
// the sync goes on, every surface still follows, and the claude row names why
// the side was not re-read.
func TestAutoSourceKeepsTheLastSideWhenTheSystemAppearanceCannotBeRead(t *testing.T) {
	h := newHarness(t)
	h.write(settingsRel, `{"theme":"auto"}`)
	h.appearanceOut = "" // a light system
	h.rearm()
	h.on()
	h.appearanceFail = "defaults: broken plist"
	h.rearm()
	report := h.sync(true)
	wantVerdict(
		t,
		report,
		"claude",
		VerdictSource,
		"~/.claude · auto · auto · system appearance unreadable, drawing light: themesync: defaults read AppleInterfaceStyle exited 1: defaults: broken plist",
	)
	if report.Appearance != Light || h.tmux.servers["cc-a"]["@pfm-c-bg"] != "#ffffff" {
		t.Errorf("an unreadable system side gave appearance %s tmux bg %q, want the last side light #ffffff",
			report.Appearance, h.tmux.servers["cc-a"]["@pfm-c-bg"])
	}
}

func TestSourceErrorNamesTheFileAndWritesNoSurface(t *testing.T) {
	h := newHarness(t)
	h.write(settingsRel, `{"theme":"custom:missing"}`)
	herdrBefore := h.read(".config/herdr/config.toml")
	report := h.on()
	if len(report.Surfaces) != 1 || report.OK() {
		t.Fatalf("On with a missing custom theme = %+v, want only the failed claude row", report.Surfaces)
	}
	wantVerdict(
		t,
		report,
		"claude",
		VerdictError,
		"{tmp}/.claude/settings.json: custom theme missing: open {tmp}/.claude/themes/missing.json: no such file or directory",
	)
	if h.exists(".local/state/pfm/theme/state.json") || h.read(".config/herdr/config.toml") != herdrBefore ||
		h.tmux.applyCalls != 0 {
		t.Error("a source error wrote the state, a surface or a tmux server")
	}

	h.write(settingsRel, `{"theme":"dark"}`)
	h.on()
	h.write(settingsRel, `{"theme":`)
	status := h.status()
	wantVerdict(
		t,
		status,
		"claude",
		VerdictError,
		"themesync: parse {tmp}/.claude/settings.json: unexpected end of JSON input",
	)
	wantVerdict(t, status, "tmux", VerdictInSync, "2 servers")
	synced := h.sync(false)
	if synced.OK() || synced.Generation != 1 || synced.Changed {
		t.Errorf("Sync over an unparsable settings.json = ok %v gen %d changed %v, want a failed, unapplied gen 1",
			synced.OK(), synced.Generation, synced.Changed)
	}
}

// One account whose settings.json will not parse never stops the others from
// governing: the run goes on from the accounts that read and the claude row names
// the one it skipped.
func TestSourceGovernsFromTheAccountsThatRead(t *testing.T) {
	h := newHarness(t)
	h.write(".cc/2/settings.json", `{"theme":`)
	report := h.on()
	wantVerdict(
		t,
		report,
		"claude",
		VerdictSource,
		"~/.claude · custom:tokyo-night · Tokyo Night · neon pink · account skipped: themesync: parse {tmp}/.cc/2/settings.json: unexpected end of JSON input",
	)
	wantVerdict(t, report, "tmux", VerdictInSync, "2 servers")
}

// scriptedClock returns the scripted instants in order, then the last one.
type scriptedClock struct {
	clock.Clock
	times []time.Time
	next  int
}

func (c *scriptedClock) Now() time.Time {
	at := c.times[min(c.next, len(c.times)-1)]
	c.next++
	return at
}

func TestLastFlipRecordsEverySurfaceOffsetFromTheSourceMtime(t *testing.T) {
	h := newHarness(t)
	origin := time.Date(2026, 10, 16, 21, 0, 0, 0, time.UTC)
	for _, rel := range []string{settingsRel, tokyoNightRel} {
		if err := os.Chtimes(h.path(rel), origin.Add(-time.Hour), origin.Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	previous := flipClock
	flipClock = &scriptedClock{times: []time.Time{origin.Add(72 * time.Hour)}}
	t.Cleanup(func() { flipClock = previous })
	// A first On applies a theme nothing was showing before: it is no flip,
	// and the source's hour-old mtime is no latency.
	h.on()
	if flip := h.state().LastFlip; flip != nil {
		t.Fatalf("a first On recorded lastFlip %+v, want none", flip)
	}

	h.write(settingsRel, `{"theme":"light"}`)
	if err := os.Chtimes(h.path(settingsRel), origin, origin); err != nil {
		t.Fatal(err)
	}
	flipClock = &scriptedClock{times: []time.Time{
		origin.Add(410 * time.Millisecond), origin.Add(630 * time.Millisecond), origin.Add(640 * time.Millisecond),
	}}
	h.sync(false)
	flip := h.state().LastFlip
	if flip == nil || flip.Tmux == nil || *flip.Tmux != 0.41 ||
		flip.Herdr == nil || *flip.Herdr != 0.63 || flip.VSCode == nil || *flip.VSCode != 0.64 ||
		flip.Source != h.path(settingsRel) || flip.At != origin.Format(time.RFC3339Nano) {
		t.Fatalf(
			"lastFlip = %+v, want tmux 0.41 herdr 0.63 vscode 0.64 from %s at %s",
			flip,
			h.path(settingsRel),
			origin,
		)
	}
	h.write(".local/state/pfm/theme/vscode-ack.json",
		`{"generation":2,"appliedAt":"2026-10-16T21:00:01.2Z","keys":[],"error":""}`)
	if got := h.status().LastFlip; got == nil || got.Ack == nil || *got.Ack != 1.2 {
		t.Fatalf("status lastFlip = %+v, want the ack at +1.2 s", got)
	}
}

func TestApplyTmuxServerIsInertUntilOnThenThemesOneSocket(t *testing.T) {
	h := newHarness(t)
	h.tmux.addServer("cc-born")
	if err := ApplyTmuxServer(
		context.Background(),
		h.tmux,
		h.stateDir,
		"cc-born",
	); err != nil ||
		h.tmux.applyCalls != 0 {
		t.Fatalf("ApplyTmuxServer before on = %v, %d applies, want a no-op", err, h.tmux.applyCalls)
	}
	h.on()
	h.tmux.addServer("cc-late")
	if err := ApplyTmuxServer(context.Background(), h.tmux, h.stateDir, "cc-late"); err != nil {
		t.Fatal(err)
	}
	if got := h.tmux.servers["cc-late"]; got["@pfm-theme"] != "custom:tokyo-night" ||
		got["@pfm-c-bg"] != "#0f0f1a" ||
		got["@pfm-theme-generation"] != "1" {
		t.Errorf("a server born after on = %v, want the applied theme at generation 1 with no source read", got)
	}
}

func TestSurfaceFailuresNameThemselvesAndNeverReadInSync(t *testing.T) {
	h := newHarness(t)
	h.tmux.failApply["cc-b"] = errors.New("lost connection")
	h.herdrReload = deps.RunResult{ExitCode: 2, Stderr: []byte("bad config")}
	h.rearm()
	report := h.on()
	wantVerdict(t, report, "tmux", VerdictError, "1 of 2 servers failed: tmux cc-b: apply: lost connection")
	wantVerdict(t, report, "herdr", VerdictError, "themesync: herdr server reload-config exited 2: bad config")
	if got := h.tmux.servers["cc-a"]["@pfm-theme"]; got != "custom:tokyo-night" {
		t.Errorf("one dead tmux server stopped the others: cc-a @pfm-theme = %q", got)
	}
	if report.OK() {
		t.Error("a report with failed surfaces is OK")
	}
	h.write("Library/Application Support/Code/User/settings.json", "{}")
	if err := os.Remove(h.path("Library/Application Support/Code/User/settings.json")); err != nil {
		t.Fatal(err)
	}
	wantVerdict(
		t,
		h.status(),
		"vscode",
		VerdictAbsent,
		"no VS Code settings.json at {tmp}/Library/Application Support/Code/User/settings.json, {tmp}/Library/Application Support/Code - Insiders/User/settings.json, {tmp}/Library/Application Support/VSCodium/User/settings.json, {tmp}/Library/Application Support/Cursor/User/settings.json",
	)
}

func TestOffAndReadBackWhenNeverOnDoNothing(t *testing.T) {
	h := newHarness(t)
	if report, err := Off(context.Background(), h.env); err != nil || len(report.Surfaces) != 0 {
		t.Fatalf("Off never on = %+v, %v, want an empty report", report, err)
	}
	if report := h.status(); report.Enabled || len(report.Surfaces) != 0 {
		t.Fatalf("ReadBack never on = %+v, want an empty report", report)
	}
	if report := h.sync(false); report.Enabled || h.exists(".local/state/pfm/theme/state.json") {
		t.Fatalf("Sync never on = %+v, want it inert", report)
	}
}

func TestLogOnceDedupesTheSameLineUntilCleared(t *testing.T) {
	h := newHarness(t)
	h.on()
	steps := []struct {
		line  string
		fresh bool
	}{{"boom", true}, {"boom", false}, {"other", true}, {"", true}, {"", false}, {"boom", true}}
	for _, step := range steps {
		fresh, err := LogOnce(h.env, step.line)
		if err != nil || fresh != step.fresh {
			t.Fatalf("LogOnce(%q) = %v, %v, want %v", step.line, fresh, err, step.fresh)
		}
	}
	if h.state().LastLog != "boom" {
		t.Errorf("lastLog = %q, want boom", h.state().LastLog)
	}
}

func TestVscodeRowFollowsTheAckAndTheProcessTable(t *testing.T) {
	h := newHarness(t)
	h.on()
	h.processes = [][]string{{"/Applications/Visual Studio Code.app/Contents/MacOS/Electron"}}
	h.rearm()
	old := time.Now().Add(-time.Minute)
	if err := os.Chtimes(h.path(".local/state/pfm/theme/current.json"), old, old); err != nil {
		t.Fatal(err)
	}
	wantVerdict(
		t,
		h.status(),
		"vscode",
		VerdictPending,
		"reload a VS Code window once: no Professor extension has acknowledged a theme yet ({tmp}/.local/state/pfm/theme/vscode-ack.json absent)",
	)
	h.write(
		".local/state/pfm/theme/vscode-ack.json",
		`{"generation":1,"appliedAt":"x","keys":[],"error":"cannot write settings"}`,
	)
	wantVerdict(t, h.status(), "vscode", VerdictError, "extension reported: cannot write settings")
	h.ackVscode(1)
	wantVerdict(t, h.status(), "vscode", VerdictInSync, "")
}

func TestFollowerRowReportsAnUnloadedAgentAsDrift(t *testing.T) {
	h := newHarness(t)
	h.on()
	h.launchctlPrintFail = true
	h.rearm()
	wantVerdict(
		t,
		h.status(),
		"follower",
		VerdictDrift,
		"launch agent is not loaded in gui/"+strconv.Itoa(os.Getuid())+"/com.professor.pfm.theme",
	)
}

func TestStatusShowsASourceChangeAsDriftUntilSynced(t *testing.T) {
	h := newHarness(t)
	h.on()
	h.write(settingsRel, `{"theme":"light"}`)
	status := h.status()
	wantVerdict(
		t,
		status,
		"tmux",
		VerdictDrift,
		"tmux cc-a: status-style = \"bg=#221634,fg=#ff9ed6\", want \"bg=#f0f0f0,fg=#000000\"; tmux cc-b: status-style = \"bg=#221634,fg=#ff9ed6\", want \"bg=#f0f0f0,fg=#000000\"",
	)
	wantVerdict(t, status, "claude", VerdictSource, "~/.claude · light · light")
	if h.state().Generation != 1 {
		t.Error("status persisted a generation bump")
	}
}

func TestAnOldShapedEnabledStateIsAppliedByTheNextSync(t *testing.T) {
	h := newHarness(t)
	h.write(
		".local/state/pfm/theme/state.json",
		`{"enabled":true,"palette":"tokyo-night","mode":"auto","generation":4}`,
	)
	report := h.sync(false)
	if !report.Changed || report.Generation != 5 || h.state().Applied == nil {
		t.Fatalf(
			"Sync over an old state = gen %d changed %v applied %v, want gen 5 applied",
			report.Generation,
			report.Changed,
			h.state().Applied,
		)
	}
}

func TestStatusOverAnOldShapedEnabledStateShowsTheResolvedSource(t *testing.T) {
	h := newHarness(t)
	h.write(
		".local/state/pfm/theme/state.json",
		`{"enabled":true,"palette":"tokyo-night","mode":"auto","generation":4}`,
	)
	status := h.status()
	if !status.Enabled {
		t.Fatalf("ReadBack over an old state = %+v, want it enabled", status)
	}
	wantVerdict(t, status, "claude", VerdictSource, "~/.claude · custom:tokyo-night · Tokyo Night · neon pink")
	if got := row(t, status, "claude"); got.Path != h.path(settingsRel) {
		t.Errorf("claude row path = %q, want %q", got.Path, h.path(settingsRel))
	}
	if status.Source == nil || status.Source.Path != h.path(settingsRel) {
		t.Errorf("report source = %+v, want the resolved %s", status.Source, h.path(settingsRel))
	}
	if h.state().Generation != 4 {
		t.Error("status persisted a generation bump")
	}

	h.write(settingsRel, `{"theme":`)
	failed := h.status()
	wantVerdict(
		t,
		failed,
		"claude",
		VerdictError,
		"themesync: parse {tmp}/.claude/settings.json: unexpected end of JSON input",
	)
	if failed.Source != nil {
		t.Errorf("report source over an unresolvable old state = %+v, want none", failed.Source)
	}
}

// tokyoNightChips is the shipped tokyo-night theme's dark host-chip render, the values the follower
// paints over the user's own @host_accent and @p_* options.
var tokyoNightChips = map[string]string{
	"@host_accent": "#c95cff", "@p_g0": "#221634", "@p_g3": "#0f0f1a", "@p_fg": "#ff9ed6",
	"@p_fg1": "#7a6fb0", "@p_fg2": "#7a6fb0", "@p_red": "#ff3d6e", "@p_amber": "#ffd23f",
}

// userChips are the host-chip values a user's tmux config sets: @p_red is not
// among them, so the theme's paint of it has no prior value to return to.
var userChips = map[string]string{
	"@host_accent": "#00e5ff", "@p_g0": "#0e1c20", "@p_g3": "#1d3238", "@p_fg": "#e6f1f3", "@p_fg1": "#9fb6bb",
}

func copyOptions(options map[string]string) map[string]string {
	out := make(map[string]string, len(options))
	for name, value := range options {
		out[name] = value
	}
	return out
}

func wantChips(t *testing.T, label string, options map[string]string) {
	t.Helper()
	for name, want := range tokyoNightChips {
		if got := options[name]; got != want {
			t.Errorf("%s: %s = %q, want the render's %q", label, name, got, want)
		}
	}
}

func TestChipsAreThemedOnAndRestoredExactlyOff(t *testing.T) {
	h := newHarness(t)
	for name, value := range userChips {
		h.tmux.servers["cc-a"][name] = value
	}
	original := copyOptions(h.tmux.servers["cc-a"])

	h.on()
	wantChips(t, "cc-a after on", h.tmux.servers["cc-a"])
	wantChips(t, "cc-b after on", h.tmux.servers["cc-b"])
	if got := h.tmux.servers["cc-a"]["@pfm-theme-prior-@host_accent"]; got != "v:#00e5ff" {
		t.Errorf("host accent prior = %q, want v:#00e5ff", got)
	}
	if got := h.tmux.servers["cc-a"]["@pfm-theme-prior-@p_red"]; got != "u:" {
		t.Errorf("unset @p_red prior = %q, want the unset sentinel u:", got)
	}

	if off, err := Off(context.Background(), h.env); err != nil || !off.OK() {
		t.Fatalf("Off = %+v, %v, want every surface restored", off.Surfaces, err)
	}
	if got := h.tmux.servers["cc-a"]; !reflect.DeepEqual(got, original) {
		t.Errorf("cc-a after off = %v, want its original %v (no @p_red, no @pfm-* left)", got, original)
	}
	for name := range h.tmux.servers["cc-b"] {
		if strings.HasPrefix(name, "@") {
			t.Errorf("cc-b kept %s after off, want a server that carried no chip options clean", name)
		}
	}
}

func TestAChipReadThatFailsCapturesNoPriorSoOffNeverErasesTheValue(t *testing.T) {
	h := newHarness(t)
	for name, value := range userChips {
		h.tmux.servers["cc-a"][name] = value
	}
	original := copyOptions(h.tmux.servers["cc-a"])
	flaky := h.env
	flaky.Tmux = flakyPriorTmux{fakeTmux: h.tmux, option: "@host_accent"}
	report, err := On(context.Background(), flaky)
	if err != nil {
		t.Fatalf("On: %v", err)
	}
	wantVerdict(
		t,
		report,
		"tmux",
		VerdictError,
		"2 of 2 servers failed: tmux cc-a: read @host_accent: tmux: server timed out; tmux cc-b: read @host_accent: tmux: server timed out",
	)
	if got, held := h.tmux.servers["cc-a"]["@pfm-theme-prior-@host_accent"]; held {
		t.Errorf("a failed read of @host_accent captured the prior %q, want none", got)
	}

	h.sync(false)
	if got := h.tmux.servers["cc-a"]["@pfm-theme-prior-@host_accent"]; got != "v:#00e5ff" {
		t.Errorf("host accent prior once the read answers = %q, want v:#00e5ff", got)
	}
	if off, err := Off(context.Background(), h.env); err != nil || !off.OK() {
		t.Fatalf("Off = %+v, %v, want every surface restored", off.Surfaces, err)
	}
	if got := h.tmux.servers["cc-a"]; !reflect.DeepEqual(got, original) {
		t.Errorf("cc-a after off = %v, want its original %v", got, original)
	}
}

func TestAServerThemedBeforeChipsGetsThemCapturedOnTheNextSync(t *testing.T) {
	h := newHarness(t)
	original := copyOptions(h.tmux.servers["cc-a"])
	for name, value := range userChips {
		original[name] = value
	}
	h.on()
	// Shape cc-a as the previous follower left it: styles themed with their
	// priors and the generation marker, no chip marker, chips at the user values.
	legacy := h.tmux.servers["cc-a"]
	for name := range tokyoNightChips {
		delete(legacy, name)
		delete(legacy, "@pfm-theme-prior-"+name)
	}
	delete(legacy, "@pfm-theme-chips")
	for name, value := range userChips {
		legacy[name] = value
	}

	h.sync(false)
	wantChips(t, "cc-a after the sync", legacy)
	if got := legacy["@pfm-theme-prior-@host_accent"]; got != "v:#00e5ff" {
		t.Errorf("host accent prior after the sync = %q, want v:#00e5ff", got)
	}
	if got := legacy["@pfm-theme-prior-@p_red"]; got != "u:" {
		t.Errorf("@p_red prior after the sync = %q, want u:", got)
	}
	if got := legacy["@pfm-theme-prior-status-style"]; got != "v:bg=green,fg=black" {
		t.Errorf("the sync recaptured status-style's prior as %q, want v:bg=green,fg=black", got)
	}

	if off, err := Off(context.Background(), h.env); err != nil || !off.OK() {
		t.Fatalf("Off = %+v, %v, want every surface restored", off.Surfaces, err)
	}
	if got := h.tmux.servers["cc-a"]; !reflect.DeepEqual(got, original) {
		t.Errorf("cc-a after off = %v, want its original %v", got, original)
	}
}

func TestAConfigResourceResetsAChipAndTheSyncHealsItKeepingThePrior(t *testing.T) {
	h := newHarness(t)
	for name, value := range userChips {
		h.tmux.servers["cc-a"][name] = value
	}
	h.on()
	wantVerdict(t, h.status(), "tmux", VerdictInSync, "2 servers")

	h.tmux.servers["cc-a"]["@host_accent"] = "#00e5ff" // a user `tmux source-file`
	wantVerdict(t, h.status(), "tmux", VerdictDrift, "tmux cc-a: @host_accent = \"#00e5ff\", want \"#c95cff\"")
	report := h.sync(false)
	wantVerdict(t, report, "tmux", VerdictInSync, "2 servers")
	if got := h.tmux.servers["cc-a"]["@host_accent"]; got != "#c95cff" {
		t.Errorf("@host_accent after the sync = %q, want the accent #c95cff", got)
	}
	if got := h.tmux.servers["cc-a"]["@pfm-theme-prior-@host_accent"]; got != "v:#00e5ff" {
		t.Errorf("host accent prior after the heal = %q, want v:#00e5ff kept", got)
	}
}
