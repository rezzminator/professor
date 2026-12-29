package themesync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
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

	herdrConfigRel    = ".config/herdr/config.toml"
	vscodeSettingsRel = "Library/Application Support/Code/User/settings.json"
	stateRel          = ".local/state/pfm/theme/state.json"
	contractRel       = ".local/state/pfm/theme/current.json"
	vscodeAckRel      = ".local/state/pfm/theme/vscode-ack.json"
	followerPlistRel  = "Library/LaunchAgents/com.professor.pfm.theme.plist"
	// oldState is an enabled state written before state.json carried the applied theme.
	oldState = `{"enabled":true,"palette":"tokyo-night","mode":"auto","generation":4}`

	herdrRegistryRel = ".config/herdr/plugins.json"
	herdrManifestRel = ".config/herdr/pfm-indicators/herdr-plugin.toml"
)

type fakeTmux struct {
	mu         sync.Mutex // the engine asks from concurrent goroutines
	servers    map[string]map[string]string
	failShow   map[string]bool
	failApply  map[string]error
	applyCalls int
	// born is a chat server that starts right after the first listing, once.
	born string
	// ends is a chat server that ends right after listing number endsAt, counted from when it is set.
	ends   string
	endsAt int
	// loses is a chat server whose theme value another hand replaces right after the second listing.
	loses    string
	listings int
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
	fake.listings++
	if fake.loses != "" && fake.listings == 2 {
		fake.servers[fake.loses]["@pfm-theme"] = "other"
	}
	if fake.born != "" {
		fake.addServer(fake.born)
		fake.born = ""
	}
	if fake.ends != "" {
		fake.endsAt--
		if fake.endsAt == 0 {
			delete(fake.servers, fake.ends)
			fake.ends = ""
		}
	}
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
	noErr(t, os.Unsetenv("HERDR_CONFIG_PATH"))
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
	harness.write(herdrConfigRel, fixtureHerdr)
	harness.write(herdrRegistryRel, `[{"plugin_id":"professor.indicators","name":"x"}]`)
	harness.write(vscodeSettingsRel, fixtureVscode)
	harness.rearm()
	return harness
}

func (h *harness) path(rel string) string { return filepath.Join(h.home, filepath.FromSlash(rel)) }

func (h *harness) write(rel, content string) {
	h.t.Helper()
	h.must(os.MkdirAll(filepath.Dir(h.path(rel)), 0o755))
	h.must(os.WriteFile(h.path(rel), []byte(content), 0o644))
}

func (h *harness) must(err error) {
	h.t.Helper()
	if err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) stat(rel string) os.FileInfo {
	h.t.Helper()
	info, err := os.Stat(h.path(rel))
	h.must(err)
	return info
}

func (h *harness) age(rel string, at time.Time) {
	h.t.Helper()
	h.must(os.Chtimes(h.path(rel), at, at))
}

func (h *harness) read(rel string) string {
	h.t.Helper()
	content, err := os.ReadFile(h.path(rel))
	h.must(err)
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
		h.must(os.Mkdir(dir, 0o755))
		if argv == nil {
			continue
		}
		cmdline := strings.Join(argv, "\x00")
		if cmdline != "" {
			cmdline += "\x00"
		}
		h.must(os.WriteFile(filepath.Join(dir, "cmdline"), []byte(cmdline), 0o644))
	}
	table, err := gather.OpenProcFS(root)
	h.must(err)
	return table
}

// run is a verb that must not fail.
func (h *harness) run(name string, verb func() (Report, error)) Report {
	h.t.Helper()
	report, err := verb()
	if err != nil {
		h.t.Fatalf("%s: %v", name, err)
	}
	return report
}

func (h *harness) on() Report {
	h.t.Helper()
	return h.run("On", func() (Report, error) { return On(context.Background(), h.env) })
}

func (h *harness) sync(force bool) Report {
	h.t.Helper()
	return h.run("Sync", func() (Report, error) { return Sync(context.Background(), h.env, force) })
}

