// Package reload reboots one Claude seat in its existing tmux pane.
//
// arguments.go: the /pfm:reload flags, their cache-spelling normalization and the worker's parse.
// owner_exit.go: the pane mutex, the exit mark and the yield to an owner's /exit.
// after_reboot.go: once the reborn chat is up, Herdr's claim on its session, its native --then turn and the "(before
// --new)" label; the --then message stored before /exit, which the reborn chat's first prompt claims when not typed.
// seat_recipe.go: a native seat's recipe rendered from the current config, for a reload and every restore, and the
// one list of what it keeps of the saved one. seat_tier.go: the model and effort the person switched to in the chat.
// ready.go: the native chat's idle-and-empty-composer wait, before /exit and before --then.
// space.go: a native --new reboot's new session keeps the space of the chat it leaves behind.
package reload

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/rezzminator/professor/pfm/internal/action"
	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/cmdparse"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/obs"
)

// Usage leads with the flags because a caller who guesses is guessing
// at a POSITION, and a positional slot that only accepts a bare integer is the
// one shape a model reading "reload the cache off" will fill with the words it
// was given. Every meaning now has a flag with a name on it.
//
// --sock is deliberately last and documented as the exception: with no --sock
// the command finds the CALLER'S OWN pane by itself, so asking for it is the
// unusual case, not the normal one.
//
// The typed /pfm:reload shows it when the chat reload front refuses its words,
// so the human reads exactly the flags this package's Run understands.
const Usage = "usage: pfm chat reload [--account N] [--model M] [--effort E] [--cache 1h|5m (or --1h, --5m, --cache on|off)] [--new [--hide]] [--force] [--then \"prompt\"] [--sock socket]\n" +
	"       with no --sock, the calling chat's own pane is detected automatically;\n" +
	"       --hide (with --new) hides the conversation left behind from the picker;\n" +
	"       --force reboots over running sub-agents and background shells, stopping them"

type Pane struct {
	ID          string
	Dead        bool
	CurrentPath string
	TTY         string
	PID         int
}

// Tmux is the tmux worker's pane: tmux's own server and pane-option verbs,
// and call's one Screen door for every key, type and read of the chat — the
// worker never picks a host's capture or send-keys for itself.
type Tmux interface {
	pfmcall.Screen
	ListPanes(context.Context, string) ([]Pane, error)
	SetRemain(context.Context, string, string, bool) error
	Respawn(context.Context, string, string, string, string) error
	KillPane(context.Context, string, string) error
	Display(context.Context, string, string, string) error
}

type Process interface {
	PIDs() ([]int, error)
	Cmdline(int) ([]string, error)
	Environ(int) (map[string]string, error)
	Stat(int) (gather.ProcStat, error)
}

type Request struct {
	Engine       pfmengine.ID
	SocketPath   string
	Pane         string
	New          bool
	Force        bool // --force: confirm an exit dialog listing work the reboot kills
	AccountGiven bool
	CacheGiven   bool
	LeftBehind   string
	SessionID    string
	Transcript   string
	CWD          string
	Account      int
	AccountIDs   []int
	CodexHome    string
	CodexBinary  string
	CodexYolo    bool
	Cache1H      bool
	Then         string
	// Name is the chat's pfm label, carried to Claude as --name: on --new the
	// custom title the reborn chat inherits (followName also types /rename and
	// relabels the session left behind). A same-pane Claude reboot sets none:
	// the session it resumes restores its own name (claudelaunch.Render gives
	// a resume no --name). "" carries nothing.
	Name string
	// Model and Effort pin the reborn seat's tier — the same pair
	// HeadlessRequest carries for a fresh launch (internal/action/headless.go).
	// "" means "inherit whatever the CLI/account would have chosen on its
	// own"; neither is validated here, only carried — claudeRun and codexRun
	// validate against the engine's own roster right before rendering it,
	// because only there is the engine known.
	Model  string
	Effort string
	// PromptChannel is already composed for the selected engine: a per-seat
	// system-prompt file path for Claude, or the complete developer
	// instructions value for Codex. Empty preserves an ordinary reload.
	PromptChannel  string
	Envs           map[string]string // the adopter settings' envs (workbench.Persona.Envs)
	ClaudeSettings map[string]any    // the adopter settings' claude.settings (workbench.Persona.ClaudeSettings)
	// Home and Machine are the Claude respawn's whole policy: the account's config dir, its autonomy
	// posture and its system-prompt choice all come from them through action.ClaudeSpawn. A reload used
	// to synthesize its own launch line here, and a rebooted chat silently lost the fleet's configured
	// system prompt because this constructor never knew about one.
	Home    string
	Machine pfmconfig.Config
	fresh   bool
	seatChoices
	// cwdNotice says why CWD fell back to the fleet home; the handoff prints it.
	cwdNotice string
}

