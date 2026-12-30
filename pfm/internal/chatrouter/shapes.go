package chatrouter

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	"github.com/rezzminator/professor/pfm/internal/chat"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/headless"
)

// pfmState is pfm's word for each crosschat chat state.
var pfmState = map[string]string{
	"idle": headless.StateIdle, "busy": headless.StateWorking, "waiting": headless.StateBlocked,
	stateEnded: headless.StateDead,
}

// state is pfm's word for crosschat's state, an unknown word passed through as it stands.
func state(crosschat string) string {
	if word, ok := pfmState[crosschat]; ok {
		return word
	}
	return crosschat
}

// readLast reads `crosschat last CHAT --json` for target: the answer, or why there is none to give. A
// Codex chat's answer is held back while its turn runs, when crosschat names its engine and state.
func readLast(data []byte, target string) (chat.LastResult, error) {
	var row struct {
		Address    string `json:"address"`
		Answer     string `json:"answer"`
		AnsweredAt int64  `json:"answered_at"`
		Engine     string `json:"engine"`
		State      string `json:"state"`
	}
	result := chat.LastResult{Chat: headless.Chat{Name: target}}
	if err := json.Unmarshal(data, &row); err != nil {
		return result, fmt.Errorf("read crosschat last --json: %w", err)
	}
	if row.Address != "" {
		result.Chat.Name = row.Address
	}
	switch {
	case row.Engine == engineName(pfmengine.Codex) && row.State == "busy":
		return result, fmt.Errorf("chat %q is %w", result.Chat.Name, chat.ErrTurnInProgress)
	case row.AnsweredAt == 0:
		return result, fmt.Errorf("%w: %q", chat.ErrNoAnswer, result.Chat.Name)
	}
	result.Text = row.Answer
	return result, nil
}

// screenRow is what capture and keys answer.
type screenRow struct {
	Address  string `json:"address"`
	Terminal string `json:"terminal"`
	Screen   string `json:"screen"`
}

// seatOf is a crosschat terminal reference, {kind}:{socket}:{pane}, as pfm names a seat; the zero seat for none.
func seatOf(terminal string) chat.CallTarget {
	kind, place, _ := strings.Cut(terminal, ":")
	at := strings.LastIndex(place, ":")
	if at < 0 {
		return chat.CallTarget{}
	}
	return chat.CallTarget{Backend: kind, SocketPath: place[:at], Pane: place[at+1:]}
}

func readScreen(data []byte) (screenRow, error) {
	var row screenRow
	if err := json.Unmarshal(data, &row); err != nil {
		return screenRow{}, fmt.Errorf("read crosschat's screen: %w", err)
	}
	return row, nil
}

func readRow(data []byte) (ChatRow, error) {
	var row ChatRow
	if err := json.Unmarshal(data, &row); err != nil {
		return ChatRow{}, fmt.Errorf("read crosschat's chat: %w", err)
	}
	return row, nil
}

// CallResult reads `crosschat call --json` into pfm's call result: delivered or queued (code 0), else
// not delivered (code 6), with crosschat's reason for anything not yet delivered.
func CallResult(data []byte) (pfmcall.Result, error) {
	var row struct {
		To       string `json:"to"`
		Delivery string `json:"delivery"`
		Reason   string `json:"reason"`
	}
	if err := json.Unmarshal(data, &row); err != nil {
		return pfmcall.Result{}, fmt.Errorf("read crosschat call --json: %w", err)
	}
	reason := ""
	if row.Reason != "" {
		reason = ": " + row.Reason
	}
	switch row.Delivery {
	case "delivered", "queued":
		return pfmcall.Result{Status: row.Delivery, Message: row.Delivery + " to " + row.To + reason}, nil
	}
	message := "not delivered to " + row.To + reason
	return pfmcall.Result{Status: pfmcall.StatusError, Code: pfmcall.CodeUndelivered, Message: message}, nil
}

// ScheduleOutput is what pfm's `chat schedule {sub}` prints for crosschat's answer: set the new
// schedule's id alone, ls --json the rows (crosschat's own fields: pfm's session, engine, interval
// and unseen are not in them), anything else crosschat's text.
func ScheduleOutput(sub string, asJSON bool, answer Answer) (string, error) {
	switch {
	case sub == "set":
		var row struct {
			ID int64 `json:"schedule_id"`
		}
		if err := json.Unmarshal(answer.JSON, &row); err != nil {
			return "", fmt.Errorf("read crosschat schedule set --json: %w", err)
		}
		return fmt.Sprintf("%d\n", row.ID), nil
	case sub == "ls" && asJSON:
		var compact bytes.Buffer
		if err := json.Compact(&compact, answer.JSON); err != nil {
			return "", fmt.Errorf("read crosschat schedule ls --json: %w", err)
		}
		return compact.String() + "\n", nil
	}
	return answer.Text, nil
}

// chatListing is what `crosschat ls --json` answers.
type chatListing struct {
	Chats       []listedFacts `json:"chats"`
	KilledCount int           `json:"killed_count"`
}

type listedFacts struct {
	chatFacts
	// Unnamed says crosschat made Name up from the folder and the chat id.
	Unnamed  bool   `json:"unnamed"`
	Home     string `json:"home"`
	KilledAt int64  `json:"killed_at"`
}