func (h *harness) status() Report {
	h.t.Helper()
	return h.run("ReadBack", func() (Report, error) { return ReadBack(context.Background(), h.env) })
}

func (h *harness) off() Report {
	h.t.Helper()
	return h.run("Off", func() (Report, error) { return Off(context.Background(), h.env) })
}

// restoreAll is an off every surface of which restored.
func (h *harness) restoreAll() Report {
	h.t.Helper()
	report := h.off()
	if !report.OK() {
		h.t.Fatalf("Off = %+v, want every surface restored", report.Surfaces)
	}
	return report
}

func (h *harness) state() themeState {
	h.t.Helper()
	state, _, err := stateStore{dir: h.stateDir}.load()
	h.must(err)
	return state
}

func (h *harness) ackVscode(generation int) {
	h.t.Helper()
	h.write(vscodeAckRel, fmt.Sprintf(
		`{"generation":%d,"appliedAt":"2026-10-16T03:00:00Z","keys":["terminal.background"],"error":""}`,
		generation,
	))
}

// wantOptions asserts each named tmux option of one server ("" = unset).
func (h *harness) wantOptions(label, socket string, want map[string]string) {
	h.t.Helper()
	for name, value := range want {
		if got := h.tmux.servers[socket][name]; got != value {
			h.t.Errorf("%s: %s %s = %q, want %q", label, socket, name, got, value)
		}
	}
}

// withChips sets the user's own host chips on cc-a and returns cc-a's options as they then stand.
func (h *harness) withChips() map[string]string {
	maps.Copy(h.tmux.servers["cc-a"], userChips)
	return maps.Clone(h.tmux.servers["cc-a"])
}

// wantRestored asserts off returned cc-a to exactly the options it had: no @p_red, no @pfm-* left.
func (h *harness) wantRestored(original map[string]string) {
	h.t.Helper()
	h.restoreAll()
	if got := h.tmux.servers["cc-a"]; !maps.Equal(got, original) {
		h.t.Errorf("cc-a after off = %v, want its original %v", got, original)
	}
}

// flipAt pins the clock a flip's offsets are measured on for one test.
func flipAt(t *testing.T, times ...time.Time) {
	t.Helper()
	previous := flipClock
	flipClock = &scriptedClock{times: times}
	t.Cleanup(func() { flipClock = previous })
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
	herdrBefore, vscodeBefore := h.read(herdrConfigRel), h.read(vscodeSettingsRel)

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
	wantVerdict(t, report, "herdr", VerdictInSync, "")
	wantVerdict(t, report, "follower", VerdictInSync, "")
	wantVerdict(t, report, "vscode", VerdictPending, "applies when VS Code starts")
	if !h.state().Enabled || !h.exists(followerPlistRel) {
		t.Fatal("On wrote no enabled state or no follower plist")
	}
	for _, socket := range []string{"cc-a", "cc-b"} {
		h.wantOptions("after on", socket, map[string]string{
			"@pfm-c-bg": "#0f0f1a", "@pfm-state-working": "#2d9bff", "@pfm-state-blocked": "#ffd23f",
			"@pfm-state-done": "#00ffa3", "@pfm-state-idle": "#9b8fd6", "@pfm-theme": "custom:tokyo-night",
		})
	}
	status := h.status()
	wantVerdict(t, status, "tmux", VerdictInSync, "2 servers")
	wantVerdict(t, status, "herdr", VerdictInSync, "")
	wantVerdict(t, status, "vscode", VerdictPending, "applies when VS Code starts")
	h.ackVscode(1)
	wantVerdict(t, h.status(), "vscode", VerdictInSync, "")

	off := h.restoreAll()
	if off.Enabled {
		t.Fatalf("Off = %+v, want it disabled", off)
	}
	wantVerdict(t, off, "claude", VerdictSource, "never written")
	if got := h.read(settingsRel) + h.read(tokyoNightRel); got != claudeBefore {
		t.Error("the Claude settings or theme file changed across on and off")
	}
	if h.read(herdrConfigRel) != herdrBefore {
		t.Error("herdr config.toml is not byte-identical after off")
	}
	h.wantOptions("after off", "cc-a", map[string]string{"status-style": "bg=green,fg=black", "@pfm-theme": ""})
	if h.exists(followerPlistRel) {
		t.Error("off left the follower plist")
	}
	var contract vscodeContract
	if err := json.Unmarshal([]byte(h.read(contractRel)), &contract); err != nil || contract.Enabled {
		t.Errorf("current.json after off = %+v (%v), want disabled", contract, err)
	}
	if h.read(vscodeSettingsRel) != vscodeBefore {
		t.Error("pfm edited the VS Code settings.json")
	}
}

