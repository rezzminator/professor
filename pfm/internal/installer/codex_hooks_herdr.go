package installer

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/rezzminator/professor/pfm/internal/cmdparse"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// codexHerdrTimeoutSeconds bounds a Herdr reporter handler. Codex runs a
// handler synchronously (it does not run `async` handlers), so the cap keeps
// a stuck reporter from holding a turn; it outlasts the reporter's own
// deadline, so a reporter out of time logs its error before Codex kills it,
// and the entry always exits 0.
const codexHerdrTimeoutSeconds = int(herdr.EngineKillTimeout / time.Second)

// codexHerdrCappedTimeoutSeconds is the most Codex allows a SessionEnd or
// Interrupt handler (codex-rs hooks discovery.rs SESSION_END_MAX_TIMEOUT_SEC);
// over it Codex warns at load, which `pfm doctor` reads as an unreadable
// hooks.json.
const codexHerdrCappedTimeoutSeconds = 3

// codexHerdrHookRows maps each Codex hook event to the reporter verb it runs.
// Codex's SessionEnd releases the pane when the chat exits: Herdr's idle-shell
// net does not release a quit Codex chat. Codex's Interrupt (an Esc at an
// approval, which denies it, or an aborted turn) fires no Stop, so it reports
// idle: the pane leaves blocked at once.
var codexHerdrHookRows = []struct {
	event   string
	verb    herdr.Event
	timeout int
}{
	{"SessionStart", herdr.EventStart, codexHerdrTimeoutSeconds},
	{"UserPromptSubmit", herdr.EventWorking, codexHerdrTimeoutSeconds},
	{"PostToolUse", herdr.EventWorking, codexHerdrTimeoutSeconds},
	{"PermissionRequest", herdr.EventBlocked, codexHerdrTimeoutSeconds},
	{"Stop", herdr.EventIdle, codexHerdrTimeoutSeconds},
	{"Interrupt", herdr.EventIdle, codexHerdrCappedTimeoutSeconds},
	{"SessionEnd", herdr.EventEnd, codexHerdrCappedTimeoutSeconds},
}

const codexCrosschatTimeoutSeconds = 10

// codexCrosschatEvents are the events crosschat records a Codex chat's life
// by, as its own plugin's hooks/codex-hooks.json lists them.
var codexCrosschatEvents = []string{"SessionStart", "UserPromptSubmit", "PermissionRequest", "Stop", "SessionEnd"}

// codexCrosschatHooks is crosschat's handler of each of its events. Codex keeps
// its own plugins, which pfm does not install into, so the handler runs the
// stable crosschat; a host without one records nothing and says nothing.
func codexCrosschatHooks(home string) []ExpectedHook {
	binary := cmdparse.Quote(paths.CrosschatBinary(paths.OSEnv{}, home))
	hooks := make([]ExpectedHook, 0, len(codexCrosschatEvents))
	for _, event := range codexCrosschatEvents {
		hooks = append(hooks, ExpectedHook{
			Target:  hookTargetCodex,
			Event:   event,
			Command: "[ ! -x " + binary + " ] || " + binary + " hook codex",
			Name:    chatEnginePlugin + "-" + event,
		})
	}
	return hooks
}

// codexEventHooks is every handler pfm writes by event alone, with the timeout
// codexEventTimeout gives it: the Herdr reporter's, then crosschat's.
func codexEventHooks(home string) []ExpectedHook {
	return append(codexHerdrHooks(home), codexCrosschatHooks(home)...)
}

// codexEventTimeout is the timeout of an event handler: its Herdr row's, or the
// ten seconds crosschat's own plugin gives its handlers, under Codex's cap.
func codexEventTimeout(hook ExpectedHook) int {
	for _, row := range codexHerdrHookRows {
		if row.event == hook.Event && (row.timeout == codexHerdrCappedTimeoutSeconds ||
			!strings.HasPrefix(hook.Name, chatEnginePlugin)) {
			return row.timeout
		}
	}
	return codexCrosschatTimeoutSeconds
}

// codexHerdrHooks is the Herdr reporter handler of every Codex hook event a
// pfm-wired hooks.json carries: no matcher (every SessionStart source, every
// tool), the `--engine codex` spelling of herdr.HookCommand.
func codexHerdrHooks(home string) []ExpectedHook {
	binary := home + "/.local/bin/pfm"
	hooks := make([]ExpectedHook, 0, len(codexHerdrHookRows))
	for _, row := range codexHerdrHookRows {
		hooks = append(hooks, ExpectedHook{
			Target:  hookTargetCodex,
			Event:   row.event,
			Command: herdr.HookCommand(binary, pfmengine.Codex, row.verb),
			Name:    "herdr-" + string(row.verb) + "-" + row.event,
		})
	}
	return hooks
}

