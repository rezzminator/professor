package chatrouter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	"github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
)

// Schedules live in crosschat: `schedule set` there, with --wake, so a closed chat is woken for its
// fire, and every schedule, call or ask verb fires what is due first. pfm's table holds only rows of
// before the move and a fired one-time row whose picker mark is not yet read.

// ScheduleSet arms a schedule on target, or with "" on the calling chat, and returns crosschat's answer.
// when is the parsed timing (schedule.When), Prompt included.
func (verbs Verbs) ScheduleSet(ctx context.Context, target string, when fleetdb.Schedule) (Answer, error) {
	server, err := verbs.connect(ctx)
	if err != nil {
		return Answer{}, err
	}
	defer server.close()
	_ = verbs.moveSchedules(ctx, server) // what stayed behind is already named
	if target == "" {
		signer, err := verbs.signature(ctx, server, chat.CallSender{Ambient: true})
		if err != nil {
			return Answer{}, err
		}
		if !signer.signed || signer.from == "" {
			return Answer{}, pfmcall.Refusal{
				Status: pfmcall.StatusError, Code: 1, Message: "cannot tell which chat this is; name the chat",
			}
		}
		target = signer.from
	}
	row, err := verbs.resolved(ctx, server, target)
	if err != nil {
		return Answer{}, err
	}
	return act(ctx, server, setRequest(row.address(), when, clock.Real.Now()), target)
}

// setRequest is `crosschat schedule set` for a schedule in pfm's terms: a repeating one by its interval,
// with its next fire when it has one; a one-time one by its delay or clock time; either, already due, a
// second from now.
func setRequest(address string, when fleetdb.Schedule, now time.Time) Request {
	flags := map[string]any{"prompt": when.Prompt, "wake": true, keyChat: address, flagJSON: true}
	if !when.Once {
		flags["every"] = when.Interval.String()
	}
	switch {
	case when.NextFire.IsZero():
		if when.Once {
			flags["in"] = when.Interval.String()
		}
	case when.NextFire.Sub(now) < 2*time.Second:
		flags["in"] = "1s"
	default:
		flags["at"] = when.NextFire.Format(time.RFC3339)
	}
	return newRequest("schedule", flags, "set")
}

// ScheduleRow is one schedule of `crosschat schedule ls --json`, with pfm's UNSEEN: "yes" for a fire
// since the chat was last opened, "-" for none, "?" when that could not be read.
type ScheduleRow struct {
	ID        int64  `json:"schedule_id"`
	To        string `json:"to"`
	ToChat    string `json:"to_chat,omitempty"` // the chat's stable id, where crosschat's row carries it
	Next      string `json:"next"`
	Every     string `json:"every"`
	Body      string `json:"body"`
	LastAt    string `json:"last_at"`
	LastError string `json:"last_error"`
	Unseen    string `json:"-"`
	Session   string `json:"-"` // the chat's session id, read for a row that fired
}

// ScheduleTime is the layout crosschat writes a schedule's times in, local time.
const ScheduleTime = "2006-01-02 15:04:05"

// ScheduleList is every schedule crosschat holds, after what was due has fired, and each one-time schedule
// whose fire nobody has seen, with those rows of crosschat's answer.
func (verbs Verbs) ScheduleList(ctx context.Context) ([]ScheduleRow, Answer, error) {
	server, err := verbs.connect(ctx)
	if err != nil {
		return nil, Answer{}, err
	}
	defer server.close()
	_ = verbs.moveSchedules(ctx, server) // what stayed behind is already named
	rows, answer, err := listSchedules(ctx, server, map[string]any{flagJSON: true, "fired": true})
	if err != nil {
		return nil, answer, err
	}
	verbs.markUnseen(ctx, server, rows)
	return keptSchedules(rows, answer)
}

// keptSchedules drops the one-time schedules that fired and were seen.
func keptSchedules(rows []ScheduleRow, answer Answer) ([]ScheduleRow, Answer, error) {
	var raw []json.RawMessage
	if err := json.Unmarshal(answer.JSON, &raw); err != nil {
		return nil, answer, fmt.Errorf("read crosschat schedule ls --json: %w", err)
	}
	kept, keptRaw := rows[:0], []json.RawMessage{}
	for index := range rows {
		if row := &rows[index]; row.Next != "-" || row.Unseen != "-" {
			kept, keptRaw = append(kept, *row), append(keptRaw, raw[index])
		}
	}
	body, err := json.Marshal(keptRaw)
	if err != nil {
		return nil, answer, fmt.Errorf("write the schedules as JSON: %w", err)
	}
	answer.JSON = body
	return kept, answer, nil
}