type Options struct {
	Home        string
	SIDDir      string
	ClaudeRoots []string
	Delay       time.Duration
	Poll        time.Duration
	ExitTries   int
	// ExitGraceTries is how many more polls an /exit the chat already
	// accepted — the composer drawn without the typed /exit, no dialog asking —
	// may take to end before those polls count against ExitTries: a Claude
	// flushing its transcript and running its SessionEnd hooks is ending, and
	// giving up on it strands a pane that dies moments later unrespawned.
	ExitGraceTries int
	IdleTries      int
	ThenTries      int
	// Clock is the time seam every wait crosses; nil defaults to clock.Real.
	Clock clock.Clock
	// EngineSyncRunner runs the engine-sync child that builds a Codex
	// persona's mirror (applyReloadWorkbench); nil is the real process table.
	EngineSyncRunner deps.Runner
}

type Result struct {
	Account    int
	Cache1H    bool
	LeftBehind string
	// New reports whether the reborn seat started a brand-new session id
	// (--new was requested, or no transcript existed yet to resume).
	New bool
	// Ended: the chat ended before the reload's own /exit; nothing respawned.
	Ended bool
}

// target is the tmux pane this request reboots, as call's Screen door
// addresses it.
func (request Request) target() pfmcall.Target {
	return pfmcall.Target{SocketPath: request.SocketPath, Pane: request.Pane, Engine: string(request.Engine)}
}

func (o *Options) defaults() {
	if o.Delay < 0 {
		o.Delay = 0
	} else if o.Delay == 0 {
		o.Delay = 1500 * time.Millisecond
	}
	if o.Poll < 0 {
		o.Poll = 0
	} else if o.Poll == 0 {
		o.Poll = time.Second
	}
	if o.ExitTries == 0 {
		o.ExitTries = 20
	}
	if o.ExitGraceTries == 0 {
		o.ExitGraceTries = 60
	}
	if o.IdleTries == 0 {
		o.IdleTries = 120
	}
	if o.ThenTries == 0 {
		o.ThenTries = 900
	}
	if o.Clock == nil {
		o.Clock = clock.Real
	}
}