func TestSyncWithNothingChangedWritesAndRunsNothing(t *testing.T) {
	h := newHarness(t)
	h.on()
	h.ackVscode(1)
	before := h.stat(stateRel)
	applies := h.tmux.applyCalls
	report := h.sync(false)
	if report.Changed || !report.OK() || report.Generation != 1 {
		t.Fatalf("Sync with nothing changed = changed %v ok %v gen %d, want a silent gen 1",
			report.Changed, report.OK(), report.Generation)
	}
	if !os.SameFile(before, h.stat(stateRel)) || h.tmux.applyCalls != applies {
		t.Error("a sync that changed nothing wrote state.json or applied a tmux server")
	}
}

func TestSyncFollowsASourceChangeAndBumpsOneGeneration(t *testing.T) {
	h := newHarness(t)
	h.on()
	h.write(settingsRel, `{"theme":"light"}`)
	report := h.sync(false)
	if report.Generation != 2 || !report.Changed || report.Appearance != Light || report.Source.Value != "light" {
		t.Fatalf("Sync = gen %d changed %v appearance %s source %+v, want gen 2 light",
			report.Generation, report.Changed, report.Appearance, report.Source)
	}
	h.wantOptions("the light theme", "cc-a", map[string]string{"@pfm-c-bg": "#ffffff"})
	if block := h.read(herdrConfigRel); !strings.Contains(block, `name = "tokyo-night-day"`) ||
		!strings.Contains(block, `panel_bg = "#ffffff"`) || !strings.Contains(block, "gen 2 >>>") {
		t.Errorf("herdr config not at the light theme, gen 2:\n%s", block)
	}
	if !strings.Contains(h.read(contractRel), `"generation": 2`) {
		t.Error("the VS Code contract is not at generation 2")
	}
}

func TestAutoSourceFollowsTheSystemAppearance(t *testing.T) {
	h := newHarness(t)
	h.write(settingsRel, `{"theme":"auto"}`)
	h.on()
	herdr := h.read(herdrConfigRel)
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
	wantVerdict(t, report, "claude", VerdictSource,
		"~/.claude · auto · auto · system appearance unreadable, drawing light: "+
			"themesync: defaults read AppleInterfaceStyle exited 1: defaults: broken plist")
	if report.Appearance != Light || h.tmux.servers["cc-a"]["@pfm-c-bg"] != "#ffffff" {
		t.Errorf("an unreadable system side gave appearance %s tmux bg %q, want the last side light #ffffff",
			report.Appearance, h.tmux.servers["cc-a"]["@pfm-c-bg"])
	}
}

