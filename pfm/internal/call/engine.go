package call

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/naming"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/resolve"
)

// SenderSessionEnv, SenderLabelEnv, and SenderIDEnv are how a chat states its
// own identity to a process that cannot derive one — any dispatcher a chat
// detaches from itself.
const (
	SenderSessionEnv = "CHAT_SENDER_SESSION"
	SenderLabelEnv   = "CHAT_SENDER_LABEL"
	SenderIDEnv      = "CHAT_SENDER_SID"
)

// Engine reads and presses keys in a pane, and says who this process sends as.
type Engine struct {
	names         SenderNamer
	tmux          Tmux
	whoami        SelfIdentifier
	accountEmojis []string
	warningWriter io.Writer
	// env is Dependencies.Env, defaulting to paths.OSEnv{}.
	env paths.Env
}

// New constructs a jailed-path-aware call engine.
func New(dependencies Dependencies) (*Engine, error) {
	if dependencies.Tmux == nil {
		dependencies.Tmux = TmuxCaller{}
	}
	if dependencies.WarningWriter == nil {
		dependencies.WarningWriter = os.Stderr
	}
	if dependencies.Env == nil {
		dependencies.Env = paths.OSEnv{}
	}
	if dependencies.Identifier == nil {
		environment := resolve.CallerEnvironmentFrom(dependencies.Env)
		identifier, err := resolve.NewWhoami(
			resolve.WhoamiDependencies{Environment: &environment, CodexSeats: dependencies.CodexSeats},
		)
		if err != nil {
			return nil, err
		}
		dependencies.Identifier = identifier
	}
	return &Engine{
		names:         dependencies.Names,
		tmux:          dependencies.Tmux,
		whoami:        dependencies.Identifier,
		accountEmojis: append([]string(nil), dependencies.AccountEmojis...),
		warningWriter: dependencies.WarningWriter,
		env:           dependencies.Env,
	}, nil
}

// warnf reports a non-fatal failure on the configured writer, stderr when
// none was configured — a nil writer must never turn a warning into a panic.
func (engine *Engine) warnf(format string, args ...any) {
	writer := engine.warningWriter
	if writer == nil {
		writer = os.Stderr
	}
	fmt.Fprintf(writer, format, args...)
}

func (engine *Engine) capturePane(ctx context.Context, target Target) (string, error) {
	if target.Backend == backendHerdr {
		capture, _, err := herdrCapture(ctx, target, 0)
		return capture, err
	}
	if !supportedBackend(target.Backend) {
		return "", fmt.Errorf("capture: unsupported seat backend %q", target.Backend)
	}
	return engine.tmux.Capture(
		ctx,
		target.SocketPath,
		target.Pane,
		false,
	)
}

// sender resolves each delivery once: a stated sender bypasses Identify, and a failed identity is retried.
func (engine *Engine) sender(ctx context.Context) Sender {
	if stated, ok := statedSender(engine.env); ok {
		return stated
	}
	sender, identity, live := engine.detectSender(ctx)
	if live {
		sender.Label = engine.senderLabel(ctx, identity)
	}
	return sender
}

// StatedSession is the session a spawning chat stated for this process, "" for none.
func StatedSession(env paths.Env) string {
	stated, _ := statedSender(env)
	return stated.Session
}

// StatedLabel is the name a spawning chat stated for this process, "" for none.
func StatedLabel(env paths.Env) string {
	stated, _ := statedSender(env)
	return stated.Label
}

// statedSender reads the identity a spawning chat handed this process. It is
// read from our OWN environment only — never from a message or a caller flag,
// so a chat can state who IT is and never who somebody else is.
func statedSender(env paths.Env) (Sender, bool) {
	stated := Sender{
		Session: env.Get(SenderSessionEnv),
		Label:   env.Get(SenderLabelEnv),
		UUID:    env.Get(SenderIDEnv),
	}
	if stated.Session == "" && stated.Label == "" && stated.UUID == "" {
		return Sender{}, false
	}
	return stated, true
}

// detectSender derives this chat's own identity the way chat.sh does — from
// its own process, never from a caller flag. The tmux handle comes from
// $TMUX, or from ANCESTRY RECOVERY when the engine spawned our shell without
// passing tmux context through (the codex path), which is what left every
// codex-origin message unsigned (chat.sh:65-96).
//
// The label is NOT derived here. What comes back is the identity the label
// is read from, and whether it is live at all: a sender with no seat has no
// label to read and signs by its session id alone.
func (engine *Engine) detectSender(ctx context.Context) (Sender, resolve.Identity, bool) {
	identity, err := engine.whoami.Identify(ctx)
	if err != nil {
		engine.warnf("pfm: identify message sender: %v\n", err)
		return Sender{}, resolve.Identity{}, false
	}
	if identity.Session == "" {
		engine.warnf("pfm: identify message sender: resolved caller has no session\n")
		return Sender{}, resolve.Identity{}, false
	}
	return Sender{Session: identity.Session, UUID: identity.ID}, identity, true
}

// senderLabel answers what this chat is CALLED, in the order a peer's reply
// resolves it: the fleet roster first — the exact-name rung of
// ResolveRosterName, asked through the same NameResolver the target went
// through — then this chat's own 🔖 statusline, then chat.sh's codex fallback
// (chat.sh:104-121): a codex chat has no 🔖 statusline, so its label is the
// tmux window name — the human thread name set by pfm — returned BARE, since
// the recipient must be able to reply by exactly the label the operator gave
// the chat. A roster that fails to answer is reported, then read around: a
// screen is a weaker witness than the registry, but it is not none.
func (engine *Engine) senderLabel(
	ctx context.Context,
	identity resolve.Identity,
) string {
	nameless := false
	if engine.names != nil {
		name, found, err := engine.names.SenderName(ctx, identity)
		if err != nil {
			engine.warnf("pfm: sender label: %v\n", err)
		} else if name != "" {
			return name
		} else {
			nameless = found
		}
	}
	target := identity.Session
	if identity.Pane != "" {
		target = identity.Pane
	}
	capture, err := engine.capturePane(ctx, Target{
		Backend: identity.Backend, SocketPath: identity.SocketPath, Pane: target,
	})
	if err == nil {
		if label := naming.BookmarkLabelFor(capture, engine.accountEmojis); label != "" {
			return label
		}
	}
	// A nameless Codex chat's window wears its first prompt, clipped: no address.
	if nameless || identity.Engine != string(pfmengine.Codex) || identity.Backend == backendHerdr {
		return ""
	}
	window, err := engine.tmux.WindowName(ctx, identity.SocketPath, target)
	if label := strings.TrimSpace(window); err == nil && !naming.StandIn(label) {
		return label
	}
	return ""
}

func refused(code int, message string) Result {
	return Result{Status: "refused", Code: code, Message: message}
}

// captureLabel reads this chat's own 🔖 label through naming, the one package
// that owns that scrape (K3).
func captureLabel(capture string) string {
	return naming.BookmarkLabel(capture)
}
