package themesync

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/deps"
)

// TestHerdrSessionThemeIsItsWindowsAndItsServersOwn walks a named Herdr
// session's own theme: a window's pick for its session writes no account,
// makes a generation only that window paints with the session's theme, and
// reloads that session's server alone with its block while every other
// server, and the config file left behind, keep the shared theme; a later
// devbox-wide pick from the same window keeps the session's Herdr theme but
// paints the window with the shared one; a typed pick names no window.
func TestHerdrSessionThemeIsItsWindowsAndItsServersOwn(t *testing.T) {
	saved := wallClock
	wallClock = instantSleep{Clock: clock.NewFake(time.Now())}
	t.Cleanup(func() { wallClock = saved })
	h := newHarness(t)
	configPath := h.path(".config/herdr/config.toml")
	var reloads []string
	h.herdrReloadHandle = func(_ context.Context, call deps.RunCall) (deps.RunResult, error) {
		socket := ""
		for _, entry := range call.Opts.Env {
			if value, ok := strings.CutPrefix(entry, "HERDR_SOCKET_PATH="); ok {
				socket = strings.TrimPrefix(value, h.path(".config/herdr")+"/")
			}
		}
		content, err := os.ReadFile(configPath)
		if err != nil {
			return deps.RunResult{}, err
		}
		reloads = append(reloads, socket+" "+herdrBlockHead(string(content)))
		return h.herdrReload, nil
	}
	h.rearm()
	h.on()
	for _, name := range []string{"review", "notes"} {
		h.write(".config/herdr/sessions/"+name+"/herdr.sock", "")
	}
	settings := h.read(settingsRel)
	pickPath := filepath.Join(h.stateDir, vscodePickFile)
	for _, step := range []struct {
		name, pick, value, session string
		devboxWide                 string // a settings write of the shared theme instead of a session pick
		restart                    string // a session whose server binds a new socket before a plain sync
		client                     string // a session whose client starts (a log line) before a plain sync
		force                      bool   // a forced sync with nothing changed
		wantGeneration             int
		wantPick                   string
		wantSessions               map[string]herdrSessionPick
		wantWindows                map[string]string // scope → herdrSession · palette · mode · terminal.background
		wantReloads                []string
	}{
		{
			name: "a window's pick themes its session alone", pick: `{"value":"light","scope":"workspace:B"}`,
			value: "light", session: "review", wantGeneration: 2, wantPick: "workspace:B",
			wantSessions: map[string]herdrSessionPick{"review": {Value: "light", Scope: "workspace:B"}},
			wantWindows:  map[string]string{"workspace:B": "review · light · light · #ffffff"},
			wantReloads: []string{
				"sessions/review/herdr.sock light · gen 2", "herdr.sock custom:tokyo-night · gen 2",
				"sessions/notes/herdr.sock custom:tokyo-night · gen 2",
			},
		},
		{
			name: "the window's devbox-wide pick keeps its session's Herdr theme", pick: `{"value":"dark","scope":"workspace:B"}`,
			devboxWide: "dark", wantGeneration: 3, wantPick: "workspace:B",
			wantSessions: map[string]herdrSessionPick{"review": {Value: "light"}},
			wantReloads: []string{
				"sessions/review/herdr.sock light · gen 3", "herdr.sock dark · gen 3",
				"sessions/notes/herdr.sock dark · gen 3",
			},
		},
		{
			name: "a typed pick for a session names no window", value: "custom:tokyo-night", session: "notes",
			wantGeneration: 4,
			wantSessions: map[string]herdrSessionPick{
				"review": {Value: "light"}, "notes": {Value: "custom:tokyo-night"},
			},
			wantReloads: []string{
				"sessions/notes/herdr.sock custom:tokyo-night · gen 4",
				"sessions/review/herdr.sock light · gen 4", "herdr.sock dark · gen 4",
			},
		},
		{
			name: "a restarted session server gets its own theme back at the next sync", restart: "review",
			wantGeneration: 4,
			wantSessions: map[string]herdrSessionPick{
				"review": {Value: "light"}, "notes": {Value: "custom:tokyo-night"},
			},
			wantReloads: []string{
				"sessions/notes/herdr.sock custom:tokyo-night · gen 4",
				"sessions/review/herdr.sock light · gen 4", "herdr.sock dark · gen 4",
			},
		},
		{
			name: "a restarted session client gets its own theme back at the next sync", client: "review",
			wantGeneration: 4,
			wantSessions: map[string]herdrSessionPick{
				"review": {Value: "light"}, "notes": {Value: "custom:tokyo-night"},
			},
			wantReloads: []string{
				"sessions/notes/herdr.sock custom:tokyo-night · gen 4",
				"sessions/review/herdr.sock light · gen 4", "herdr.sock dark · gen 4",
			},
		},
		{
			name: "a forced sync reloads every server with its own theme though nothing changed", force: true,
			wantGeneration: 4,
			wantSessions: map[string]herdrSessionPick{
				"review": {Value: "light"}, "notes": {Value: "custom:tokyo-night"},
			},
			wantReloads: []string{
				"sessions/notes/herdr.sock custom:tokyo-night · gen 4",
				"sessions/review/herdr.sock light · gen 4", "herdr.sock dark · gen 4",
			},
		},
	} {
		reloads = nil
		if step.pick != "" {
			h.write(strings.TrimPrefix(pickPath, h.home+"/"), step.pick)
		}
		var report Report
		switch {
		case step.restart != "":
			if quiet := h.sync(false); len(reloads) != 0 || !quiet.OK() {
				t.Fatalf("%s: a sync before the restart reloaded %q, report ok %t", step.name, reloads, quiet.OK())
			}
			bound := time.Now().Add(time.Hour)
			socket := h.path(".config/herdr/sessions/" + step.restart + "/herdr.sock")
			if err := os.Chtimes(socket, bound, bound); err != nil {
				t.Fatal(err)
			}
			report = h.sync(false)
		case step.client != "":
			if quiet := h.sync(false); len(reloads) != 0 || !quiet.OK() {
				t.Fatalf("%s: a sync before the client start reloaded %q, report ok %t", step.name, reloads, quiet.OK())
			}
			log := h.path(".config/herdr/sessions/" + step.client + "/" + herdrClientLog)
			drift := "Herdr session " + step.client + " server or client started since its own theme was applied"
			line := "2026-12-14T09:43:09.5Z  INFO herdr::logging: herdr starting event=\"app.startup\" pid=1\n"
			if err := os.WriteFile(log, []byte(line), 0o644); err != nil {
				t.Fatal(err)
			}
			wantVerdict(t, h.status(), "herdr", VerdictDrift, drift)
			// A client still connecting may miss the reload: the sync leaves it uncredited.
			h.sync(false)
			wantVerdict(t, h.status(), "herdr", VerdictDrift, drift)
			line += "2026-12-14T09:43:09.6Z  INFO herdr::client::handshake: endpoint handshake succeeded generation=1\n"
			if err := os.WriteFile(log, []byte(line), 0o644); err != nil {
				t.Fatal(err)
			}
			reloads = nil
			report = h.sync(false)
			if got := h.status(); !got.OK() {
				t.Errorf("%s: status after the attached client's sync: %+v", step.name, got)
			}
		case step.force:
			report = h.sync(true)
		case step.devboxWide != "":
			h.write(settingsRel, `{"theme":"`+step.devboxWide+`"}`)
			settings = h.read(settingsRel)
			report = h.sync(false)
		default:
			result, used, err := UseHerdrSessionTheme(context.Background(), h.env, step.value, step.session)
			if err != nil || result.Value != step.value {
				t.Fatalf("%s: UseHerdrSessionTheme = %+v, %v", step.name, result, err)
			}
			report = used
		}
		state := h.state()
		gotSessions := map[string]herdrSessionPick{}
		for name, pick := range state.HerdrSessions {
			gotSessions[name] = herdrSessionPick{Value: pick.Value, Scope: pick.Scope}
		}
		contract := h.contract()
		gotWindows := map[string]string{}
		for scope, own := range contract.Windows {
			gotWindows[scope] = fmt.Sprintf("%s · %s · %s · %s",
				own.HerdrSession, own.Palette, own.Mode, own.Colors["terminal.background"])
		}
		_, pickErr := os.Stat(pickPath)
		checks := []struct{ what, got, want string }{
			{
				"generation",
				fmt.Sprint(report.Generation, " ", contract.Generation),
				fmt.Sprint(step.wantGeneration, " ", step.wantGeneration),
			},
			{"contract pick", contract.Pick, step.wantPick},
			{"sessions", fmt.Sprint(gotSessions), fmt.Sprint(step.wantSessions)},
			{"windows", fmt.Sprint(gotWindows), fmt.Sprint(nonNil(step.wantWindows))},
			{"reloads", strings.Join(reloads, " | "), strings.Join(step.wantReloads, " | ")},
			{
				"config left",
				herdrBlockHead(h.read(".config/herdr/config.toml")),
				strings.TrimPrefix(
					step.wantReloads[slices.IndexFunc(step.wantReloads, isDefaultReload)], "herdr.sock ",
				),
			},
			{settingsRel, h.read(settingsRel), settings},
			{"pick consumed", fmt.Sprint(os.IsNotExist(pickErr)), "true"},
			{"report ok", fmt.Sprint(report.OK()), "true"},
		}
		for _, check := range checks {
			if check.got != check.want {
				t.Errorf("%s: %s = %q, want %q (state %s)", step.name, check.what, check.got, check.want, h.stateDir)
			}
		}
	}
}