// Run performs the graceful in-place reboot. The caller has already resolved
// the target identity and account/cache birth values; this package owns every
// tmux mutation and the pane lock.
func Run(
	ctx context.Context,
	request Request,
	options Options,
	tmux Tmux,
	proc Process,
	stderr io.Writer,
) (result Result, err error) {
	// The state door: each phase below is one transition; a failure is attributed to its phase.
	trail := obs.NewTrail(ctx, "reload", "requested")
	defer func() { trail.End(err) }()
	options.defaults()
	entry := options.Clock.Now()
	if request, err = applyReloadWorkbench(request, options.EngineSyncRunner, stderr); err != nil {
		return Result{}, err
	}
	request, run, wasNew, err := prepareReload(request)
	if err != nil {
		return Result{}, err
	}
	if stderr == nil {
		stderr = io.Discard
	}
	lockPath := LockPath(options.SIDDir, filepath.Base(request.SocketPath), request.Pane)
	if err := os.MkdirAll(options.SIDDir, 0o700); err != nil {
		return Result{}, fmt.Errorf("create reload lock directory: %w", err)
	}
	lock, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return Result{}, fmt.Errorf("open reload lock: %w", err)
	}
	defer func() {
		if err := lock.Close(); err != nil {
			fmt.Fprintf(stderr, "pfm chat reload: close pane mutex: %v\n", err)
		}
	}()
	for attempt := 0; ; attempt++ {
		lockErr := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if lockErr == nil {
			break
		}
		if !errors.Is(lockErr, syscall.EWOULDBLOCK) {
			return Result{}, fmt.Errorf("lock reload pane: %w", lockErr)
		}
		if attempt+1 >= options.IdleTries {
			return Result{}, errors.New("another reload of this pane is already in flight")
		}
		if err := sleepPoll(ctx, options.Clock, options.Poll); err != nil {
			return Result{}, err
		}
	}
	if tmux == nil {
		return Result{}, errors.New("reload requires a tmux client")
	}
	trail.Reach("locked", "pane mutex held")
	updated, continuedRun, leftBehind, continuedNew, err := continueFromHandoff(
		lock, lockPath, request, entry, options.SIDDir, stderr,
	)
	if err != nil {
		return Result{}, err
	}
	request = updated
	if continuedRun != "" {
		run, wasNew = continuedRun, continuedNew
	}

	if options.Delay > 0 {
		if err := options.Clock.Sleep(ctx, options.Delay); err != nil {
			return Result{}, err
		}
	}
	clearRemain := false
	defer func() {
		if clearRemain {
			if err := tmux.SetRemain(context.Background(), request.SocketPath, request.Pane, false); err != nil {
				fmt.Fprintf(stderr, "pfm chat reload: clear remain-on-exit after failure: %v\n", err)
			}
		}
	}()
	// Before its own /exit the chat is still its owner's: one ended meanwhile is left ended.
	yield := func(stepErr error) (Result, error) {
		ended, probeErr := yieldToOwner(context.WithoutCancel(ctx), tmux, request)
		if !ended && probeErr == nil {
			return Result{}, stepErr
		}
		if !ended {
			return Result{}, errors.Join(stepErr, probeErr)
		}
		clearRemain = false
		trail.Reach("ended", "the chat ended before the reload's /exit: nothing respawned")
		return Result{Ended: true}, probeErr
	}
	if err := tmux.SetRemain(ctx, request.SocketPath, request.Pane, true); err != nil {
		return yield(fmt.Errorf("set pane remain-on-exit: %w", err))
	}
	clearRemain = true
	if _, err := tmux.LeaveCopyMode(ctx, request.target()); err != nil {
		return yield(err)
	}
	capture, err := waitCallerIdle(ctx, request, options, tmux, stderr)
	if err != nil {
		return yield(err)
	}
	trail.Reach("idle", "caller turn ended")
	pane := tmuxPane(request, tmux)
	if err := refuseSelector(ctx, pane, capture); err != nil {
		return Result{}, err
	}
	if err := stashDraft(ctx, pane, options.Clock, capture, stderr); err != nil {
		return yield(err)
	}
	if result, err := yield(nil); result.Ended || err != nil {
		return result, err
	}
	unmark, err := markExit(ExitMarkPath(options.SIDDir, filepath.Base(request.SocketPath), request.Pane))
	if err != nil {
		return Result{}, err
	}
	defer unmark(stderr)
	if entered, err := typeExit(ctx, pane, options.Clock, stderr); err != nil && !entered {
		return yield(err)
	} else if err != nil {
		// Enter may have gone out: from here the pane's end is the reload's own,
		// read by the exit wait below, never yielded to its owner.
		fmt.Fprintf(stderr, "pfm chat reload: %v; waiting for the chat to exit\n", err)
	}
	trail.Reach("exit-typed", "/exit submitted")

	dead := false
	empties := 0
	dialogSeen := false
	tries, grace := 0, 0
	for tries < options.ExitTries {
		panes, listErr := tmux.ListPanes(ctx, request.SocketPath)
		switch {
		case listErr != nil:
			return Result{}, fmt.Errorf("check pane exit state: %w", listErr)
		case len(panes) == 0:
			empties++
			dead = empties >= 3
		default:
			empties = 0
			for _, pane := range panes {
				dead = dead || pane.ID == request.Pane && pane.Dead
			}
		}
		if dead {
			break
		}
		capture, captureErr := tmux.CaptureScreen(ctx, request.target())
		inFlight := false
		switch {
		case captureErr != nil:
			fmt.Fprintf(stderr, "pfm chat reload: confirm /exit submission (try %d): %v\n", tries+1, captureErr)
		case pfmcall.ExitDialogOpen(capture):
			// /exit over background work opens Claude Code's confirmation,
			// "Exit and stop tasks" preselected; answerExitDialog refuses one
			// listing work the reboot would kill, unless --force.
			if err := answerExitDialog(ctx, pane, capture, request, &dialogSeen, stderr); err != nil {
				return Result{}, err
			}
			if err := tmux.SendKey(ctx, request.target(), "Enter"); err != nil {
				return Result{}, fmt.Errorf("confirm exit dialog: %w", err)
			}
		case composerShowsExit(capture):
			if err := tmux.SendKey(ctx, request.target(), "Enter"); err != nil {
				return Result{}, fmt.Errorf("retry /exit submission: %w", err)
			}
		case pfmcall.LastComposerLine(capture) != "":
			// The composer is drawn and no longer holds the typed /exit: the
			// /exit was taken and the chat is ending, not refusing. A pane
			// with no composer at all proves nothing and spends a try.
			inFlight = true
		}
		if inFlight && grace < options.ExitGraceTries {
			grace++
		} else {
			tries++
		}
		if err := sleepPoll(ctx, options.Clock, options.Poll); err != nil {
			return Result{}, err
		}
	}
	if !dead {
		return Result{}, exitIncomplete(ctx, pane, tries+grace)
	}
	trail.Reach("dead", "pane exited")
	recordReloadLaunch(ctx, request, stderr)
	promptWarning := warnPromptMissing(request, stderr)
	if err := respawnClaimedPane(ctx, tmux, request, run); err != nil {
		return Result{}, fmt.Errorf("respawn pane: %w", err)
	}
	unmark(stderr)
	if promptWarning != "" {
		announcePane(ctx, request, tmux, stderr, "pfm chat reload: "+promptWarning)
	}
	carrySchedules(ctx, leftBehind, request.SessionID, stderr)
	if err := writeHandoff(lock, handoffRecord{
		Engine: request.Engine, SessionID: request.SessionID, Account: request.Account,
		LeftBehind: leftBehind, Cache1H: request.Cache1H, CWD: request.CWD, WrittenAt: options.Clock.Now(),
	}); err != nil {
		fmt.Fprintf(stderr, "pfm chat reload: record reload handoff: %v\n", err)
	}
	if err := tmux.SetRemain(ctx, request.SocketPath, request.Pane, false); err != nil {
		return Result{}, fmt.Errorf("clear pane remain-on-exit: %w", err)
	}
	clearRemain = false
	trail.Reach("respawned", "pane respawned")
	if request.Then != "" {
		if request.Transcript != "" {
			if info, statErr := os.Stat(request.Transcript); statErr == nil {
				if options.ThenTries == 900 {
					options.ThenTries = min(900, 90+30*int(info.Size()/1048576))
				}
			}
		}
		if err := deliverThen(ctx, request, options, tmux, proc, stderr); err != nil {
			if failErr := failThen(ctx, request, options.SIDDir, tmux, err.Error()); failErr != nil {
				return Result{}, errors.Join(err, failErr)
			}
			return Result{}, paneToldError{err}
		}
		trail.Reach("then-delivered", "--then delivered")
	}
	if wasNew {
		followName(ctx, request, options, tmux, proc, stderr)
	}
	return Result{Account: request.Account, Cache1H: request.Cache1H, New: wasNew, LeftBehind: leftBehind}, nil
}