func listSchedules(ctx context.Context, server *conn, flags map[string]any) ([]ScheduleRow, Answer, error) {
	answer, err := server.ask(ctx, newRequest("schedule", flags, "ls"))
	if err != nil {
		return nil, answer, err
	}
	if answer.Exit != 0 {
		return nil, answer, errors.New(failureLine(answer.Text))
	}
	var rows []ScheduleRow
	if err := json.Unmarshal(answer.JSON, &rows); err != nil {
		return nil, answer, fmt.Errorf("read crosschat schedule ls --json: %w", err)
	}
	return rows, answer, nil
}

// markUnseen fills each row's Unseen from the time the picker or an open last saw its chat.
func (verbs Verbs) markUnseen(ctx context.Context, server *conn, rows []ScheduleRow) {
	state := fleetdb.OpenSharedState(ctx, verbs.Runtime.Paths)
	defer func() {
		if err := state.Close(); err != nil {
			fmt.Fprintf(verbs.Warnings, "pfm chat schedule ls: close shared state: %v\n", err)
		}
	}()
	sessions := map[string]string{}
	for index := range rows {
		row := &rows[index]
		row.Unseen = "-"
		fired, err := time.ParseInLocation(ScheduleTime, row.LastAt, time.Local)
		if err != nil {
			continue // "-": never fired
		}
		chatID := row.ToChat
		if chatID == "" {
			chatID = row.To
		}
		unseen, err := verbs.firedSince(ctx, server, state, sessions, chatID, fired)
		row.Session = sessions[chatID]
		var refusal pfmcall.Refusal
		switch {
		case errors.As(err, &refusal) &&
			(refusal.Status == pfmcall.StatusNotFound || refusal.Status == pfmcall.StatusAmbiguous):
			row.Unseen = "?" // an ended or renamed chat: crosschat looked and names none, nothing failed
		case err != nil:
			fmt.Fprintf(verbs.Warnings, "pfm chat schedule ls: unseen of %s: %v\n", row.To, err)
			row.Unseen = "?"
		case unseen:
			row.Unseen = "yes"
		}
	}
}

func (verbs Verbs) firedSince(
	ctx context.Context, server *conn, state *fleetdb.Store, sessions map[string]string, to string, fired time.Time,
) (bool, error) {
	if err := state.Degraded(); err != nil {
		return false, err
	}
	session, known := sessions[to]
	if !known {
		row, err := verbs.resolved(ctx, server, to)
		if err != nil {
			return false, err
		}
		session = row.address()
		sessions[to] = session
	}
	value, found, err := state.Meta(ctx, chat.OpenedKey+session)
	if err != nil || !found {
		return !found, err
	}
	opened, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return false, fmt.Errorf("read when %s was opened: %w", session, err)
	}
	// crosschat's times have whole seconds.
	return fired.After(time.Unix(0, opened).Truncate(time.Second)), nil
}

// ScheduleRemove removes crosschat's schedule id, or with stored true a schedule still in pfm's table,
// one crosschat would not take.
func (verbs Verbs) ScheduleRemove(ctx context.Context, id int64, stored bool) error {
	missing := pfmcall.Refusal{Status: pfmcall.StatusNotFound, Code: 1, Message: fmt.Sprintf("no schedule %d", id)}
	if stored { // never moved first: a move would take the row into crosschat, where it keeps firing
		state := fleetdb.OpenSharedState(ctx, verbs.Runtime.Paths)
		removed, err := state.RemoveSchedule(ctx, id)
		if err := errors.Join(err, state.Close()); err != nil {
			return err
		}
		if !removed {
			return missing
		}
		return nil
	}
	server, err := verbs.connect(ctx)
	if err != nil {
		return err
	}
	defer server.close()
	_ = verbs.moveSchedules(ctx, server) // what stayed behind is already named
	answer, err := server.ask(ctx, newRequest("schedule", nil, "rm", strconv.FormatInt(id, 10)))
	switch {
	case err != nil:
		return err
	case strings.Contains(answer.Text, "no such schedule"):
		return missing
	case answer.Exit != 0:
		return errors.New(failureLine(answer.Text))
	}
	return nil
}