// TestUseHerdrSessionThemeRefuses covers the session pick's refusals: a
// name that is no session, and a sync that is off.
func TestUseHerdrSessionThemeRefuses(t *testing.T) {
	h := newHarness(t)
	for _, tc := range []struct{ session, want string }{
		{"review", "theme sync is off: run pfm theme on, then pick again"},
		{"a/b", `herdr session "a/b": not a session name`},
		{"..", `herdr session "..": not a session name`},
		{"", `herdr session "": not a session name`},
	} {
		_, _, err := UseHerdrSessionTheme(context.Background(), h.env, "light", tc.session)
		if fmt.Sprint(err) != tc.want {
			t.Errorf("session %q: error %v, want %s", tc.session, err, tc.want)
		}
	}
	if h.exists(".local/state/pfm/theme/state.json") {
		t.Errorf("a refused pick wrote %s", h.stateDir)
	}
}

// isDefaultReload is a reload line of the default session's server.
func isDefaultReload(reload string) bool { return strings.HasPrefix(reload, "herdr.sock ") }

// herdrBlockHead is the value and generation the pfm Herdr block in content names.
func herdrBlockHead(content string) string {
	_, after, found := strings.Cut(content, herdrBlockOpen+" · ")
	if !found {
		return "no pfm block"
	}
	head, _, _ := strings.Cut(after, " >>>")
	return head
}

func nonNil(windows map[string]string) map[string]string {
	if windows == nil {
		return map[string]string{}
	}
	return windows
}