// waitCallerIdle holds the /exit until the pane's current turn has ended.
// The worker is spawned from INSIDE the chat's own turn — the Bash call that
// scheduled it — so the first thing it sees is that turn still rendering. A
// /exit typed into a running turn cuts the chat's last words off mid-render
// and kills whatever tool that turn still has in flight; the contract every
// caller was given is "one short line, then end the turn", and this is the
// worker keeping its half of it. Two quiet captures in a row are the idle
// proof; a chat still busy at the bound is left untouched and told so.
func waitCallerIdle(
	ctx context.Context,
	request Request,
	options Options,
	tmux Tmux,
	stderr io.Writer,
) (string, error) {
	stable := 0
	announced := false
	sawComposer := false
	for attempt := 0; attempt < options.IdleTries; attempt++ {
		capture, err := tmux.CaptureScreen(ctx, request.target())
		if err != nil {
			return "", fmt.Errorf("capture pane before /exit: %w", err)
		}
		showsComposer := composerDrawn(capture)
		sawComposer = sawComposer || showsComposer
		switch {
		case pfmcall.IsFooterBusy(request.Engine, capture):
			stable = 0
			if !announced {
				announced = true
				fmt.Fprintln(stderr, "pfm chat reload: the chat's turn is still running — holding /exit until it ends")
				announcePane(
					ctx,
					request,
					tmux,
					stderr,
					"pfm chat reload: waiting for this turn to end, then rebooting this chat",
				)
			}
		case !showsComposer:
			// A pane with no input box on it is not an idle chat — it is a
			// chat whose TUI has not drawn one yet, and it cannot be typed
			// into at all. The pane is still in cooked mode, so /exit sent now
			// is echoed by the line discipline and then DISCARDED by the
			// raw-mode switch the TUI makes as it starts: the chat never reads
			// a byte, nothing in the composer ever says /exit, and every exit
			// try is spent on a chat nobody asked to quit.
			stable = 0
		default:
			stable++
			if stable >= 2 {
				if announced {
					announcePane(ctx, request, tmux, stderr, "pfm chat reload: rebooting now")
				}
				return capture, nil
			}
		}
		if err := sleepPoll(ctx, options.Clock, options.Poll); err != nil {
			return "", err
		}
	}
	if !sawComposer {
		return "", fmt.Errorf(
			"the pane never showed a chat input box in %d polls — /exit was not typed, nothing changed",
			options.IdleTries,
		)
	}
	return "", fmt.Errorf("chat still busy after %d polls — /exit was not typed, nothing changed", options.IdleTries)
}

