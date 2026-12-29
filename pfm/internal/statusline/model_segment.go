package statusline

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"syscall"

	"github.com/rezzminator/professor/pfm/internal/cachedline"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/modelglyph"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// modelSegment is the main line's model block: the model's symbol and name,
// then the effort joined by a muted "·". Missing effort remains explicitly
// unknown. Without words a level with a bar is the bar alone: the same level in
// fewer cells.
func modelSegment(data input, state thinkingHarderState, words bool) string {
	return cModel + modelglyph.Symbol(
		data.Model.DisplayName,
	) + " " + data.Model.DisplayName + reset + switchSuffix(data) + effortSuffix(
		data, state, words,
	)
}

// switchSuffix is the model switch on its way after the model's name,
// "→ Sonnet" with a muted arrow; none when no switch is waiting.
func switchSuffix(data input) string {
	if data.switchTo == "" {
		return ""
	}
	return cMuted + " →" + reset + cModel + " " + data.switchTo + reset
}

// effortSuffix shows the level the request goes at. thinking-harder
// rewrites each request's effort, so while its live keeper holds a level, that
// level shows, marked "requested" whatever the mode. Off, no level, no file or
// no live keeper reads as if the plugin were not installed: the payload's level
// alone. Only a state file that cannot be trusted adds a word, ERR.
func effortSuffix(data input, state thinkingHarderState, words bool) string {
	joint := cMuted + "·" + reset
	plain := modelglyph.EffortLabel(data.Effort.Level)
	if plain == "" {
		plain = "effort unknown"
	}
	switch {
	case state.err != nil:
		return joint + cBad + plain + " · ERR" + reset
	case state.found && state.mode != "off" && state.level != "":
		return joint + paintedEffort(state.level, cEffort, words) + " · requested" + reset
	}
	label := paintedEffort(data.Effort.Level, cEffort, words)
	if label == "" {
		label = cEffort + plain
	}
	return joint + label + reset
}

// paintedEffort is a level's filled-only bar in the level's own colour
// (effortBarColors), then the level word in ambient, the colour the segment
// wears. A level outside the five has no bar and no level colour, and no level
// is "". Without words a level with a bar is its bar alone. The caller closes
// the segment with reset.
func paintedEffort(level, ambient string, words bool) string {
	name, bar := modelglyph.EffortBar(level)
	if bar == "" {
		if name == "" {
			return ""
		}
		return ambient + modelglyph.EffortLabel(level)
	}
	if !words {
		return effortBarColors[name] + bar + reset + ambient
	}
	return effortBarColors[name] + bar + reset + ambient + " " + name
}

// thinkingHarderModes lists the state file's modes.
var thinkingHarderModes = map[string]bool{
	"auto": true, "model": true, "pin": true, "off": true,
}

// thinkingHarderStateVersion is the state file's `version` this reader knows.
const thinkingHarderStateVersion = 4

// thinkingHarderStateMaxBytes caps a read: the file is one short JSON line.
const thinkingHarderStateMaxBytes = 64 << 10

// thinkingHarderState is what the session's thinking-harder state file says: found
// with a valid mode and level ("" for null), or err for a file that exists or
// could not be looked for and cannot be read or says nothing valid. No file and
// a valid line no live keeper vouches for are both the zero state: no plugin.
type thinkingHarderState struct {
	found       bool
	mode, level string
	err         error
}

// sessionThinkingHarder reads the thinking-harder state file of the payload's session.
// No session id names no file: the absent state. Every failure goes to warn,
// one line naming the path and the cause.
func sessionThinkingHarder(runtime Runtime, data input) thinkingHarderState {
	sessionID := cachedline.SessionID(data.SessionID, data.TranscriptPath)
	if sessionID == "" {
		return thinkingHarderState{}
	}
	path, err := paths.ThinkingHarderStateFile(runtime.pathsEnv(), runtime.Home, sessionID)
	state := thinkingHarderState{err: err}
	if err == nil {
		state = parseThinkingHarderState(
			path,
			readThinkingHarderCapped,
			keeperProbe(gather.NewProcFS(runtime.ProcRoot), gather.ProcessAlive),
		)
	}
	switch {
	case state.err == nil:
	case path == "":
		// No path was found: the cause names the state file itself.
		fmt.Fprintf(runtime.Warn, "statusline: %v (effort shows ERR)\n", state.err)
	default:
		fmt.Fprintf(runtime.Warn, "statusline: thinking-harder state %s (effort shows ERR): %v\n", path, state.err)
	}
	return state
}

// thinkingHarderRecord is the state file's line (the plugin's stateText); reason
// and updatedAt are not shown.
type thinkingHarderRecord struct {
	Version int     `json:"version"`
	Mode    string  `json:"mode"`
	Level   *string `json:"level"`
	// Keeper is the pid of the plugin's keeper process, 0 when none vouches
	// for the line; kept raw so a non-integer is refused, never truncated.
	Keeper *json.RawMessage `json:"keeper"`
}

