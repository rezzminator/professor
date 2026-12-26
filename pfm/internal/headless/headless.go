// Package headless answers questions about a spawned chat. Its STATE always
// comes from the transcript and the socket, never from the tmux pane.
//
// The rule behind that: a chat that is gone must never look like a chat that
// is quiet. Pane-scraping loses whatever scrolled, cannot tell a crashed
// engine from a thinking one, and breaks the day either engine repaints — so
// liveness comes from the socket and content comes from the file, and both
// are reported explicitly.
//
// Ask is the single deliberate exception and it does not weaken the rule. It
// reads the pane because a human asking "what is this chat doing right now"
// wants the live screen, and it labels that capture as a distinct source so a
// reader can tell it from the transcript. It feeds no state: State, Alive, and
// everything Inspect decides are still derived from transcript and socket
// alone, and Ask reports a capture it could not take as an explicit failure
// rather than as an empty screen. Await has one more: until the prompt arrives
// it asks its caller's Look for the live screen, because a chat held at a start
// dialog writes no transcript. StateBlocked is never Inspect's verdict: it is
// the pane rule's (pane.go), applied on top of Inspect by its callers, or an
// Await's report of a chat held at such a dialog.
// turnstart.go says when a working chat's turn began, and whether a Codex turn still runs.
// await_record.go reads the record an Await follows, an OpenCode session included; start_look.go ends an Await
// whose chat a dialog holds at its start, and words one that ran out; row.go makes a Chat of a fleet row.
package headless

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/rezzminator/professor/pfm/internal/codexmeta"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/resolve"
	"github.com/rezzminator/professor/pfm/internal/transcript"
)

// The states a chat can be in, as reported by status and watch.
const (
	StateWorking = "working"
	StateIdle    = "idle"
	// StateError is a live chat whose turn ENDED on an error — the model
	// server refused it — and that now sits at its prompt waiting for its
	// human. It is neither working (nothing runs) nor idle (it did not
	// answer), and Status.Error names the kind.
	StateError = "error"
	// StateBlocked is a live chat held by a permission dialog, question or
	// modal on its screen, waiting for its human. Set ONLY by internal/chat's
	// pane rule — Inspect itself never reads the pane.
	StateBlocked = "blocked"
	StateDead    = "dead"
	StateMissing = "not-found"
)

// AmbiguousTargetError is a name more than one chat answers to: a refusal
// of the name itself, never a lookup that could not look (Detail names the
// claimants).
type AmbiguousTargetError struct {
	Detail string
}

func (e *AmbiguousTargetError) Error() string { return e.Detail }

// Chat is one resolved seat: who it is, where its record lives, and whether a
// server is still holding it up.
type Chat struct {
	Backend        string `json:"backend,omitempty"`
	SeatID         string `json:"seat_id,omitempty"`
	HerdrWorkspace string `json:"herdr_workspace,omitempty"`
	Name           string
	ID             string
	Engine         pfmengine.ID
	Path           string
	CWD            string
	Socket         string
	Session        string
	Pane           string
	Live           bool
	// PanePID is the process at the root of the seat's pane, as the fleet
	// last listed it; 0 when unknown.
	PanePID int
}

// Handle preserves a resolved conversation across calls and waits. A native
// socket hosts many seats. Its durable seat survives replacement of a planner's
// provisional thread id; a tmux socket is dedicated to one chat. A chat with
// no socket answers to its id, which a namesake does not share.
func (chat Chat) Handle() string {
	if chat.Backend == "herdr" {
		if chat.SeatID != "" {
			return resolve.SeatPrefix + chat.SeatID
		}
		if chat.ID != "" {
			return chat.ID
		}
		return chat.Name
	}
	return cmp.Or(chat.Socket, chat.ID, chat.Name)
}