// announcePane puts a Display message on the caller's own pane; a failure
// here is logged, never fatal — the pane is a courtesy, not the contract.
func announcePane(ctx context.Context, request Request, tmux Tmux, stderr io.Writer, message string) {
	if err := tmux.Display(ctx, request.SocketPath, request.Pane, message); err != nil {
		fmt.Fprintf(stderr, "pfm chat reload: display %q: %v\n", message, err)
	}
}

func sleepPoll(ctx context.Context, clk clock.Clock, poll time.Duration) error {
	return clk.Sleep(ctx, poll)
}

func rosterContains(accounts []int, wanted int) bool {
	for _, account := range accounts {
		if account == wanted {
			return true
		}
	}
	return false
}

// claudeBinary is the executable word the reborn Claude pane must show — the
// same account-aware resolution the spawn door uses, so the liveness proof and
// the respawn line can never disagree about which binary was launched.
func (request Request) claudeBinary() string {
	if binary := request.Machine.EffectiveClaude(request.Account).Binary; binary != "" {
		return binary
	}
	return pfmengine.MustLookup(pfmengine.Claude).Binary
}

func engineRun(request Request) (string, error) {
	switch request.Engine {
	case pfmengine.Claude:
		return claudeRun(request)
	case pfmengine.Codex:
		return codexRun(request)
	default:
		return "", nil
	}
}