func TestSourceErrorNamesTheFileAndWritesNoSurface(t *testing.T) {
	h := newHarness(t)
	h.write(settingsRel, `{"theme":"custom:missing"}`)
	herdrBefore := h.read(herdrConfigRel)
	report := h.on()
	if len(report.Surfaces) != 1 || report.OK() {
		t.Fatalf("On with a missing custom theme = %+v, want only the failed claude row", report.Surfaces)
	}
	wantVerdict(t, report, "claude", VerdictError,
		"{tmp}/.claude/settings.json: custom theme missing: "+
			"open {tmp}/.claude/themes/missing.json: no such file or directory")
	if h.exists(stateRel) || h.read(herdrConfigRel) != herdrBefore || h.tmux.applyCalls != 0 {
		t.Error("a source error wrote the state, a surface or a tmux server")
	}

	h.write(settingsRel, `{"theme":"dark"}`)
	h.on()
	h.write(settingsRel, `{"theme":`)
	status := h.status()
	wantVerdict(t, status, "claude", VerdictError,
		"themesync: parse {tmp}/.claude/settings.json: unexpected end of JSON input")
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
	wantVerdict(t, report, "claude", VerdictSource,
		"~/.claude · custom:tokyo-night · Tokyo Night · neon pink · account skipped: "+
			"themesync: parse {tmp}/.cc/2/settings.json: unexpected end of JSON input")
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
	h.age(settingsRel, origin.Add(-time.Hour))
	h.age(tokyoNightRel, origin.Add(-time.Hour))
	flipAt(t, origin.Add(72*time.Hour))
	// A first On applies a theme nothing was showing before: it is no flip,
	// and the source's hour-old mtime is no latency.
	h.on()
	if flip := h.state().LastFlip; flip != nil {
		t.Fatalf("a first On recorded lastFlip %+v, want none", flip)
	}

	h.write(settingsRel, `{"theme":"light"}`)
	h.age(settingsRel, origin)
	flipAt(t, origin.Add(410*time.Millisecond), origin.Add(630*time.Millisecond), origin.Add(640*time.Millisecond))
	h.sync(false)
	flip := h.state().LastFlip
	if flip == nil || flip.Tmux == nil || *flip.Tmux != 0.41 ||
		flip.Herdr == nil || *flip.Herdr != 0.63 || flip.VSCode == nil || *flip.VSCode != 0.64 ||
		flip.Source != h.path(settingsRel) || flip.At != origin.Format(time.RFC3339Nano) {
		t.Fatalf("lastFlip = %+v, want tmux 0.41 herdr 0.63 vscode 0.64 from %s at %s",
			flip, h.path(settingsRel), origin)
	}
	h.write(vscodeAckRel, `{"generation":2,"appliedAt":"2026-10-16T21:00:01.2Z","keys":[],"error":""}`)
	if got := h.status().LastFlip; got == nil || got.Ack == nil || *got.Ack != 1.2 {
		t.Fatalf("status lastFlip = %+v, want the ack at +1.2 s", got)
	}
}

// A chat whose tmux server starts between the apply's listing and the read-back's is themed by the run that
// meets it, never reported as drift; a server that lost its theme after the run themed it still is, and so is a
// newborn that refuses the theme (escape install/day: `pfm theme on` while chats were opening).
func TestATmuxServerBornDuringAThemeRunIsThemedByIt(t *testing.T) {
	for _, tc := range []struct {
		name    string
		run     func(h *harness) Report
		refused error
		loses   string
		verdict Verdict
		detail  string
	}{
		{
			name: "a themed server that lost its theme before the read-back", run: (*harness).on, loses: "cc-a",
			verdict: VerdictDrift, detail: `tmux cc-a: @pfm-theme = "other", want "custom:tokyo-night"`,
		},
		{name: "on", run: (*harness).on, verdict: VerdictInSync, detail: "3 servers"},
		{name: "forced sync", run: func(h *harness) Report {
			h.on()
			h.tmux.born = "cc-born"
			return h.sync(true)
		}, verdict: VerdictInSync, detail: "3 servers"},
		{
			name: "a newborn that refuses the theme", run: (*harness).on, refused: errors.New("refused"),
			verdict: VerdictError, detail: "tmux cc-born: apply: refused",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			h.tmux.loses = tc.loses
			if tc.name != "forced sync" && tc.loses == "" {
				h.tmux.born = "cc-born"
			}
			h.tmux.failApply["cc-born"] = tc.refused
			report := tc.run(h)
			var tmux SurfaceResult
			for _, row := range report.Surfaces {
				if row.Surface == surfaceTmux {
					tmux = row
				}
			}
			if tmux.Verdict != tc.verdict || tmux.Detail != tc.detail {
				t.Fatalf("tmux row = %s %q, want %s %q", tmux.Verdict, tmux.Detail, tc.verdict, tc.detail)
			}
			if tc.loses != "" {
				return
			}
			if tc.refused != nil {
				h.wantOptions("the newborn that refused", "cc-born", map[string]string{
					"status-style": "bg=green,fg=black", "@pfm-theme": "", "@pfm-theme-generation": "",
				})
				return
			}
			want := maps.Clone(tokyoNightChips)
			maps.Copy(want, map[string]string{
				"status-style": "bg=#221634,fg=#ff9ed6", "@pfm-theme": "custom:tokyo-night",
				"@pfm-theme-prior-status-style": "v:bg=green,fg=black", "@pfm-theme-generation": "1",
				"@pfm-theme-chips": "1",
			})
			h.wantOptions("the chat born during the run", "cc-born", want)
		})
	}
}

