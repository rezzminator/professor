package chatrouter

// The reading verbs on crosschat: status here, the rest in whoami.go, transcripts.go, chats.go and
// reading_follow.go. Each asks crosschat and answers in pfm's types; a column only pfm or tmux knows (the
// tmux session name, Herdr presence, the configured ask engine) is joined onto crosschat's row here.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/rezzminator/professor/pfm/internal/chat"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/spawn"
)

const (
	terminalTmux = "tmux"
	endLost      = "lost"
	// endReplaced is crosschat's end_reason of the chat `reload --new` left behind.
	endReplaced = "replaced"
	// noteLost words crosschat's end_reason "lost" as pfm's loss note.
	noteLost = "restart loss unknown"
	// wholeTranscript is the --tail that asks `crosschat read` for every entry.
	wholeTranscript = 1 << 30
	entryStamp      = "2006-01-02T15:04:05.000Z07:00"
)

// pfmEngine is pfm's id for crosschat's engine name; an unknown name passes through as it stands.
func pfmEngine(name string) pfmengine.ID {
	for _, id := range []pfmengine.ID{pfmengine.Claude, pfmengine.Codex, pfmengine.OpenCode} {
		if engineName(id) == name {
			return id
		}
	}
	return pfmengine.ID(name)
}

// chatFacts is the chat of `crosschat status|whoami --json`.
type chatFacts struct {
	Address        string `json:"address"`
	ChatID         string `json:"chat_id"`
	SessionID      string `json:"session_id"`
	Engine         string `json:"engine"`
	Name           string `json:"name"`
	State          string `json:"state"`
	Model          string `json:"model"`
	Directory      string `json:"directory"`
	TranscriptPath string `json:"transcript_path"`
	Terminal       string `json:"terminal"`
	EndReason      string `json:"end_reason"`
	LastError      string `json:"last_error"`
	LastErrorAt    int64  `json:"last_error_at"`
	LastAnswerAt   int64  `json:"last_answer_at"`
	LastEntry      string `json:"last_entry"`
	LastAnswer     string `json:"last_answer"`
	LastPrompt     string `json:"last_prompt"`
	IdleSeconds    int64  `json:"idle_seconds"`
	TurnStartedAt  int64  `json:"turn_started_at"`
	ContextPct     int64  `json:"context_pct"`
	Summary        string `json:"summary"`
	SummaryCached  bool   `json:"summary_cached"`
	Ask            string `json:"ask"`
}

func (facts chatFacts) name() string {
	if facts.Name != "" {
		return facts.Name
	}
	return facts.Address
}

// address is what a later verb names this chat by.
func (facts chatFacts) address() string {
	if facts.SessionID != "" {
		return facts.SessionID
	}
	return facts.ChatID
}

// facts asks verb about target and reads the chat it answers with.
func (verbs Verbs) facts(
	ctx context.Context, server *conn, verb, target string, flags map[string]any, ok ...int,
) (chatFacts, error) {
	answer, err := verbs.request(ctx, server, verb, target, nil, flags, ok...)
	if err != nil {
		return chatFacts{}, err
	}
	var facts chatFacts
	if err := json.Unmarshal(answer.JSON, &facts); err != nil {
		return chatFacts{}, fmt.Errorf("read crosschat %s: %w", verb, err)
	}
	return facts, nil
}

// words runs a verb that takes no chat address of its own; a failing exit is its last line.
func words(ctx context.Context, server *conn, request Request) (Answer, error) {
	answer, err := server.ask(ctx, request)
	if err == nil && answer.Exit != 0 {
		err = errors.New(failureLine(answer.Text))
	}
	return answer, err
}