// Status is the machine-readable verdict. Field names are a contract — a
// consumer scripts against them.
type Status struct {
	Name  string `json:"name"`
	State string `json:"state"`
	// IdleSeconds is how long the chat has been idle — nonzero ONLY when State
	// is idle or error, both a turn that has ended. A working chat mid tool
	// run writes nothing for minutes; that silence is not idleness, and
	// reporting it as such made the number contradict the state beside it.
	IdleSeconds int64 `json:"idle_seconds"`
	// TurnStartedAt is when a working chat's current turn began (RFC3339 UTC).
	TurnStartedAt string       `json:"turn_started_at,omitempty"`
	turnStart     string       // the transcript's open turn's start, whatever State says
	Engine        pfmengine.ID `json:"engine"`
	Model         string       `json:"model,omitempty"`
	CWD           string       `json:"cwd,omitempty"`
	SessionID     string       `json:"session_id,omitempty"`
	Socket        string       `json:"socket,omitempty"`
	ContextPct    float64      `json:"context_pct,omitempty"`
	Last          string       `json:"last,omitempty"`
	// Error is the kind of the error the turn ended on (server_overloaded,
	// server_error, ...), set only when State is error.
	Error string `json:"error,omitempty"`
	// StateSource explains a fallback when a native state cannot classify the turn.
	StateSource string `json:"state_source,omitempty"`
	// RestID is native rest evidence for a watch, never transcript content.
	RestID string `json:"-"`
	// LostNote is the seat loss note from fleetdb seat.lost_note, empty unless the seat was lost.
	LostNote      string `json:"lost_note,omitempty"`
	Summary       string `json:"summary,omitempty"`
	SummaryCached bool   `json:"summary_cached,omitempty"`
	Ask           string `json:"ask,omitempty"`

	// PendingTool and QuietSeconds are evidence for internal/chat's pane rule,
	// outside the JSON contract. PendingTool is the tool name of the newest
	// transcript entry when that entry is a tool call on a live chat.
	// QuietSeconds is how long the transcript has been unchanged, set for every
	// live chat with a transcript (IdleSeconds is zeroed while working).
	PendingTool  string `json:"-"`
	QuietSeconds int64  `json:"-"`
}

// SummaryLine is the human status suffix. Cached summaries say so at the
// label, while structured output carries SummaryCached separately.
func (status Status) SummaryLine() string {
	label := "summary"
	if status.SummaryCached {
		label = "summary(cached)"
	}
	return label + ": " + status.Summary
}

// AskLine is the human status suffix for --ask. Ask never caches, so unlike
// SummaryLine there is no cached/live label to carry.
func (status Status) AskLine() string {
	return "ask: " + status.Ask
}

// Alive reports whether the chat is a running seat, which is the only
// distinction a caller may act on without reading the state string.
func (status Status) Alive() bool {
	return status.State == StateWorking || status.State == StateIdle ||
		status.State == StateError || status.State == StateBlocked
}

// Line is the one-line human rendering.
func (status Status) Line() string {
	line := fmt.Sprintf(
		"%s\t%s\tidle=%ds\t%s",
		status.Name,
		status.State,
		status.IdleSeconds,
		status.Engine,
	)
	if status.Model != "" {
		line += "\t" + status.Model
	}
	if status.ContextPct > 0 {
		line += fmt.Sprintf("\tctx=%.0f%%", status.ContextPct)
	}
	if status.Last != "" {
		line += "\t" + status.Last
	}
	if status.LostNote != "" {
		line += "\t" + status.LostNote
	}
	if status.StateSource != "" {
		line += fmt.Sprintf("\tstate_source=%q", status.StateSource)
	}
	return line
}

// Inspect derives the status of a resolved chat at the given instant.
//
// working vs idle is decided by the TRANSCRIPT, not by a timer: a chat whose
// newest record is a tool call or a human turn owes an answer, and one whose
// newest record is the assistant speaking has delivered it — for Codex, whose
// rollout records each turn's start and end, only a task_complete or a
// turn_aborted ends the turn (applyCodexTurnRecord). A long tool run
// therefore reads as working however quiet the file goes, which is the honest
// answer and the one a watcher must not mistake for finished. A turn the
// model server ended on an error leaves that error as the newest record, so
// the chat reads as error, never as the tool call the error cut short.
func Inspect(
	ctx context.Context,
	chat Chat,
	now time.Time,
) (Status, error) {
	return InspectWith(ctx, chat, now, nil)
}