func codexRun(request Request) (string, error) {
	effort, err := action.CodexEffort(request.Effort)
	if err != nil {
		return "", fmt.Errorf("resolve codex respawn effort: %w", err)
	}
	parts := []string{"env"}
	for _, name := range claudelaunch.HygieneFor(request.Machine, 0) {
		parts = append(parts, "-u", name)
	}
	for _, assignment := range claudelaunch.WithEnvs(request.Envs, codexOwnEnv(request)) {
		name, value, _ := strings.Cut(assignment, "=")
		parts = append(parts, name+"="+cmdparse.Quote(value))
	}
	binary := request.CodexBinary
	if binary == "" {
		binary = pfmengine.MustLookup(pfmengine.Codex).Binary
	}
	if binary != pfmengine.MustLookup(pfmengine.Codex).Binary {
		binary = cmdparse.Quote(binary)
	}
	// The respawned chat runs in-process, so its hooks reach its pane.
	parts = append(parts, binary, pfmengine.CodexNoDaemon)
	if request.CodexYolo {
		parts = append(parts, "--dangerously-bypass-approvals-and-sandbox")
	} else {
		parts = append(parts, "--sandbox", "workspace-write")
	}
	words, err := action.CodexArgs(request.Model, request.Home, effort,
		action.CodexInstructions(request.PromptChannel), action.CodexResume, request.SessionID)
	if err != nil {
		return "", fmt.Errorf("resolve codex respawn arguments: %w", err)
	}
	for _, word := range words {
		if word != "-c" && word != "--model" && word != "resume" {
			word = cmdparse.Quote(word)
		}
		parts = append(parts, word)
	}
	return strings.Join(parts, " "), nil
}