// A chat that ends between a listing and the run's read or write of its server leaves nothing to theme, read or
// restore: it is left out of the row, never an ERROR.
func TestATmuxServerEndingDuringAThemeRunIsLeftOut(t *testing.T) {
	for _, tc := range []struct {
		name    string
		themed  bool
		run     func(h *harness) Report
		ends    string
		endsAt  int
		alone   bool
		verdict Verdict
		detail  string
	}{
		{name: "before the apply", run: (*harness).on, endsAt: 1, verdict: VerdictInSync, detail: "1 server"},
		{name: "before the read-back", run: (*harness).on, endsAt: 2, verdict: VerdictInSync, detail: "1 server"},
		{name: "before a status read", themed: true, run: (*harness).status, endsAt: 1, verdict: VerdictInSync, detail: "1 server"},
		{name: "before an off restores it", themed: true, run: (*harness).off, endsAt: 1, verdict: VerdictRestored, detail: "1 server"},
		{name: "the only server", run: (*harness).on, endsAt: 1, alone: true, verdict: VerdictAbsent, detail: noTmuxServers},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			if tc.themed {
				h.on()
			}
			if tc.alone {
				delete(h.tmux.servers, "cc-b")
			}
			h.tmux.ends, h.tmux.endsAt = "cc-a", tc.endsAt
			var tmux SurfaceResult
			for _, row := range tc.run(h).Surfaces {
				if row.Surface == surfaceTmux {
					tmux = row
				}
			}
			if tmux.Verdict != tc.verdict || tmux.Detail != tc.detail {
				t.Fatalf("tmux row = %s %q, want %s %q", tmux.Verdict, tmux.Detail, tc.verdict, tc.detail)
			}
		})
	}
}

func TestApplyTmuxServerIsInertUntilOnThenThemesOneSocket(t *testing.T) {
	h := newHarness(t)
	h.tmux.addServer("cc-born")
	if err := ApplyTmuxServer(context.Background(), h.tmux, h.stateDir, "cc-born"); err != nil ||
		h.tmux.applyCalls != 0 {
		t.Fatalf("ApplyTmuxServer before on = %v, %d applies, want a no-op", err, h.tmux.applyCalls)
	}
	h.on()
	h.tmux.addServer("cc-late")
	h.must(ApplyTmuxServer(context.Background(), h.tmux, h.stateDir, "cc-late"))
	h.wantOptions("a server born after on, no source read", "cc-late", map[string]string{
		"@pfm-theme": "custom:tokyo-night", "@pfm-c-bg": "#0f0f1a", "@pfm-theme-generation": "1",
	})
}