// InspectWith is Inspect reading the transcript through transcripts, which
// carries each transcript a watch reads from one poll to the next
// (transcript.Reader); nil reads it whole.
func InspectWith(
	ctx context.Context,
	chat Chat,
	now time.Time,
	transcripts *transcript.Reader,
) (Status, error) {
	status := Status{
		Name:      chat.Name,
		Engine:    chat.Engine,
		CWD:       chat.CWD,
		SessionID: chat.ID,
		Socket:    chat.Socket,
		State:     StateDead,
	}
	if chat.Path == "" {
		// No transcript at all: a seat that never wrote a word. It is alive
		// only if its server is, and it has nothing to report either way.
		if chat.Live {
			status.State = StateWorking
		}
		return status, nil
	}
	reading, err := transcripts.Read(ctx, chat.Path, string(chat.Engine), transcript.TextCap)
	if err != nil {
		// A live engine can publish its fleet seat before it creates the first
		// rollout record. That is the same honest state as an empty Path: the
		// chat is working and has no transcript facts yet. A dead seat with the
		// same missing path remains an error because its evidence was lost.
		if chat.Live && errors.Is(err, fs.ErrNotExist) {
			status.State = StateWorking
			return status, nil
		}
		return status, fmt.Errorf("read chat transcript %s: %w", chat.Path, err)
	}
	meta := reading.Meta
	status.Model = meta.Model
	status.ContextPct = meta.ContextPercent()
	// Idle age is activity; quiet, birth and sub-agent checks ask file freshness.
	var quiet int64
	if status.IdleSeconds, quiet = meta.Ages(now); chat.Live {
		status.QuietSeconds = quiet
	}

	if reading.HasLast {
		status.Last = transcript.Condensed(reading.Last)
		if chat.Live {
			last := reading.Last
			if last.Role == transcript.RoleTool {
				status.PendingTool = last.Tool
			}
			switch {
			case assistantAnswered(last.Role) && last.Error != "":
				status.State = StateError
				status.Error = last.Error
			case assistantAnswered(last.Role):
				status.State = StateIdle
			default:
				status.State = StateWorking
			}
		}
	} else if chat.Live {
		status.State = StateWorking
	}
	if chat.Live && chat.Engine == pfmengine.Codex {
		turn := meta.CodexTurn
		// Codex writes nothing on resume: a turn left open by a killed process stays
		// open in the rollout, so a seat minted after the rollout's last write never ran it.
		if birth := pfmengine.SocketBirth(chat.Socket); turn == transcript.CodexTurnOpen && birth > 0 &&
			meta.ModifiedUnixNS > 0 && meta.ModifiedUnixNS < birth*int64(time.Second) {
			turn = transcript.CodexTurnEnded
		}
		applyCodexTurnRecord(&status, turn)
	}
	if chat.Live && chat.Engine == pfmengine.Claude && chat.ID != "" {
		sidechainWorking, err := newerClaudeSidechain(chat.Path, chat.ID, meta.ModifiedUnixNS)
		if err != nil {
			return status, err
		}
		if sidechainWorking {
			status.State = StateWorking
			status.Error = ""
		}
	}
	if chat.Live && chat.Engine == pfmengine.Codex && chat.ID != "" &&
		(status.State == StateIdle || status.State == StateError) {
		subagentWorking, err := newerCodexSubagent(ctx, chat.Path, chat.ID, meta.ModifiedUnixNS)
		if err != nil {
			return status, err
		}
		if subagentWorking {
			status.State = StateWorking
			status.Error = ""
		}
	}
	if status.State != StateIdle && status.State != StateError {
		status.IdleSeconds = 0
	}
	status.turnStart = meta.OpenTurnStart()
	return status.WithTurnStart(), nil
}

// applyCodexTurnRecord lets a Codex rollout's own turn records overrule the
// newest-entry rule. Codex writes assistant commentary between the tool calls
// of one turn, so an assistant entry newest is not a turn that ended — only a
// task_complete or a turn_aborted is, however long the gap before the next
// tool call. A rollout holding no turn record keeps the newest-entry rule.
func applyCodexTurnRecord(status *Status, turn transcript.CodexTurnState) {
	switch turn {
	case transcript.CodexTurnOpen:
		status.State = StateWorking
		status.Error = ""
	case transcript.CodexTurnEnded:
		if status.State == StateWorking {
			// The turn ended after a tool call with no closing message.
			status.State = StateIdle
			status.PendingTool = ""
		}
	case transcript.CodexTurnUnrecorded:
		// No turn record to read: the newest-entry rule stands.
	}
}