// ensureCodexEventHooks appends every missing event handler to the document,
// sets each present one's timeout to its row's, and reports whether it wrote.
func ensureCodexEventHooks(document map[string]any, home string) bool {
	changed := false
	for _, hook := range codexEventHooks(home) {
		timeout := codexEventTimeout(hook)
		if ensureCodexHook(document, hook, timeout) {
			changed = true
		}
		if setCodexHookTimeout(document, hook, timeout) {
			changed = true
		}
	}
	return changed
}

// setCodexHookTimeout sets the timeout of every handler carrying the hook's
// command, in an entry of the hook's event whose matcher is the hook's, to
// timeoutSeconds, and reports whether one differed.
func setCodexHookTimeout(document map[string]any, hook ExpectedHook, timeoutSeconds int) bool {
	changed := false
	for _, handler := range codexHookHandlers(document, hook) {
		if !codexTimeoutIs(handler["timeout"], timeoutSeconds) {
			handler["timeout"] = timeoutSeconds
			changed = true
		}
	}
	return changed
}

// codexHookHandlers are the handlers carrying the hook's command, in an entry
// of the hook's event whose matcher is the hook's.
func codexHookHandlers(document map[string]any, hook ExpectedHook) []map[string]any {
	var found []map[string]any
	for _, entry := range hookEntries(document, hook.Event, false) {
		if matcher, _ := entry["matcher"].(string); matcher != hook.Matcher {
			continue
		}
		handlers, _ := entry["hooks"].([]any)
		for _, handlerValue := range handlers {
			handler, _ := handlerValue.(map[string]any)
			if command, _ := handler[configCommandKey].(string); command == hook.Command {
				found = append(found, handler)
			}
		}
	}
	return found
}

// codexTimeoutDrift is an installed event handler whose timeout is not the one
// pfm writes for its event.
type codexTimeoutDrift struct {
	hook ExpectedHook
	want int
	got  string
}

// codexEventTimeoutDrifts are the event handlers of the document whose
// timeout differs from codexEventTimeout, the writer's own: what `pfm install` would rewrite.
func codexEventTimeoutDrifts(document map[string]any, home string) []codexTimeoutDrift {
	var drifts []codexTimeoutDrift
	for _, hook := range codexEventHooks(home) {
		want := codexEventTimeout(hook)
		for _, handler := range codexHookHandlers(document, hook) {
			if value := handler["timeout"]; !codexTimeoutIs(value, want) {
				drifts = append(drifts, codexTimeoutDrift{hook: hook, want: want, got: codexTimeoutText(value)})
			}
		}
	}
	return drifts
}

// codexTimeoutText is a handler's timeout as hooks.json spells it, "absent"
// for none.
func codexTimeoutText(value any) string {
	switch value := value.(type) {
	case nil:
		return "absent"
	case json.Number:
		return value.String()
	case float64:
		return strconv.FormatFloat(value, 'f', -1, 64)
	case string:
		return strconv.Quote(value)
	}
	return fmt.Sprint(value)
}

// codexOwnedHookKey reports whether key is a hook pfm owns in a Codex
// hooks.json: the resume-unkill handler, an event handler or the engine guard.
func codexOwnedHookKey(key settingsHookKey, resumeUnkill ExpectedHook, home string) bool {
	if key.Event == resumeUnkill.Event && key.Matcher == resumeUnkill.Matcher && key.Command == resumeUnkill.Command {
		return true
	}
	for _, hook := range append(codexEventHooks(home), codexEngineGuardHook(home)) {
		if key.Event == hook.Event && key.Matcher == hook.Matcher && key.Command == hook.Command {
			return true
		}
	}
	return false
}

// codexTimeoutIs reports whether a handler's timeout is the number seconds: a
// decoded json.Number, or the int an install just set. A string, a fraction or
// an absent timeout is not, so it is rewritten.
func codexTimeoutIs(value any, seconds int) bool {
	switch value := value.(type) {
	case json.Number:
		return value.String() == strconv.Itoa(seconds)
	case int:
		return value == seconds
	case float64:
		return value == float64(seconds)
	}
	return false
}
