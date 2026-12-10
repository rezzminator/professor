package themesync

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
)

// vscodePickFile is vscode-pick.json, written by the extension (native.js
// picked) right before it runs `pfm theme use {value}`: the VS Code settings
// scope ("global", or "workspace:{target}" of a Remote-SSH window) whose Color
// Theme pick that run is. The extension reads it back as the contract's pick:
// only that scope's windows paint the generation it makes. A `pfm theme use`
// no window picked writes it with no scope (markVSCodeUse): every window
// follows, even a theme already in force by a window's pick.
const vscodePickFile = "vscode-pick.json"

type vscodePick struct {
	Value string `json:"value"`
	Scope string `json:"scope"`
}

// takeVSCodePick settles the generation's pick at a converge. A pending pick
// naming the theme in force is consumed into state.VSCodePick, and makes a new
// generation itself when its scope differs from the one in force (another
// window, or a typed use, picked the theme already in force); a
// generation that moves for any other cause consumes a stale pick and names no
// window. A pick for another theme waits while nothing moves: its `pfm theme
// use` has not written the accounts yet. It reports whether it bumped the
// generation; an unreadable pick names no window and says so on the claude row.
func (s *session) takeVSCodePick(value string, changed bool) bool {
	path := filepath.Join(s.store.dir, vscodePickFile)
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		if changed {
			s.state.VSCodePick = ""
		}
		return false
	}
	var pick vscodePick
	if err == nil {
		err = json.Unmarshal(raw, &pick)
	}
	if err != nil {
		s.source.Detail += " · " + vscodePickFile + " unreadable, every VS Code window follows: " + err.Error()
		pick = vscodePick{}
	}
	picked := pick.Value != "" && pick.Value == value
	repick := picked && !changed && pick.Scope != s.state.VSCodePick
	if !picked && !changed {
		return false
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		s.source.Detail += " · " + err.Error()
	}
	s.state.VSCodePick = ""
	if picked {
		s.state.VSCodePick = pick.Scope
	}
	if repick {
		// A re-pick moves no source and no appearance: no flip to time.
		s.state.Generation++
		s.origin = nil
	}
	return repick
}

// vscodeContractNow is the contract in force: the render of the state's
// theme, named by the pick that made its generation.
func (s *session) vscodeContractNow() vscodeContract {
	contract := s.theme().vscodeContract(s.state.Appearance, s.state.Generation)
	contract.Pick = s.state.VSCodePick
	return contract
}

// markVSCodeUse is UseTheme's half of the pick: a `pfm theme use {value}` run
// while no pick of value is pending (the extension writes its own first) is
// no window's, so it records value with no scope, and the converge after it
// makes a new generation every window paints when another window's pick put
// value in force. A state dir never created holds no pick to clear.
func markVSCodeUse(stateDir, value string) error {
	path := filepath.Join(stateDir, vscodePickFile)
	raw, err := os.ReadFile(path)
	switch {
	case err == nil:
		var pending vscodePick
		if json.Unmarshal(raw, &pending) == nil && pending.Value == value {
			return nil
		}
	case !errors.Is(err, os.ErrNotExist):
		return fmt.Errorf("themesync: read %s: %w", path, err)
	default:
		if _, err := os.Stat(stateDir); errors.Is(err, os.ErrNotExist) {
			return nil
		}
	}
	content, err := json.Marshal(vscodePick{Value: value})
	if err != nil {
		return fmt.Errorf("themesync: encode %s: %w", vscodePickFile, err)
	}
	if err := atomicfile.Write(path, content, 0o600); err != nil {
		return fmt.Errorf("themesync: write %s: %w", path, err)
	}
	return nil
}