func assistantAnswered(role string) bool {
	return role == transcript.RoleAssistant
}

// A sub-agent whose newest entry is an unanswered tool call does NOT count as
// working regardless of its mtime: a killed or crashed sub-agent leaves that
// call unanswered forever and would hold its parent at working forever — the
// crash-read-as-silence a watcher exists to prevent. The mtime rule's failure
// is a premature idle that the sub-agent's next write corrects. Both sidechain
// rules below stay on mtime alone for that reason.
// lstatListed stats a file a directory listing just named; a test swaps it to
// stage the file's removal between the listing and the stat.
var lstatListed = os.Lstat

func newerClaudeSidechain(transcriptPath, sessionID string, parentModifiedUnixNS int64) (bool, error) {
	directory := filepath.Join(filepath.Dir(transcriptPath), sessionID, "subagents")
	entries, err := os.ReadDir(directory)
	if errors.Is(err, fs.ErrNotExist) {
		if _, lstatErr := os.Lstat(directory); errors.Is(lstatErr, fs.ErrNotExist) {
			return false, nil
		} else if lstatErr != nil {
			return false, fmt.Errorf("inspect Claude sidechain directory %s: %w", directory, lstatErr)
		}
	}
	if err != nil {
		return false, fmt.Errorf("read Claude sidechain directory %s: %w", directory, err)
	}
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".jsonl" {
			continue
		}
		info, err := lstatListed(filepath.Join(directory, entry.Name()))
		if errors.Is(err, fs.ErrNotExist) {
			continue // removed since the listing: it wrote nothing newer
		}
		if err != nil {
			return false, fmt.Errorf("inspect Claude sidechain %s: %w", filepath.Join(directory, entry.Name()), err)
		}
		if info.ModTime().UnixNano() > parentModifiedUnixNS {
			return true, nil
		}
	}
	return false, nil
}

// codexMaxLineageDepth bounds the parent walk of a nested Codex sub-agent.
const codexMaxLineageDepth = 8

// newerCodexSubagent reports whether a sub-agent of the Codex thread parentID
// wrote a rollout after parentModifiedUnixNS: the parent then sits at its
// prompt while its sub-agent works, which is working, not idle.
//
// Codex writes sub-agent rollouts only into the sessions tree, under
// sessions/YYYY/MM/DD beside the parent's own — a parent whose rollout is not
// under such a day directory has no sub-agents this can find, and answers
// false. Every day directory from the parent's own day onward is scanned (a
// sub-agent started after midnight lands in a later day); a directory missing
// is skipped, any other read error is returned. A rollout counts when its
// session_meta is a sub-agent's and its parent chain reaches parentID
// (codexmeta.Decode is the one session_meta reader). A rollout removed since
// the listing, or whose header does not decode, is not this parent's
// sub-agent; the undecodable one is logged with its path.
func newerCodexSubagent(
	ctx context.Context,
	transcriptPath, parentID string,
	parentModifiedUnixNS int64,
) (bool, error) {
	dayDir := filepath.Dir(transcriptPath)
	monthDir := filepath.Dir(dayDir)
	yearDir := filepath.Dir(monthDir)
	root := filepath.Dir(yearDir)
	if !numericName(filepath.Base(yearDir), 4) || !numericName(filepath.Base(monthDir), 2) ||
		!numericName(filepath.Base(dayDir), 2) {
		return false, nil
	}
	parentDay := filepath.Join(filepath.Base(yearDir), filepath.Base(monthDir), filepath.Base(dayDir))

	byID := map[string]string{}
	var newer []string
	years, err := numericSubdirs(root, 4)
	if err != nil {
		return false, err
	}
	for _, year := range years {
		if year < filepath.Base(yearDir) {
			continue
		}
		months, err := numericSubdirs(filepath.Join(root, year), 2)
		if err != nil {
			return false, err
		}
		for _, month := range months {
			if filepath.Join(year, month) < filepath.Dir(parentDay) {
				continue
			}
			days, err := numericSubdirs(filepath.Join(root, year, month), 2)
			if err != nil {
				return false, err
			}
			for _, day := range days {
				if filepath.Join(year, month, day) < parentDay {
					continue
				}
				dir := filepath.Join(root, year, month, day)
				files, err := os.ReadDir(dir)
				if errors.Is(err, fs.ErrNotExist) {
					continue
				}
				if err != nil {
					return false, fmt.Errorf("read Codex sessions directory %s: %w", dir, err)
				}
				paths := make([]string, 0, len(files))
				for _, file := range files {
					if !file.IsDir() {
						paths = append(paths, filepath.Join(dir, file.Name()))
					}
				}
				for _, path := range codexmeta.PreferPlain(paths) {
					id, _, _, ok := codexmeta.ParseRolloutName(filepath.Base(path), time.UTC)
					if !ok || !pfmengine.IsUUID(id) {
						continue
					}
					info, err := lstatListed(path)
					if errors.Is(err, fs.ErrNotExist) {
						continue
					}
					if err != nil {
						return false, fmt.Errorf("inspect Codex rollout %s: %w", path, err)
					}
					byID[id] = path
					if info.ModTime().UnixNano() > parentModifiedUnixNS && id != parentID {
						newer = append(newer, path)
					}
				}
			}
		}
	}
	for _, path := range newer {
		reaches, err := codexSubagentReaches(ctx, path, parentID, byID)
		if err != nil {
			return false, err
		}
		if reaches {
			return true, nil
		}
	}
	return false, nil
}

