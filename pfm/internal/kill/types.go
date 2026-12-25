package kill

import (
	"context"
	"io"
	"time"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/resolve"
	"github.com/rezzminator/professor/pfm/internal/store"
)

// Target is one kill identity and its optional live tmux address.
type Target struct {
	Engine     pfmengine.ID
	ID         string
	DataPath   string
	SocketPath string
	SocketName string
	PaneID     string
}

// AddressOnly reports whether target names WHERE a chat is, never WHICH chat:
// it carries no session id, or its id is the very socket name it lives on. No
// tombstone may be written for it — the key means nothing once the seat's
// session is pinned down, the composer refuses to apply it, and nobody can
// unkill it. It subsumes engine.SocketKeyedID's OpenCode case.
func AddressOnly(target Target) bool {
	return target.ID == "" || (target.SocketName != "" && target.ID == target.SocketName)
}

// Request describes a public kill invocation.
type Request struct {
	Identifier resolve.SelfIdentifier
	ID         string
	Self       bool
	// Engine names the chat engine when the caller already knows it because it
	// is looking at the row — the picker. It vouches for a chat the index has
	// not caught up with, which is every freshly spawned agent: their
	// transcripts reach the store only after Claude flushes the file. Left
	// empty, an unknown id is still an error, so a mistyped `pfm kill`
	// argument cannot quietly record a kill for nothing.
	Engine pfmengine.ID
	// RolloutPath names the Codex rollout file the caller's own row carries,
	// when known. It lets an unindexed lineage member resolve to its root
	// through the file's own session_meta header (resolveUnindexedCodexParent)
	// instead of hiding under the member's own id — the id the picker's
	// composed row, keyed on the root, never carries. Ignored for Claude ids
	// and whenever the caller does not have a path to offer.
	RolloutPath string
	// SocketName and PaneID carry a live address already resolved by the fleet
	// composer. Codex tool shells have no ambient TMUX, so this is the only way
	// their `kill self --exit` call can name the pane it owns. SocketName stays
	// the immutable tmux socket name; the manager derives its path inside the
	// configured tmux directory and accepts no caller-supplied path.
	SocketName string
	PaneID     string
	Exit       bool
}

// ExitArgs are serialized onto the internal kill-exit argv.
type ExitArgs struct {
	Engine     pfmengine.ID
	ID         string
	DataPath   string
	SocketPath string
	SocketName string
	PaneID     string
}

// TmuxClient abstracts all tmux mutation behind a jailed implementation.
type TmuxClient interface {
	// PaneExists distinguishes "could not ask" from "gone": a transient tmux
	// failure returns a non-nil error and an unspecified bool, never a bare
	// false a caller could mistake for a confirmed exit.
	PaneExists(ctx context.Context, socketPath, paneID string) (bool, error)
	// PaneProcess is the pid whose exit closes the pane, 0 when it has none: when
	// to ask PaneExists again, never an answer to it.
	PaneProcess(ctx context.Context, socketPath, paneID string) (int, error)
	KillPane(ctx context.Context, socketPath, paneID string) error
	KillServer(ctx context.Context, socketPath string) error
	// KillServerIfSolePane checks exclusivity and kills in one server-side operation.
	KillServerIfSolePane(ctx context.Context, socketPath, paneID string) error
	ClientTTYs(ctx context.Context, socketPath string) ([]string, error)
	PanesByTTY(ctx context.Context, socketPath string) (map[string]string, error)
}

// ExitSpawner starts the detached internal finisher. Prepare runs before Kill
// writes anything and readies what can fail without a side effect (the
// finisher's log), so its failure leaves nothing changed; Spawn launches.
type ExitSpawner interface {
	Prepare(args ExitArgs) error
	Spawn(ctx context.Context, args ExitArgs) error
}

// Refresher updates indexed prompt counts after the engine flushes its file.
type Refresher interface {
	Refresh(ctx context.Context) error
}

// Dependencies replaces process/tmux/time boundaries in tests.
type Dependencies struct {
	// ResolveTarget enriches a proven tmux caller from current fleet rows.
	ResolveTarget func(context.Context, resolve.Identity) (Target, error)
	Identifier    resolve.SelfIdentifier
	Paths         paths.Values
	ClaudeRoots   []string
	CodexHomes    []string
	ConfigPath    string
	ProcFS        gather.ProcFS
	Tmux          TmuxClient
	// Screen is the one pane door (call.Engine) the finisher reads the footer
	// and composer through, types the exit command into and answers the exit
	// confirmation with, on whichever host the target lives; nil is the real one.
	Screen  pfmcall.Screen
	Spawner ExitSpawner
	// Runner is the deps.Runner the default CommandSpawner launches the
	// finisher through; nil is obs.Runner(deps.RealRunner{}).
	Runner       deps.Runner
	Now          func() time.Time
	Executable   string
	Delay        time.Duration
	PollEvery    time.Duration
	PollAttempts int
	// IdleAttempts bounds the finisher's wait, PollEvery apart, for the
	// chat's running turn to end before it types the exit command.
	IdleAttempts int
	// Log takes visible degraded-seat lookup warnings and the finisher's one
	// line per run that typed no exit command, naming why; nil is the process's
	// stderr, which CommandSpawner points
	// at the chat's kill-exit log.
	Log       io.Writer
	Refresher Refresher
	// ConfirmEvery and ConfirmAttempts bound Manager.ConfirmExit's own
	// caller-side wait — short, because unlike the finisher's detached grace
	// window this one blocks the interactive/MCP kill call.
	ConfirmEvery    time.Duration
	ConfirmAttempts int
	// Clock waits the finisher's delay and polls and ConfirmExit's polls; nil
	// is clock.Real, read at each wait.
	Clock clock.Clock
}

// Manager performs public kill operations.
type Manager struct {
	resolveTarget   func(context.Context, resolve.Identity) (Target, error)
	identifier      resolve.SelfIdentifier
	log             io.Writer
	database        *store.Store
	proc            gather.ProcFS
	tmux            TmuxClient
	spawner         ExitSpawner
	now             func() time.Time
	paths           resolvedPaths
	confirmEvery    time.Duration
	confirmAttempts int
	clock           clock.Clock // nil is clock.Real, read at each wait
}

// Finisher performs the detached graceful-exit phase.
type Finisher struct {
	database *store.Store
	tmux     TmuxClient
	screen   pfmcall.Screen
	// address is one run's pane for the screen door, set on the run's copy
	// once targetClient has picked the host; input asks for the stricter
	// proof keys and text need.
	address      func(ctx context.Context, input bool) (pfmcall.Target, error)
	refresher    Refresher
	now          func() time.Time
	delay        time.Duration
	pollEvery    time.Duration
	pollAttempts int
	idleAttempts int
	clock        clock.Clock // nil is clock.Real, read at each wait
	proc         gather.ProcFS
	log          io.Writer
	paths        resolvedPaths
}

type resolvedPaths struct {
	home       string
	sidDir     string
	codexHomes []string
	tmuxDir    string
}