// parseThinkingHarderState reads and validates the state file at path. The plugin
// rewrites it in place, so a read that does not parse is read once more before
// the file counts as broken.
func parseThinkingHarderState(
	path string,
	read func(string) ([]byte, error),
	isKeeper func(pid int) (bool, error),
) thinkingHarderState {
	var record thinkingHarderRecord
	var err error
	for attempt := 0; attempt < 2; attempt++ {
		record = thinkingHarderRecord{}
		var raw []byte
		raw, err = read(path)
		if errors.Is(err, os.ErrNotExist) {
			return thinkingHarderState{}
		}
		if err != nil {
			return thinkingHarderState{err: fmt.Errorf("read: %w", err)}
		}
		if err = json.Unmarshal(raw, &record); err == nil {
			break
		}
		err = fmt.Errorf("parse %q: %w", clipForWarn(string(bytes.TrimSpace(raw))), err)
	}
	if err != nil {
		return thinkingHarderState{err: err}
	}
	// The keeper vouches before the line is judged: a line left by a gone or
	// retired producer (an older version among them, one that wrote no keeper
	// at all) reads as absent.
	if record.Keeper == nil {
		return thinkingHarderState{}
	}
	keeper, err := strconv.ParseInt(string(*record.Keeper), 10, 32)
	if err != nil || keeper < 0 {
		return thinkingHarderState{err: fmt.Errorf("keeper %q is no pid", clipForWarn(string(*record.Keeper)))}
	}
	if keeper == 0 {
		return thinkingHarderState{}
	}
	live, err := isKeeper(int(keeper))
	if err != nil {
		return thinkingHarderState{err: err}
	}
	if !live {
		return thinkingHarderState{}
	}
	if record.Version != thinkingHarderStateVersion {
		return thinkingHarderState{err: fmt.Errorf("version %d, want %d", record.Version, thinkingHarderStateVersion)}
	}
	if !thinkingHarderModes[record.Mode] {
		return thinkingHarderState{err: fmt.Errorf("unknown mode %q", record.Mode)}
	}
	// A level word outside the five (a newer plugin's) shows as the raw word,
	// marked requested, never as ERR.
	level := ""
	if record.Level != nil {
		level = *record.Level
	}
	if level == "" && (record.Mode == "model" || record.Mode == "pin") {
		return thinkingHarderState{err: fmt.Errorf("mode %s without a level", record.Mode)}
	}
	return thinkingHarderState{found: true, mode: record.Mode, level: level}
}

// keeperMark is the last argv element of thinking-harder's keeper process (the
// plugin's src/state.ts KEEPER_MARK).
const keeperMark = "thinking-harder-keeper"

// keeperProbe answers whether pid is a live thinking-harder keeper: no such
// process, a zombie, another user's process (the keeper runs as the status
// line's own user) or a process without keeperMark in its argv is not one; a
// probe or read that fails any other way is an error, never an answer. alive is
// gather.ProcessAlive outside the tests.
func keeperProbe(proc gather.ProcFS, alive func(pid int) (bool, error)) func(int) (bool, error) {
	return func(pid int) (bool, error) {
		live, err := alive(pid)
		if err != nil {
			return false, fmt.Errorf("probe keeper %d: %w", pid, err)
		}
		if !live {
			return false, nil
		}
		ours, err := processOurs(proc, alive, pid)
		if err != nil {
			return false, fmt.Errorf("inspect keeper %d: %w", pid, err)
		}
		if !ours {
			return false, nil
		}
		argv, err := proc.Cmdline(pid)
		if err == nil {
			return slices.Contains(argv, keeperMark), nil
		}
		if processGone(alive, pid) {
			return false, nil // it ended between the probe and the read
		}
		return false, fmt.Errorf("read keeper %d argv: %w", pid, err)
	}
}

// processOurs answers whether the live pid is a running process of the status
// line's own user, as the keeper and Claude both are: a zombie or another
// user's process is not. A failed identity read is an error unless the process
// ended meanwhile; a ProcFS without identity metadata answers yes.
func processOurs(proc gather.ProcFS, alive func(int) (bool, error), pid int) (bool, error) {
	identities, ok := proc.(gather.ProcIdentity)
	if !ok {
		return true, nil
	}
	who, err := identities.ProcessIdentity(pid)
	if err != nil {
		if processGone(alive, pid) {
			return false, nil
		}
		return false, err
	}
	return !who.Zombie && who.EffectiveUID == uint32(os.Geteuid()), nil
}

// processGone re-probes pid after a failed read: true only when alive proves it
// ended, so a probe that cannot tell keeps the read's error.
func processGone(alive func(int) (bool, error), pid int) bool {
	live, err := alive(pid)
	return err == nil && !live
}

// readThinkingHarderCapped is readCapped at thinkingHarderStateMaxBytes, the read the
// thinking-harder and keepwarm state files take.
func readThinkingHarderCapped(path string) ([]byte, error) {
	return readCapped(path, thinkingHarderStateMaxBytes)
}

// readCapped reads a regular file of at most maxBytes. It opens
// without blocking and refuses anything else, so a pipe at the path is an
// error, never a render waiting on a writer.
func readCapped(path string, maxBytes int) ([]byte, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = fmt.Errorf("not a regular file (%s)", info.Mode().Type())
	}
	if err != nil {
		if closeErr := file.Close(); closeErr != nil {
			err = errors.Join(err, closeErr)
		}
		return nil, err
	}
	raw, err := io.ReadAll(io.LimitReader(file, int64(maxBytes)+1))
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return nil, err
	}
	if len(raw) > maxBytes {
		return nil, fmt.Errorf("larger than %d bytes", maxBytes)
	}
	return raw, nil
}

// clipForWarn shortens a torn file's text for a warn line.
func clipForWarn(text string) string {
	if runes := []rune(text); len(runes) > 80 {
		return string(runes[:80]) + "…"
	}
	return text
}