// codexSubagentReaches walks one rollout's parent chain, at most
// codexMaxLineageDepth levels, and reports whether it ends at parentID.
func codexSubagentReaches(ctx context.Context, path, parentID string, byID map[string]string) (bool, error) {
	for depth := 0; depth < codexMaxLineageDepth; depth++ {
		header, ok, err := readCodexHeader(ctx, path)
		if err != nil || !ok {
			return false, err
		}
		if header.Kind != codexmeta.Subagent {
			return false, nil
		}
		if header.ParentThreadID == parentID {
			return true, nil
		}
		next, known := byID[header.ParentThreadID]
		if header.ParentThreadID == "" || !known {
			return false, nil
		}
		path = next
	}
	return false, nil
}

// readCodexHeader decodes a rollout's first line. ok is false for a file whose
// first line is not written yet (empty, or no newline), for one removed since
// its listing, and for one whose first line is not a session_meta (logged):
// none of them says anything about this parent's lineage, and none is an error.
func readCodexHeader(ctx context.Context, path string) (header codexmeta.Header, ok bool, returnErr error) {
	file, err := codexmeta.OpenRollout(path)
	if errors.Is(err, fs.ErrNotExist) {
		return codexmeta.Header{}, false, nil
	}
	if err != nil {
		return codexmeta.Header{}, false, fmt.Errorf("open Codex rollout %s: %w", path, err)
	}
	defer func() {
		if err := file.Close(); err != nil {
			returnErr = errors.Join(returnErr, fmt.Errorf("close Codex rollout %s: %w", path, err))
		}
	}()
	line, err := bufio.NewReaderSize(file, 64<<10).ReadBytes('\n')
	if errors.Is(err, io.EOF) {
		return codexmeta.Header{}, false, nil
	}
	if err != nil {
		return codexmeta.Header{}, false, fmt.Errorf("read Codex rollout header %s: %w", path, err)
	}
	header, err = codexmeta.Decode(line)
	if err != nil {
		obs.Logger(ctx).Warn(
			"inspect: Codex rollout header could not be decoded; not counted as a sub-agent",
			"path", path,
			obs.FieldErr, err.Error(),
		)
		return codexmeta.Header{}, false, nil
	}
	return header, true, nil
}

func numericName(name string, width int) bool {
	if len(name) != width {
		return false
	}
	for _, character := range name {
		if character < '0' || character > '9' {
			return false
		}
	}
	return true
}

// numericSubdirs lists dir's subdirectories named by width digits, sorted. A
// directory that does not exist has none; any other read error is returned.
func numericSubdirs(dir string, width int) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read Codex sessions directory %s: %w", dir, err)
	}
	var names []string
	for _, entry := range entries {
		if entry.IsDir() && numericName(entry.Name(), width) {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	return names, nil
}

// Missing is the status of a name nothing answers to. It is a value, not an
// error, so every caller renders the same shape — and it is never silent.
func Missing(name string) Status {
	return Status{Name: name, State: StateMissing}
}