func deliverThen(
	ctx context.Context,
	request Request,
	options Options,
	tmux Tmux,
	proc Process,
	stderr io.Writer,
) error {
	// Idempotent: a direct-call test never routes through Run's defaults().
	options.defaults()
	for i := 0; i < options.ThenTries; i++ {
		capture, err := tmux.CaptureScreen(ctx, request.target())
		if err != nil {
			fmt.Fprintf(stderr, "pfm chat reload --then: capture input box (try %d): %v\n", i+1, err)
		} else if pfmengine.ClaudeTrustDialog(capture) {
			return trustDialogError(request.Pane)
		} else {
			trustPrompt := false
			for _, needle := range []string{"Trust this directory?", "trust these settings"} {
				if strings.Contains(capture, needle) {
					if err := tmux.SendKey(ctx, request.target(), "Enter"); err != nil {
						return fmt.Errorf("reload --then: accept trust prompt: %w", err)
					}
					trustPrompt = true
				}
			}
			if trustPrompt {
				continue
			}
			if composerDrawn(capture) {
				goto ready
			}
		}
		if err := options.Clock.Sleep(ctx, time.Second); err != nil {
			return err
		}
	}
	return fmt.Errorf("reload --then: input box never appeared")
ready:
	// A respawn returns before the child necessarily reaches Claude. Prove the
	// process only after the input box appears; checking immediately after
	// respawn races normal startup and drops an otherwise deliverable baton.
	panePID, err := currentPanePID(ctx, request.SocketPath, request.Pane, tmux)
	if err != nil {
		return fmt.Errorf("reload --then: refresh reborn pane process: %w", err)
	}
	live, err := engineLive(proc, panePID, request.Engine, request.claudeBinary(), request.CodexBinary)
	if err != nil {
		return fmt.Errorf("reload --then: prove live Claude: %w", err)
	}
	if !live {
		return fmt.Errorf("reload --then: no live %s on the pane", engineLabel(request.Engine))
	}
	// Prove the reborn composer empty immediately before either engine's
	// send. A resumed draft must never become part of the wake prompt.
	baseline, err := tmux.CaptureScreen(ctx, request.target())
	if err != nil {
		return fmt.Errorf("reload --then: read composer before delivery: %w", err)
	}
	if !composerDrawn(baseline) || selectorOpen(baseline) || pfmengine.ClaudeTrustDialog(baseline) ||
		pfmcall.IsFooterBusy(request.Engine, baseline) {
		return errors.New("reload --then: composer changed before delivery; nothing was typed")
	}
	empty, draft, err := reloadComposerEmpty(baseline, tmuxPane(request, tmux).styled(ctx))
	if err != nil {
		return fmt.Errorf("reload --then: %w", err)
	}
	if !empty {
		return fmt.Errorf("reload --then: %w", composerDraftError(draft))
	}
	if request.Engine == pfmengine.Codex {
		return deliverCodexThen(ctx, request, options, tmux, stderr)
	}
	if err := tmux.SendLiteral(ctx, request.target(), request.Then); err != nil {
		return fmt.Errorf("reload --then: type prompt: %w", err)
	}
	flat := strings.Join(strings.Fields(request.Then), " ")
	needle := flat
	if len(needle) > 40 {
		needle = needle[len(needle)-40:]
	}
	typed := false
	for i := 0; i < 40; i++ {
		capture, err := tmux.CaptureScreen(ctx, request.target())
		if err != nil {
			fmt.Fprintf(stderr, "pfm chat reload --then: confirm typed text (try %d): %v\n", i+1, err)
			continue
		}
		// A resumed session (--resume / resume <id>, reload.go:339-340,
		// :380-381) renders its prior transcript in scrollback, and any
		// message the human pasted earlier in that conversation re-renders
		// as its own "[Pasted text #N +M lines]" placeholder there. Only the
		// ACTIVE composer line — not the whole pane — can prove THIS send;
		// scanning the full capture would let a stale placeholder from a
		// past turn stand in for text that never landed.
		composer := composerText(capture)
		hasTail := strings.Contains(squashSpace(composer), squashSpace(needle))
		hasPlaceholder := pfmcall.HasPastePlaceholder(composer)
		// capture != baseline is a weak, supporting signal only: both TUIs
		// animate every frame (spinners, token counters, clocks), so the
		// pane differs from any baseline within a beat regardless of
		// whether our text landed. The composer-scoped needle/placeholder
		// check above carries the real proof; this only guards against a
		// placeholder that was already sitting in the composer (not
		// scrollback) before we typed.
		changed := capture != baseline
		if changed && (hasTail || hasPlaceholder) {
			typed = true
			break
		}
		if err := options.Clock.Sleep(ctx, 200*time.Millisecond); err != nil {
			return err
		}
	}
	if !typed {
		return errors.New(
			"reload --then: typed text never rendered in the composer — looked for the prompt's tail text or a new paste placeholder there, but neither appeared — refusing blind Enter",
		)
	}
	// The submit proof reuses the SAME tail needle the typed proof just saw
	// present. Evidence seen present and then seen absent is a real transition;
	// the head of the prompt, which this used to look for, was never verified
	// present at all — and in a draft long enough to scroll inside the box, the
	// head has scrolled out of view before the first Enter, so its absence
	// would report a submission that never happened. The tail stays visible:
	// the cursor sits at the end of what was just typed.
	for i := 0; i < 12; i++ {
		if err := tmux.SendKey(ctx, request.target(), "Enter"); err != nil {
			return fmt.Errorf("reload --then: submit prompt: %w", err)
		}
		if err := options.Clock.Sleep(ctx, 150*time.Millisecond); err != nil {
			return err
		}
		if err := tmux.SendKey(ctx, request.target(), "Enter"); err != nil {
			return fmt.Errorf("reload --then: confirm prompt submit: %w", err)
		}
		if err := options.Clock.Sleep(ctx, 400*time.Millisecond); err != nil {
			return err
		}
		capture, err := tmux.CaptureScreen(ctx, request.target())
		if err != nil {
			return fmt.Errorf("reload --then: verify prompt submit: %w", err)
		}
		// Submitted text remains in pane scrollback. Only the active composer
		// decides whether Enter cleared it; scanning the whole capture would
		// report every successful submission as still pending.
		composer := composerText(capture)
		if !strings.Contains(squashSpace(composer), squashSpace(needle)) {
			fmt.Fprintln(stderr, "then: follow-up delivered and submitted")
			return nil
		}
	}
	if err := tmux.Display(
		ctx,
		request.SocketPath,
		request.Pane,
		"reload --then typed but submit unconfirmed — press Enter",
	); err != nil {
		return fmt.Errorf("reload --then: display unconfirmed submit: %w", err)
	}
	// Neither "submitted" nor "never typed" is true here: the prompt was
	// typed and Enter was sent 12 times, but the composer never cleared, so
	// delivery is unproven either way. Returning an error (not nil) routes
	// this through Run's failThen, which writes request.Then to
	// <sidDir>/<socket-basename>.then-failed so the operator can recover it
	// instead of it vanishing silently.
	return fmt.Errorf(
		"reload --then: prompt was typed into %q and Enter was sent 12 times, but the composer never cleared — submission is unproven; the prompt is being saved to %s.then-failed so it is not lost",
		request.Pane,
		filepath.Base(request.SocketPath),
	)
}

