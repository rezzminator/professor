package statusline

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/paths"
)

// modelSwitchKind is which part of the plugin's file holds a switch.
type modelSwitchKind int

const (
	modelSwitchNone    modelSwitchKind = iota // absent file, {}, or neither part
	modelSwitchPending                        // asked, not begun
	modelSwitchActive                         // begun: took says whether a request went out on it
)

// modelSwitch is what forward-compaction's switch record says about the
// session's main chat, or err for a file that cannot be read or has a part of
// the wrong shape. from is "" when the plugin did not record Claude Code's
// model at the ask; answered is "" in a file written before the plugin
// recorded it.
type modelSwitch struct {
	kind                  modelSwitchKind
	model, from, answered string
	took                  bool
	err                   error
}

// modelSwitchRecord is the file's JSON; forks and any other key are ignored.
type modelSwitchRecord struct {
	Pending *struct {
		Model *string `json:"model"`
		From  *string `json:"from"`
	} `json:"pending"`
	Active *struct {
		Model    *string `json:"model"`
		From     *string `json:"from"`
		Took     *bool   `json:"took"`
		Answered *string `json:"answered"`
	} `json:"active"`
}

// modelSwitchStateFile is the plugin's state.json: the switch sits under one key.
type modelSwitchStateFile struct {
	ModelSwitch *modelSwitchRecord `json:"modelSwitch"`
}

// forwardCompactionStateMaxBytes caps the state.json read: the file also holds
// the plugin's growing rounds and kept data, 88 KB in a live session.
const forwardCompactionStateMaxBytes = 4 << 20

// parseModelSwitch reads and validates the file at path: model-switch.json
// (legacy) is the record itself, state.json holds it under `modelSwitch`, an
// absent or null key being no switch. The plugin rewrites
// it in place, so a read that does not parse is read once more before the file
// counts as broken. Active wins over pending when a file holds both.
func parseModelSwitch(path string, legacy bool, read func(string) ([]byte, error)) modelSwitch {
	var record modelSwitchRecord
	var err error
	for attempt := 0; attempt < 2; attempt++ {
		record = modelSwitchRecord{}
		var raw []byte
		raw, err = read(path)
		if errors.Is(err, os.ErrNotExist) {
			return modelSwitch{}
		}
		if err != nil {
			return modelSwitch{err: fmt.Errorf("read: %w", err)}
		}
		if legacy {
			err = json.Unmarshal(raw, &record)
		} else {
			var file modelSwitchStateFile
			if err = json.Unmarshal(raw, &file); err == nil && file.ModelSwitch != nil {
				record = *file.ModelSwitch
			}
		}
		if err == nil {
			break
		}
		err = fmt.Errorf("parse %q: %w", clipForWarn(strings.TrimSpace(string(raw))), err)
	}
	if err != nil {
		return modelSwitch{err: err}
	}
	if a := record.Active; a != nil {
		if a.Model == nil || *a.Model == "" || a.From == nil || *a.From == "" {
			return modelSwitch{err: errors.New("active switch without a model and a from")}
		}
		out := modelSwitch{kind: modelSwitchActive, model: *a.Model, from: *a.From, took: a.Took != nil && *a.Took}
		if a.Answered != nil {
			out.answered = *a.Answered
		}
		return out
	}
	if p := record.Pending; p != nil {
		if p.Model == nil || *p.Model == "" {
			return modelSwitch{err: errors.New("pending switch without a model")}
		}
		out := modelSwitch{kind: modelSwitchPending, model: *p.Model}
		if p.From != nil {
			out.from = *p.From
		}
		return out
	}
	return modelSwitch{}
}

// sessionModelSwitch reads the plugin's file for the payload's session. No
// session id names no file: no switch. Every failure goes to warn, one line
// naming the path and the cause, and the line shows Claude Code's model.
func sessionModelSwitch(runtime Runtime, data input) modelSwitch {
	sessionID := sessionIDOf(data.SessionID, data.TranscriptPath)
	if sessionID == "" {
		return modelSwitch{}
	}
	path, legacy, err := paths.ForwardCompactionStateFile(runtime.Home, sessionID)
	if err != nil {
		fmt.Fprintf(runtime.Warn, "statusline: model switch: %v (model shows Claude Code's)\n", err)
		return modelSwitch{}
	}
	if path == "" {
		return modelSwitch{}
	}
	state := parseModelSwitch(path, legacy, func(path string) ([]byte, error) {
		return readCapped(path, forwardCompactionStateMaxBytes)
	})
	if state.err != nil {
		fmt.Fprintf(runtime.Warn, "statusline: model switch %s (model shows Claude Code's): %v\n", path, state.err)
		return modelSwitch{}
	}
	return state
}

var (
	modelBracketMarker = regexp.MustCompile(`\[[^\]]*\]$`)
	modelSnapshotDate  = regexp.MustCompile(`-\d{8}$`)
)

// sameModelID is the plugin's sameModel (src/model-switch.ts): two ids name one
// model when they are equal once a trailing bracketed marker such as [1m] and a
// -YYYYMMDD snapshot date are dropped. It stays apart from
// canonicalContextModel, the context catalog's key, which keeps the date and
// drops -fast.
func sameModelID(a, b string) bool {
	bare := func(id string) string {
		return modelSnapshotDate.ReplaceAllString(modelBracketMarker.ReplaceAllString(strings.TrimSpace(id), ""), "")
	}
	return bare(a) == bare(b)
}

// applyModelSwitch is the one door for the model the line shows. A switch
// counts only while Claude Code's id still names the switch's from (the user
// picking another model voids it). An active switch that took shows the
// answering model: its id, so the gauge and the window follow, or, in a file
// without one, the switch's name alone. A pending switch (from absent or
// Claude Code's model) and an active one not yet answered leave Claude Code's
// model and append the target.
func applyModelSwitch(data *input, state modelSwitch) {
	if data.Model.ID == "" {
		return
	}
	switch state.kind {
	case modelSwitchActive:
		if !sameModelID(data.Model.ID, state.from) {
			return
		}
		if !state.took {
			data.switchTo = modelLabel(state.model)
			return
		}
		if state.answered != "" {
			data.Model.ID = state.answered
			data.Model.DisplayName = modelLabel(state.answered)
			return
		}
		data.Model.DisplayName = modelLabel(state.model)
	case modelSwitchPending:
		if state.from == "" || sameModelID(data.Model.ID, state.from) {
			data.switchTo = modelLabel(state.model)
		}
	}
}