// Status is the chat's state, with the model-written summary and account asked for; the engine and model
// that write them default to pfm's configured ask runner. A dead chat is a status, not an error.
func (verbs Verbs) Status(ctx context.Context, request chat.StatusRequest) (headless.Status, error) {
	server, err := verbs.connect(ctx)
	if err != nil {
		return headless.Status{}, err
	}
	defer server.close()
	flags := map[string]any{flagJSON: true}
	if request.Summary || request.Ask {
		if request.Summary {
			flags["summary"] = true
		}
		if request.Ask {
			flags["ask"] = true
		}
		engine, model := request.Engine, request.Model
		if engine == "" && verbs.Runtime != nil {
			if engine, err = verbs.Runtime.Config.DefaultEngine(); err != nil {
				return headless.Status{}, err
			}
		}
		if model == "" && verbs.Runtime != nil {
			model = verbs.Runtime.Config.Ask.PrefsFor(engine).Model
		}
		if engine != "" {
			flags["engine"] = engineName(engine)
		}
		if model != "" {
			flags[keyModel] = model
		}
	}
	facts, err := verbs.facts(ctx, server, "status", request.Target, flags, codeNotRunning)
	if err != nil {
		return headless.Status{}, err
	}
	status := statusOf(facts)
	if seat := seatOf(facts.Terminal); seat.Backend == spawn.BackendHerdr && verbs.HerdrPanes != nil &&
		facts.State != stateEnded {
		panes, err := verbs.HerdrPanes(ctx, seat.SocketPath)
		if err != nil {
			fmt.Fprintf(verbs.Warnings, "pfm: read Herdr's state of %s: %v\n", status.Name, err)
		}
		if state := panes[seat.Pane].stateIn(status.State); state != status.State {
			status.State, status.IdleSeconds, status.Error = state, 0, ""
		}
	}
	return status, nil
}

// ReplacedSessions is the sessions of the chats crosschat ended because `reload --new` put a fresh one in
// their place, asked in one question. A session a running chat holds is not among them.
// shortcut: ls names each chat under its current session only; ask by session when a replaced chat is found
// under an earlier one.
func (verbs Verbs) ReplacedSessions(ctx context.Context) (map[string]bool, error) {
	server, err := verbs.connect(ctx)
	if err != nil {
		return nil, err
	}
	defer server.close()
	listing, err := listChats(
		ctx,
		server,
		map[string]any{flagJSON: true, "all": true, keyKilled: true, keyUncapped: true},
	)
	if err != nil {
		return nil, err
	}
	replaced := map[string]bool{}
	for index := range listing.Chats {
		if row := &listing.Chats[index]; row.State == stateEnded && row.EndReason == endReplaced {
			replaced[row.SessionID] = true
		}
	}
	for index := range listing.Chats {
		if row := &listing.Chats[index]; row.State != stateEnded {
			delete(replaced, row.SessionID)
		}
	}
	return replaced, nil
}

// lostNote is pfm's words for a chat that ended lost, "" for any other.
func lostNote(facts chatFacts) string {
	if facts.State == stateEnded && facts.EndReason == endLost {
		return noteLost
	}
	return ""
}

// statusOf is crosschat's chat as pfm's status.
func statusOf(facts chatFacts) headless.Status {
	status := headless.Status{
		Name: facts.name(), State: state(facts.State), Engine: pfmEngine(facts.Engine), Model: facts.Model,
		CWD: facts.Directory, SessionID: facts.SessionID, ContextPct: float64(facts.ContextPct),
		Summary: facts.Summary, Ask: facts.Ask,
	}
	seat := seatOf(facts.Terminal)
	switch {
	case facts.State == stateEnded: // the terminal of an ended chat is gone or another's
	case seat.Backend == terminalTmux:
		status.Socket = filepath.Base(seat.SocketPath)
	default:
		status.Socket = seat.SocketPath
	}
	if status.State == headless.StateIdle && facts.LastError != "" && facts.LastErrorAt >= facts.LastAnswerAt {
		status.State, status.Error = headless.StateError, facts.LastError
	}
	if status.State == headless.StateIdle || status.State == headless.StateError {
		status.IdleSeconds = facts.IdleSeconds
	}
	if status.State == headless.StateWorking && facts.TurnStartedAt > 0 {
		status.TurnStartedAt = time.UnixMilli(facts.TurnStartedAt).UTC().Format(time.RFC3339)
	}
	status.LostNote, status.SummaryCached = lostNote(facts), facts.SummaryCached
	status.Last = facts.LastEntry
	return status
}
