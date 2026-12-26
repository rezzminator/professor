package call

import (
	"context"
	"io"

	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/resolve"
)

const (
	// CodeAmbiguous means more than one live target matched. It stays distinct
	// from CodeUnknown so callers never report "not found" while listing the
	// conflicting candidates in the same receipt.
	CodeAmbiguous = resolve.CodeAmbiguous
	// CodeDead means the target resolved to a live pane that disappeared or
	// became unreadable before delivery could complete.
	CodeDead = 3
	// CodeUnknown means no live target matched the requested namespace.
	CodeUnknown = resolve.CodeUnknown
	// CodeUndelivered means the target exists but the guarded transaction did
	// not put a turn into its model input.
	CodeUndelivered = resolve.CodeUndelivered
	CodeHostRefused = 10 // pfm refused to host or attach a chat where its caller is: in Herdr, or unproven

)

// Target is one resolved tmux destination.
type Target struct {
	Backend        string `json:"backend,omitempty"`
	SeatID         string `json:"seat_id,omitempty"`
	HerdrWorkspace string `json:"herdr_workspace,omitempty"`
	SocketPath     string `json:"socket_path"`
	Pane           string `json:"pane"`
	Engine         string `json:"engine"`
	Name           string `json:"name,omitempty"`
	ID             string `json:"id,omitempty"`
	Session        string `json:"session,omitempty"`
}

// Request describes one live call.
type Request struct {
	Target   string
	Message  string
	ForceNow bool
	// Then carries follow-up messages, delivered in order once the primary's turn settles.
	Then []string
}

// Result is a non-ambiguous delivery verdict.
type Result struct {
	Status   string `json:"status"`
	Code     int    `json:"code"`
	Message  string `json:"message"`
	Unsigned bool   `json:"unsigned,omitempty"`
}

// Sender is appended to every non-command plain-text delivery.
type Sender struct {
	Session string
	Label   string
	UUID    string
	// Machine is the sender's machine self name when the message came from another machine's chat
	// (empty: this machine). Link is this machine's link name for it, empty when no link leads back.
	Machine string
	Link    string
}

// SenderNamer is the roster read backwards: what the fleet calls the chat at
// a live seat. A NameResolver that also implements it is asked before the
// sender's own screen is scraped, so the reply hint a delivery carries is the
// exact name ResolveName matches first. found=false is an answer (the seat is
// not in the roster, or its rows disagree); an error is a failure to look.
type SenderNamer interface {
	SenderName(context.Context, resolve.Identity) (name string, found bool, err error)
}

// SelfIdentifier answers who the SENDER is — chat.sh's self_tmux, including
// its ancestry recovery — so an call from a codex-origin shell still signs.
type SelfIdentifier interface {
	Identify(ctx context.Context) (resolve.Identity, error)
}

// Tmux supplies every pane operation the engine performs.
type Tmux interface {
	Capture(
		ctx context.Context,
		socketPath, target string,
		styled bool,
	) (string, error)
	SendLiteral(ctx context.Context, socketPath, target, text string) error
	SendKey(ctx context.Context, socketPath, target, key string) error
	// WindowName backs chat.sh's codex label fallback: a codex chat has no 🔖
	// statusline, so its human thread name is the tmux window name.
	WindowName(ctx context.Context, socketPath, target string) (string, error)
}

// Dependencies are injectable for jailed and adversarial tests.
type Dependencies struct {
	Names         SenderNamer
	Tmux          Tmux
	Identifier    SelfIdentifier
	AccountEmojis []string
	// CodexSeats supplies Identify's last Codex-thread rung.
	CodexSeats func(context.Context) ([]resolve.CodexSeat, error)
	// WarningWriter receives non-fatal sender-identity failures. Nil uses stderr.
	WarningWriter io.Writer
	// Env is the process-environment seam every host-environment read in this
	// package crosses instead — nil defaults to paths.OSEnv{}, so a caller
	// outside the test suite reads the real environment exactly as it always
	// has, and a test can call paths.MapEnv (or hostfixture's Base.Env) to
	// jail every read.
	Env paths.Env
}