func currentPanePID(ctx context.Context, socket, wanted string, tmux Tmux) (int, error) {
	panes, err := tmux.ListPanes(ctx, socket)
	if err != nil {
		return 0, err
	}
	for _, pane := range panes {
		if pane.ID != wanted {
			continue
		}
		if pane.Dead {
			return 0, errors.New("reborn pane is dead")
		}
		if pane.PID <= 0 {
			return 0, errors.New("reborn pane process id is unavailable")
		}
		return pane.PID, nil
	}
	return 0, errors.New("reborn pane disappeared")
}

func engineLabel(id pfmengine.ID) string {
	if id == "" {
		return "unknown-engine"
	}
	return pfmengine.MustLookup(id).Short
}

func failThen(ctx context.Context, request Request, sidDir string, tmux Tmux, reason string) error {
	var failures []error
	if request.Then != "" && request.SocketPath != "" {
		path := filepath.Join(sidDir, filepath.Base(request.SocketPath)+".then-failed")
		if err := os.WriteFile(path, []byte(request.Then+"\n"), 0o600); err != nil {
			failures = append(failures, fmt.Errorf("write reload --then sentinel %q: %w", path, err))
		}
		if err := tmux.Display(
			ctx,
			request.SocketPath,
			request.Pane,
			"reload --then NOT delivered ("+reason+") — prompt saved",
		); err != nil {
			failures = append(failures, fmt.Errorf("display reload --then failure: %w", err))
		}
	}
	return errors.Join(failures...)
}

func SessionFromCrumb(sidDir, socket, pane string) (string, string, error) {
	for _, name := range []string{socket + "." + pane, socket} {
		id, transcript, found, err := readSessionCrumb(filepath.Join(sidDir, name))
		if err != nil {
			return "", "", err
		}
		if !found {
			continue
		}
		return id, transcript, nil
	}
	return "", "", nil
}

// ErrInvalidPaneCrumb reports a socket/pane pair that cannot name one exact
// pane breadcrumb under gather's strict filename grammar.
var ErrInvalidPaneCrumb = errors.New("invalid pane breadcrumb name")

// SessionFromPaneCrumb reads only the exact pane binding. It deliberately has
// no socket-level fallback: split callers must prove which pane owns an ID.
func SessionFromPaneCrumb(sidDir, socket, pane string) (string, string, error) {
	if !filepath.IsAbs(sidDir) {
		return "", "", fmt.Errorf("reload breadcrumb directory %q is not absolute", sidDir)
	}
	name := socket + "." + pane
	parsedSocket, parsedPane, ok := gather.ParseCrumbName(name)
	if pane == "" || !ok || parsedSocket != socket || parsedPane != pane {
		return "", "", fmt.Errorf("%w: socket %q pane %q", ErrInvalidPaneCrumb, socket, pane)
	}
	id, transcript, _, err := readSessionCrumb(filepath.Join(sidDir, name))
	return id, transcript, err
}

func readSessionCrumb(path string) (id, transcript string, found bool, err error) {
	content, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", "", false, nil
		}
		return "", "", false, fmt.Errorf("read reload breadcrumb %q: %w", path, err)
	}
	transcript = strings.TrimSpace(string(content))
	if transcript == "" {
		return "", "", false, nil
	}
	id = strings.TrimSuffix(filepath.Base(transcript), filepath.Ext(transcript))
	return id, transcript, true, nil
}

// recordReloadLaunch writes the launch record of a reloaded Claude session, so
// the picker row and every later resume read the account and cache it runs on.
func recordReloadLaunch(ctx context.Context, request Request, stderr io.Writer) {
	if request.Engine != pfmengine.Claude || request.SessionID == "" {
		return
	}
	values, err := pfmconfig.ResolvePaths()
	if err == nil {
		err = fleetdb.RecordLaunch(ctx, values, fleetdb.Launch{
			SessionID: request.SessionID, Engine: pfmengine.Claude,
			Account: request.Account, Cache1H: request.Cache1H,
		}, clock.Real.Now().Unix())
	}
	if err != nil {
		fmt.Fprintf(stderr, "pfm: record launch %s: %v\n", request.SessionID, err)
	}
}
