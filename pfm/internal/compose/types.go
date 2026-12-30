package compose

import (
	"context"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/store"
	"github.com/rezzminator/professor/pfm/internal/workbench"
)

// View selects the default, all, or killed-only row set.
type View uint8

const (
	DefaultView View = iota
	AllView
	KilledView
)

// AccountRoot associates one Codex rollout root with its fleet account.
type AccountRoot struct {
	Account int
	Path    string
}

// ClaudeSeat names a configured live process seat without using transcript paths.
type ClaudeSeat struct {
	Account   int
	ConfigDir string
}

// Options controls pure presentation choices.
type Options struct {
	View                View
	CurrentDir          string
	CurrentSocket       string
	PrimaryAccount      int
	CodexAccountIDs     []int
	PrimaryCodexAccount int
	OpenCodeAccountIDs  []int
	PrimaryOpenCode     int
	OMPAccountIDs       []int
	PrimaryOMP          int
	NowNS               int64
}

// Input is the complete immutable input to one composition pass.
type Input struct {
	Workbenches      []workbench.Bench
	WorkbenchErrors  []workbench.WalkError
	Snapshot         gather.Snapshot
	HerdrSeats       []gather.HerdrSeat
	Transcripts      []store.Transcript
	Rollouts         []store.Rollout
	Conversations    *store.CodexConversations // ResolveCodexLineages' answer for Rollouts, or nil
	OpenCodeSessions []store.OpenCodeSession
	OMPSessions      []store.OMPSession
	CxNames          map[string]string
	Killed           []store.Killed
	// CachedCounts is set when Transcripts and Rollouts are
	// store.DefaultCandidates' default-view candidates: the killed and
	// suppressed totals of every Claude and Codex chat no live row claims,
	// added in place of counting the resume candidates given.
	CachedCounts *store.CachedCounts
	// Spaces is each chat's recorded space (fleetdb chat_space) by chat id.
	Spaces      map[string]string
	ClaudeSeats []ClaudeSeat
	CodexHomes  []AccountRoot
	Launches    *fleetdb.Launches
	LaunchError error
	Context     context.Context
	Options     Options
}

// Row is one live, resumable, agent, or new-chat choice.
type Row struct {
	Backend        string
	SeatID         string
	HerdrWorkspace string
	// LostNote is the seat loss note from fleetdb seat.lost_note, empty unless the seat was lost.
	LostNote     string
	BackendError string
	Kind         Kind
	ID           string
	Path         string
	ConfigDir    string
	Socket       string
	PaneID       string
	// PanePIDs are the roots of this live seat's process tree: the tmux pane
	// process, or a Herdr seat's proven seat-host. They are presentation-neutral
	// live facts used only by the lazy Stats sampler.
	PanePIDs    []int
	SessionName string
	WindowName  string
	Name        string
	// UserName is the part of Name a user chose: a Claude chat's custom title
	// (its /rename), a Codex thread's indexed name, a native seat's name when
	// the engine carries none; empty when Name is automatic (an AI title, a
	// first prompt).
	UserName string
	// UserNameKnown says UserName was read from an indexed source (the
	// transcript, the rollout, the seat): an empty UserName then means the
	// chat has none, never that its source was not read yet.
	UserNameKnown bool
	LastPrompt    string
	Workbench     string
	Engines       []pfmengine.ID
	Project       string
	CWD           string
	Size          int64
	PromptCount   int64
	// AssistantCount is set only for an OpenCode or omp session's row: an OpenCode
	// session has no file size, so its reality signal is prompts answered,
	// not bytes on disk. A session with prompts but no assistant reply is
	// exactly as empty as a Claude transcript with no visible turns.
	AssistantCount int64
	ActivityNS     int64
	AgeNS          int64
	Account        int
	LaunchUnread   bool
	// ScheduleFired marks a chat with a fired schedule nobody has looked at yet
	// (fleetdb schedules.unseen). The picker sets it from the shared state
	// database; the row renders red and sorts above every other row.
	ScheduleFired bool
	// Model, Effort, Working and AgentsWorking are read from the chat's transcript tail by the picker
	// (internal/rowfacts), never by composition: model id and effort ("" when unknown), mid-turn or not, how
	// many sub-agents are; Blocked is Herdr's read that the chat waits on its owner and AgentStatus Herdr's
	// whole read of its agent, "" when no Herdr pass read it (gather.HerdrSeat).
	Model         string
	Effort        string
	Working       bool
	Blocked       bool
	AgentStatus   string
	AgentsWorking int
	Accounts      []int
	Killed        bool
	// Space is the space the operator moved this chat into (`pfm chat space`),
	// empty for a chat filed by its folder.
	Space string
	// NameKilled marks a row killed by its "_KILL…" label rather than by a
	// store row: the picker's kill key cannot toggle it, because the label —
	// not the killed table — is what keeps it out of the list.
	NameKilled  bool
	BG          bool
	C1H         bool
	Attached    bool
	Here        bool
	ServerCount int
	SplitCount  int
	// Nameless: no source names the chat, so Name is empty (nameless).
	Nameless bool
}

// RowKey is a row's identity for the picker and the cosmos alike — the ONE
// implementation (K3): the chat's ID when it has one, else its socket and
// pane (a split live window has no ID of its own), else where it lives. A
// second copy of this ladder is exactly how a live split row came to read
// as a ghost in the sky.
func RowKey(row Row) string {
	if row.ID != "" {
		return row.ID
	}
	if row.Socket != "" {
		return row.Kind.String() + "\x00" + row.Socket + "\x00" + row.PaneID
	}
	return row.Kind.String() + "\x00" + row.CWD + "\x00" + row.Project
}

// NativeHerdr reports that row is a native Herdr seat's, whose Socket is its
// Herdr server's and whose PaneID is its pane there.
func NativeHerdr(row Row) bool { return row.Backend == herdrBackend }

// LiveSeatKey names one live seat: a tmux socket is one chat's server, while
// every Herdr pane shares its server's socket, so a native seat adds its pane.
func LiveSeatKey(row Row) string {
	if NativeHerdr(row) {
		return row.Socket + "\x00" + row.PaneID
	}
	return row.Socket
}
