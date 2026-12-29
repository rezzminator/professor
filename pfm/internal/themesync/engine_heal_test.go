package themesync

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// The sync's healing and its fault doors: files that come and go after set,
// an apply racing off, surfaces that cannot be looked at, a failed prior read,
// and the follower's every-minute sync re-applying only what drifted.

// gatedTmux holds the first Show on one socket until released, so a test can
// run another verb while that apply is in flight.
type gatedTmux struct {
	*fakeTmux
	socket  string
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (gated *gatedTmux) Show(ctx context.Context, socket, name string) (string, error) {
	if socket == gated.socket {
		gated.once.Do(func() {
			close(gated.started)
			<-gated.release
		})
	}
	return gated.fakeTmux.Show(ctx, socket, name)
}

func (gated *gatedTmux) ShowAll(ctx context.Context, socket string, names []string) (map[string]string, error) {
	return showEach(ctx, gated.Show, socket, names)
}

func TestApplyTmuxServerNeverFinishesAfterAnOffThatRestoredTheServer(t *testing.T) {
	h := newHarness(t)
	h.on()
	h.tmux.addServer("cc-born")
	gated := &gatedTmux{fakeTmux: h.tmux, socket: "cc-born", started: make(chan struct{}), release: make(chan struct{})}
	applied := make(chan error, 1)
	fake := clock.NewFake(time.Unix(0, 0))
	testwait.ProcessClock(t, fake) // off polls the held state lock on it
	go func() { applied <- ApplyTmuxServer(context.Background(), gated, h.stateDir, "cc-born") }()
	testwait.Receive(t, "ApplyTmuxServer to reach the server", gated.started)
	turnedOff := make(chan error, 1)
	go func() {
		_, err := Off(context.Background(), h.env)
		turnedOff <- err
	}()
	var offErr error
	// Off either ran to the end mid-apply (the apply took no lock) or waits on the state lock the
	// in-flight apply holds; the apply is released once Off has done one or the other.
	offDone := false
	testwait.Until(t, "off to finish or to wait on the state lock", func() (bool, string) {
		select {
		case offErr = <-turnedOff:
			offDone = true
			return true, "off finished"
		default:
		}
		return testwait.Blocked("filelock.Await", "themesync.stateStore.lock")
	})
	close(gated.release)
	if !offDone {
		testwait.Drive(t, "off to take the released lock", fake, func() { offErr = <-turnedOff })
	}
	noErr(t, <-applied)
	if offErr != nil {
		t.Fatal(offErr)
	}
	if theme, ok := h.tmux.servers["cc-born"]["@pfm-theme"]; ok {
		t.Fatalf("an apply in flight finished after off and left cc-born themed (@pfm-theme=%s)", theme)
	}
}

func TestUnstatableSurfaceFileReadsBackAsError(t *testing.T) {
	h := newHarness(t)
	h.on()
	h.must(os.Remove(h.path(vscodeSettingsRel)))
	// A link to itself fails every stat with ELOOP, root or not.
	h.must(os.Symlink(h.path(vscodeSettingsRel), h.path(vscodeSettingsRel)))
	wantVerdict(t, h.status(), "vscode", VerdictError,
		"themesync: stat {tmp}/Library/Application Support/Code/User/settings.json: "+
			"stat {tmp}/Library/Application Support/Code/User/settings.json: too many levels of symbolic links")
}

// flakyPriorTmux fails every read of one captured prior, as a tmux call that
// times out would.
type flakyPriorTmux struct {
	*fakeTmux
	option string
}

func (flaky flakyPriorTmux) Show(ctx context.Context, socket, name string) (string, error) {
	if name == flaky.option {
		return "", errors.New("tmux: server timed out")
	}
	return flaky.fakeTmux.Show(ctx, socket, name)
}

func (flaky flakyPriorTmux) ShowAll(ctx context.Context, socket string, names []string) (map[string]string, error) {
	return showEach(ctx, flaky.Show, socket, names)
}

func TestReapplyNeverRecapturesThePriorOfAThemedServer(t *testing.T) {
	h := newHarness(t)
	h.on()
	flaky := h.env
	flaky.Tmux = flakyPriorTmux{fakeTmux: h.tmux, option: "@pfm-theme-prior-mode-style"}
	_, err := Sync(context.Background(), flaky, true)
	h.must(err)
	h.off()
	h.wantOptions("off restores the user's", "cc-a", map[string]string{"mode-style": "bg=yellow,fg=black"})
}

func TestOffPreservesTmuxPriorsWhenReadsFail(t *testing.T) {
	for _, option := range []string{"mode-style", "@host_accent", tmuxGenerationKey, tmuxChipsKey} {
		t.Run(option, func(t *testing.T) {
			h := newHarness(t)
			h.tmux.servers["cc-a"]["@host_accent"] = "#123456"
			h.on()
			read := option
			if option != tmuxGenerationKey && option != tmuxChipsKey {
				read = tmuxPriorName(option)
			}
			themed := map[string]string{
				"mode-style":                  h.tmux.servers["cc-a"]["mode-style"],
				tmuxPriorName("mode-style"):   h.tmux.servers["cc-a"][tmuxPriorName("mode-style")],
				tmuxPriorName("@host_accent"): "v:#123456",
			}
			flaky := h.env
			flaky.Tmux = flakyPriorTmux{fakeTmux: h.tmux, option: read}
			report, err := Off(context.Background(), flaky)
			h.must(err)
			failed := ": tmux: server timed out"
			wantVerdict(t, report, surfaceTmux, VerdictError,
				"tmux cc-a: read "+read+failed+"; tmux cc-b: read "+read+failed)
			h.wantOptions("a failed observation changes no setting or prior", "cc-a", themed)
			if !RestorePending(h.stateDir) {
				t.Error("failed prior read left no restore retry obligation")
			}
			h.off()
			h.wantOptions("the retry restores", "cc-a",
				map[string]string{"mode-style": "bg=yellow,fg=black", "@host_accent": "#123456"})
		})
	}
}

// A real tmux Apply can fail after a prefix, leaving saved priors and themed styles but no marker.
func TestApplyPreservesTmuxPriorsAfterPartialApply(t *testing.T) {
	// Only cc-a holds a prior to re-read; both servers read the generation and the chips.
	bothFail := func(read string) string {
		failed := "read " + read + ": tmux: server timed out"
		return "2 of 2 servers failed: tmux cc-a: " + failed + "; tmux cc-b: " + failed
	}
	for read, want := range map[string]string{
		tmuxPriorName("mode-style"): "1 of 2 servers failed: tmux cc-a: " +
			"read @pfm-theme-prior-mode-style: tmux: server timed out",
		tmuxGenerationKey: bothFail("@pfm-theme-generation"),
		tmuxChipsKey:      bothFail("@pfm-theme-chips"),
	} {
		t.Run(read, func(t *testing.T) {
			h := newHarness(t)
			h.on()
			delete(h.tmux.servers["cc-a"], tmuxGenerationKey)
			flaky := h.env
			flaky.Tmux = flakyPriorTmux{fakeTmux: h.tmux, option: read}
			report, err := Sync(context.Background(), flaky, true)
			h.must(err)
			wantVerdict(t, report, surfaceTmux, VerdictError, want)
			h.wantOptions("the original prior kept", "cc-a",
				map[string]string{tmuxPriorName("mode-style"): "v:bg=yellow,fg=black"})
			h.off()
			h.wantOptions("off restores the user's", "cc-a", map[string]string{"mode-style": "bg=yellow,fg=black"})
		})
	}
}

func TestSyncReappliesOnlyTheDriftedSurfaceAndRewritesNoState(t *testing.T) {
	h := newHarness(t)
	h.on()
	h.age(contractRel, time.Now().Add(-time.Minute))
	h.processes = [][]string{{"/Applications/Visual Studio Code.app/Contents/MacOS/Electron"}}
	h.rearm()
	// An ack left at another generation while VS Code runs is the one drift.
	h.ackVscode(9)
	stateBefore := h.stat(stateRel)
	applyCalls := h.tmux.applyCalls
	report := h.sync(false)
	wantVerdict(t, report, "vscode", VerdictDrift,
		"extension ack is at generation 9, want 1: no VS Code window running Professor on this machine applied it; "+
			"a Remote-SSH window runs Professor here only when the client's Professor is 0.6.0 or later: "+
			"update it there and reload the window")
	wantVerdict(t, report, "tmux", VerdictInSync, "2 servers")
	if h.tmux.applyCalls != applyCalls {
		t.Errorf("a vscode-only drift re-applied tmux: %d apply calls, want %d", h.tmux.applyCalls, applyCalls)
	}
	if !os.SameFile(stateBefore, h.stat(stateRel)) {
		t.Error("a sync that changed nothing rewrote state.json")
	}
}

func TestFlipPersistsOnlyMeasuredSurfacesIncludingZero(t *testing.T) {
	for _, failure := range []bool{false, true} {
		t.Run(map[bool]string{false: "absent", true: "error"}[failure], func(t *testing.T) {
			h := newHarness(t)
			h.on()
			if failure {
				for socket := range h.tmux.servers {
					h.tmux.failApply[socket] = errors.New("apply refused")
				}
			} else {
				h.tmux.servers = map[string]map[string]string{}
			}
			h.write(settingsRel, `{"theme":"light"}`)
			origin := time.Now().Add(time.Hour)
			h.age(settingsRel, origin)
			flipAt(t, origin)
			h.sync(false)
			// state() reloads JSON; marshal once more to prove presence survives a round trip.
			encoded, err := json.Marshal(h.state().LastFlip)
			h.must(err)
			var fields map[string]json.RawMessage
			h.must(json.Unmarshal(encoded, &fields))
			if _, exists := fields["tmux"]; exists {
				t.Errorf("unmeasured tmux offset persisted: %s", encoded)
			}
			for _, surface := range []string{"herdr", "vscode"} {
				if string(fields[surface]) != "0" {
					t.Errorf("measured zero %s offset lost: %s", surface, encoded)
				}
			}
		})
	}
}

// An off that could not restore a surface keeping no file snapshot (a tmux
// server, the follower) leaves the off pending, so the uninstall rerun runs
// it again; the off that restores it clears the mark.
func TestOffThatFailsASurfaceLeavesTheOffPending(t *testing.T) {
	h := newHarness(t)
	h.on()
	h.tmux.failApply["cc-b"] = errors.New("lost connection")
	wantVerdict(t, h.off(), "tmux", VerdictError, "tmux cc-b: restore: lost connection")
	if !RestorePending(h.stateDir) {
		t.Fatal("RestorePending = false after an off left tmux server cc-b themed, want true")
	}
	delete(h.tmux.failApply, "cc-b")
	h.restoreAll()
	if RestorePending(h.stateDir) {
		t.Fatal("RestorePending = true after the retried off restored every surface, want false")
	}
}
