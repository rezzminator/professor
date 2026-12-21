package chatrouter

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/link"
)

// pfmState is pfm's word for each crosschat chat state.
var pfmState = map[string]string{
	"idle": headless.StateIdle, "busy": headless.StateWorking, "waiting": headless.StateBlocked,
	"ended": headless.StateDead,
}

// state is pfm's word for crosschat's state, an unknown word passed through as it stands.
func state(crosschat string) string {
	if word, ok := pfmState[crosschat]; ok {
		return word
	}
	return crosschat
}

// listRow is one row of `crosschat ls --json`.
type listRow struct {
	Address   string `json:"address"`
	SessionID string `json:"session_id"`
	Name      string `json:"name"`
	State     string `json:"state"`
	Directory string `json:"directory"`
}

// Listing reads `crosschat ls --json` into pfm's ls rows (link.Chat), this machine's live chats
// only: pfm's link fan-out lists other machines, and ended chats are dropped, as pfm's ls lists live
// chats. crosschat's rows carry no machine: each is this one's. inRepo keeps a row by its directory; home
// shortens a directory to ~ as pfm's ls does.
func Listing(data []byte, self, home string, inRepo func(directory string) bool) ([]link.Chat, error) {
	var listing struct {
		Chats []listRow `json:"chats"`
	}
	if err := json.Unmarshal(data, &listing); err != nil {
		return nil, fmt.Errorf("read crosschat ls --json: %w", err)
	}
	rows := make([]link.Chat, 0, len(listing.Chats))
	for _, row := range listing.Chats {
		if row.State == "ended" || !inRepo(row.Directory) {
			continue
		}
		name := row.Name
		if name == "" {
			name = row.Address
		}
		dir := row.Directory
		if home != "" && (dir == home || strings.HasPrefix(dir, home+"/")) {
			dir = "~" + dir[len(home):]
		}
		rows = append(rows, link.Chat{
			Machine: self, Name: name, Session: row.SessionID, State: state(row.State), Dir: dir,
		})
	}
	return rows, nil
}

// ReadLastAnswer reads `crosschat last CHAT --json`: the address and the answer text.
func ReadLastAnswer(data []byte) (address, answer string, err error) {
	var row struct {
		Address string `json:"address"`
		Answer  string `json:"answer"`
	}
	if err := json.Unmarshal(data, &row); err != nil {
		return "", "", fmt.Errorf("read crosschat last --json: %w", err)
	}
	return row.Address, row.Answer, nil
}

// CallResult reads `crosschat call --json` into pfm's call result: delivered or queued (code 0),
// else not delivered (code 6) with crosschat's reason.
func CallResult(data []byte) (pfmcall.Result, error) {
	var row struct {
		To       string `json:"to"`
		Delivery string `json:"delivery"`
		Reason   string `json:"reason"`
	}
	if err := json.Unmarshal(data, &row); err != nil {
		return pfmcall.Result{}, fmt.Errorf("read crosschat call --json: %w", err)
	}
	switch row.Delivery {
	case "delivered", "queued":
		return pfmcall.Result{Status: row.Delivery, Message: row.Delivery + " to " + row.To}, nil
	}
	message := "not delivered to " + row.To
	if row.Reason != "" {
		message += ": " + row.Reason
	}
	return pfmcall.Result{Status: pfmcall.StatusError, Code: pfmcall.CodeUndelivered, Message: message}, nil
}

// ScheduleOutput is what pfm's `chat schedule {sub}` prints for crosschat's answer: set the new
// schedule's id alone, ls --json the rows (crosschat's own fields: pfm's session, engine, interval
// and unseen are not in them), anything else crosschat's text.
func ScheduleOutput(sub string, asJSON bool, answer Answer) (string, error) {
	switch {
	case sub == subSet:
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