func TestSurfaceFailuresNameThemselvesAndNeverReadInSync(t *testing.T) {
	h := newHarness(t)
	h.tmux.failApply["cc-b"] = errors.New("lost connection")
	h.herdrReload = deps.RunResult{ExitCode: 2, Stderr: []byte("bad config")}
	h.rearm()
	report := h.on()
	wantVerdict(t, report, "tmux", VerdictError, "1 of 2 servers failed: tmux cc-b: apply: lost connection")
	wantVerdict(t, report, "herdr", VerdictError, "themesync: herdr server reload-config exited 2: bad config")
	h.wantOptions("one dead tmux server stops no other", "cc-a", map[string]string{"@pfm-theme": "custom:tokyo-night"})
	if report.OK() {
		t.Error("a report with failed surfaces is OK")
	}
	h.must(os.Remove(h.path(vscodeSettingsRel)))
	wantVerdict(t, h.status(), "vscode", VerdictAbsent,
		"no VS Code settings.json at {tmp}/Library/Application Support/Code/User/settings.json, "+
			"{tmp}/Library/Application Support/Code - Insiders/User/settings.json, "+
			"{tmp}/Library/Application Support/VSCodium/User/settings.json, "+
			"{tmp}/Library/Application Support/Cursor/User/settings.json")
}

func TestOffAndReadBackWhenNeverOnDoNothing(t *testing.T) {
	h := newHarness(t)
	if report := h.off(); len(report.Surfaces) != 0 {
		t.Fatalf("Off never on = %+v, want an empty report", report)
	}
	if report := h.status(); report.Enabled || len(report.Surfaces) != 0 {
		t.Fatalf("ReadBack never on = %+v, want an empty report", report)
	}
	if report := h.sync(false); report.Enabled || h.exists(stateRel) {
		t.Fatalf("Sync never on = %+v, want it inert", report)
	}
}

func TestVscodeRowFollowsTheAckAndTheProcessTable(t *testing.T) {
	h := newHarness(t)
	h.on()
	h.processes = [][]string{{"/Applications/Visual Studio Code.app/Contents/MacOS/Electron"}}
	h.rearm()
	h.age(contractRel, time.Now().Add(-time.Minute))
	wantVerdict(t, h.status(), "vscode", VerdictPending,
		"reload a VS Code window once: no Professor extension has acknowledged a theme yet "+
			"({tmp}/.local/state/pfm/theme/vscode-ack.json absent)")
	h.write(vscodeAckRel, `{"generation":1,"appliedAt":"x","keys":[],"error":"cannot write settings"}`)
	wantVerdict(t, h.status(), "vscode", VerdictError, "extension reported: cannot write settings")
	h.ackVscode(1)
	wantVerdict(t, h.status(), "vscode", VerdictInSync, "")
}

func TestFollowerRowReportsAnUnloadedAgentAsDrift(t *testing.T) {
	h := newHarness(t)
	h.on()
	h.launchctlPrintFail = true
	h.rearm()
	wantVerdict(t, h.status(), "follower", VerdictDrift,
		"launch agent is not loaded in gui/"+strconv.Itoa(os.Getuid())+"/com.professor.pfm.theme")
}

func TestStatusShowsASourceChangeAsDriftUntilSynced(t *testing.T) {
	h := newHarness(t)
	h.on()
	h.write(settingsRel, `{"theme":"light"}`)
	status := h.status()
	wantVerdict(t, status, "tmux", VerdictDrift,
		"tmux cc-a: status-style = \"bg=#221634,fg=#ff9ed6\", want \"bg=#f0f0f0,fg=#000000\"; "+
			"tmux cc-b: status-style = \"bg=#221634,fg=#ff9ed6\", want \"bg=#f0f0f0,fg=#000000\"")
	wantVerdict(t, status, "claude", VerdictSource, "~/.claude · light · light")
	if h.state().Generation != 1 {
		t.Error("status persisted a generation bump")
	}
}

func TestAnOldShapedEnabledStateIsAppliedByTheNextSync(t *testing.T) {
	h := newHarness(t)
	h.write(stateRel, oldState)
	report := h.sync(false)
	if !report.Changed || report.Generation != 5 || h.state().Applied == nil {
		t.Fatalf("Sync over an old state = gen %d changed %v applied %v, want gen 5 applied",
			report.Generation, report.Changed, h.state().Applied)
	}
}

func TestStatusOverAnOldShapedEnabledStateShowsTheResolvedSource(t *testing.T) {
	h := newHarness(t)
	h.write(stateRel, oldState)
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
	wantVerdict(t, failed, "claude", VerdictError,
		"themesync: parse {tmp}/.claude/settings.json: unexpected end of JSON input")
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

func TestChipsAreThemedOnAndRestoredExactlyOff(t *testing.T) {
	h := newHarness(t)
	original := h.withChips()
	h.on()
	h.wantOptions("after on", "cc-a", tokyoNightChips)
	h.wantOptions("after on", "cc-b", tokyoNightChips)
	h.wantOptions("priors, an unset @p_red as the sentinel u:", "cc-a", map[string]string{
		"@pfm-theme-prior-@host_accent": "v:#00e5ff", "@pfm-theme-prior-@p_red": "u:",
	})
	h.wantRestored(original)
	for name := range h.tmux.servers["cc-b"] {
		if strings.HasPrefix(name, "@") {
			t.Errorf("cc-b kept %s after off, want a server that carried no chip options clean", name)
		}
	}
}

func TestAChipReadThatFailsCapturesNoPriorSoOffNeverErasesTheValue(t *testing.T) {
	h := newHarness(t)
	original := h.withChips()
	flaky := h.env
	flaky.Tmux = flakyPriorTmux{fakeTmux: h.tmux, option: "@host_accent"}
	report, err := On(context.Background(), flaky)
	if err != nil {
		t.Fatalf("On: %v", err)
	}
	wantVerdict(t, report, "tmux", VerdictError,
		"2 of 2 servers failed: tmux cc-a: read @host_accent: tmux: server timed out; "+
			"tmux cc-b: read @host_accent: tmux: server timed out")
	if got, held := h.tmux.servers["cc-a"]["@pfm-theme-prior-@host_accent"]; held {
		t.Errorf("a failed read of @host_accent captured the prior %q, want none", got)
	}
	h.sync(false)
	h.wantOptions("once the read answers", "cc-a", map[string]string{"@pfm-theme-prior-@host_accent": "v:#00e5ff"})
	h.wantRestored(original)
}

func TestAServerThemedBeforeChipsGetsThemCapturedOnTheNextSync(t *testing.T) {
	h := newHarness(t)
	original := maps.Clone(h.tmux.servers["cc-a"])
	maps.Copy(original, userChips)
	h.on()
	// Shape cc-a as the previous follower left it: styles themed with their
	// priors and the generation marker, no chip marker, chips at the user values.
	legacy := h.tmux.servers["cc-a"]
	for name := range tokyoNightChips {
		delete(legacy, name)
		delete(legacy, "@pfm-theme-prior-"+name)
	}
	delete(legacy, "@pfm-theme-chips")
	maps.Copy(legacy, userChips)

	h.sync(false)
	h.wantOptions("after the sync", "cc-a", tokyoNightChips)
	h.wantOptions("priors, status-style's not recaptured", "cc-a", map[string]string{
		"@pfm-theme-prior-@host_accent": "v:#00e5ff", "@pfm-theme-prior-@p_red": "u:",
		"@pfm-theme-prior-status-style": "v:bg=green,fg=black",
	})
	h.wantRestored(original)
}

func TestAConfigResourceResetsAChipAndTheSyncHealsItKeepingThePrior(t *testing.T) {
	h := newHarness(t)
	h.withChips()
	h.on()
	wantVerdict(t, h.status(), "tmux", VerdictInSync, "2 servers")

	h.tmux.servers["cc-a"]["@host_accent"] = "#00e5ff" // a user `tmux source-file`
	wantVerdict(t, h.status(), "tmux", VerdictDrift, "tmux cc-a: @host_accent = \"#00e5ff\", want \"#c95cff\"")
	wantVerdict(t, h.sync(false), "tmux", VerdictInSync, "2 servers")
	h.wantOptions("after the heal", "cc-a", map[string]string{
		"@host_accent": "#c95cff", "@pfm-theme-prior-@host_accent": "v:#00e5ff",
	})
}
