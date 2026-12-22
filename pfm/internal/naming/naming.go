package naming

import (
	"fmt"
	"path/filepath"
	"strings"
	"unicode"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// KillPrefix is the label prefix that kills a chat from the default listing.
// Renaming a chat to "_KILL worker 3" is a kill anyone can write from inside
// the chat itself, with no store row and no picker keystroke — and renaming it
// back is the unkill. The match is case-insensitive so "_kill" works too.
const (
	KillPrefix = "_KILL"
	// legacy label prefix, read-compat only.
	legacyKillPrefix = "_HIDE"
)

// SeatPrefix is reserved for exact durable seat handles, never display labels.
const SeatPrefix = "seat:"

// ReservedLabel reports a label that would occupy the durable-handle namespace.
func ReservedLabel(label string) bool {
	head := strings.TrimLeftFunc(label, unicode.IsSpace)
	// Lowering maps rune to rune, so only the first runes can decide the
	// prefix: a long first prompt is never lowered whole.
	runes := 0
	for index := range head {
		if runes == len(SeatPrefix) {
			head = head[:index]
			break
		}
		runes++
	}
	return strings.HasPrefix(strings.ToLower(head), SeatPrefix)
}

// ValidateLabel refuses reserved labels before any naming side effect.
func ValidateLabel(label string) error {
	if ReservedLabel(label) {
		return fmt.Errorf("label %q is reserved for durable seat handles", label)
	}
	return nil
}

// KillPrefixes lists every label prefix LabelKilled honours, KillPrefix
// first.
func KillPrefixes() []string {
	return []string{KillPrefix, legacyKillPrefix}
}

// LabelKilled reports whether a display name carries any of KillPrefixes.
func LabelKilled(name string) bool {
	for _, prefix := range KillPrefixes() {
		if len(name) >= len(prefix) && strings.EqualFold(name[:len(prefix)], prefix) {
			return true
		}
	}
	return false
}

// CodexThread is the naming-relevant half of one Codex rollout row. The
// package takes this instead of store.Rollout so that store — which must
// answer the same "is this label killed" question about a lineage before it
// spends a candidate slot on it — can depend on naming rather than the
// reverse.
type CodexThread struct {
	ID           string
	SessionID    string
	ParentThread string
	Path         string
	FirstPrompt  string
}

// CodexName is a Codex thread's indexed name and whether a user chose it
// (a thread or session_index name) rather than its first prompt.
type CodexName struct {
	Name string
	User bool
}

// CodexNameIndex builds the two lookups a live Codex pane can be named
// through: by the rollout file it holds, and by the thread id it was
// identified by. A resumed or paginated session writes no rollout file and has
// only the second, so the id index also carries every thread the Codex session
// index names but no rollout row covers.
func CodexNameIndex(
	threads []CodexThread,
	cxNames map[string]string,
) (byPath, byID map[string]CodexName) {
	byPath = make(map[string]CodexName, len(threads))
	byID = make(map[string]CodexName, len(threads)+len(cxNames))
	for _, thread := range threads {
		// A lineage name is the user's; the first-prompt fallback is not.
		name := CodexName{Name: CxName(thread.ID, thread.SessionID, thread.ParentThread, cxNames, ""), User: true}
		if name.Name == "" {
			name = CodexName{Name: CxName("", "", "", nil, thread.FirstPrompt)}
		}
		byPath[filepath.Clean(thread.Path)] = name
		if name.Name != "" {
			byID[thread.ID] = name
		}
	}
	for id := range cxNames {
		if byID[id].Name != "" {
			continue
		}
		if name := CxName(id, "", "", cxNames, ""); name != "" {
			byID[id] = CodexName{Name: name, User: true}
		}
	}
	return byPath, byID
}

// DisplayName applies transcript naming precedence. The caller supplies the
// last custom title, last AI title, and first real prompt found by the indexer.
func DisplayName(customTitle, aiTitle, firstPrompt string) string {
	for _, label := range []string{customTitle, aiTitle, firstPrompt} {
		if label != "" && !ReservedLabel(label) {
			return label
		}
	}
	return ""
}

// Unnamed is the name a live row gets when every naming source is empty. It
// is a sentinel, not a name: a renderer shows it, but nothing may address a
// chat by it — two unnamed chats are not one chat.
const Unnamed = "(unnamed)"

// PlaceholderWindow is the tmux window name pfm gives a seat launched without
// a name; like an engine's short name, it names no chat.
const PlaceholderWindow = "chat"

// LiveFallback applies the live-row naming chain. Claude sockets own a
// generated tmux session name, so their meaningful live fallbacks are the
// window name pfm launched the seat under (a `pfm chat branch` fork has no
// transcript, so no indexed name, until its first prompt), then the pane
// title; other socket types use their tmux session name.
func LiveFallback(
	indexed string,
	windowName string,
	paneTitle string,
	sessionName string,
	lastPrompt string,
	isCCSock bool,
) string {
	if indexed != "" {
		return indexed
	}
	if isCCSock {
		if launchWindowName(windowName, sessionName) {
			return windowName
		}
		if paneTitle != "" && paneTitle != "Claude Code" {
			return paneTitle
		}
	} else if sessionName != "" {
		return sessionName
	}
	if lastPrompt != "" {
		return lastPrompt
	}
	return Unnamed
}

// StandIn reports a label that names no chat: empty, Unnamed, or the window name
// a seat launched without one wears (PlaceholderWindow, an engine's short name).
func StandIn(label string) bool {
	if label == "" || label == Unnamed || label == PlaceholderWindow {
		return true
	}
	for _, id := range pfmengine.All() {
		if descriptor, err := pfmengine.Lookup(id); err == nil && descriptor.Short == label {
			return true
		}
	}
	return false
}

// launchWindowName reports whether a window name is one a seat was launched
// under: no StandIn and not the generated session name.
func launchWindowName(windowName, sessionName string) bool {
	return !StandIn(windowName) && windowName != sessionName
}

// IsJunkPrompt reports whether prompt starts with one of the injected-record
// prefixes matched by ^(<[a-z]|Caveat:|\[Request|# AGENTS\.md instructions) — the last
// is the AGENTS.md block a Codex rollout records as a user message.
func IsJunkPrompt(prompt string) bool {
	if strings.HasPrefix(prompt, "Caveat:") || strings.HasPrefix(prompt, "[Request") ||
		strings.HasPrefix(prompt, "# AGENTS.md instructions") {
		return true
	}
	return len(prompt) >= 2 &&
		prompt[0] == '<' &&
		prompt[1] >= 'a' &&
		prompt[1] <= 'z'
}

// CxName follows Codex thread lineage before falling back to the first user
// message. It is the only naming function that clips its result.
func CxName(
	ownID string,
	sessionID string,
	parentThread string,
	names map[string]string,
	firstUserMessage string,
) string {
	for _, id := range []string{ownID, sessionID, parentThread} {
		if id == "" {
			continue
		}
		if name := names[id]; name != "" && !ReservedLabel(name) {
			return ClipRunes(SquashTabsAndNewlines(name), 60)
		}
	}
	if ReservedLabel(firstUserMessage) {
		return ""
	}
	return ClipRunes(SquashTabsAndNewlines(firstUserMessage), 60)
}

// CodexRowName is the name one Codex conversation is listed under, given its
// newest lineage member and the lineage root.
//
// The newest member's own one-hop walk (own → session → parent) wins first: a
// rename ON the live conversation must outrank an older name upstream of it.
// Only when THAT walk finds nothing does the true lineage root get a look — a
// ≥3-hop chain named only at its root sits beyond the one-hop walk's reach
// (newest's own SessionID reaches only its immediate parent, never further),
// so without this fallback such a chain fell all the way to the newest
// member's first prompt. The first call passes "" instead of firstPrompt so an
// empty result unambiguously means "nothing named", not "fell back to the
// prompt already" — that fallback belongs to the SECOND call only.
//
// compose (the row it displays) and store (the candidate it spends a cached
// first-frame slot on) must agree about this name to the byte, so both call
// this one function rather than each walking the lineage themselves.
func CodexRowName(
	newestID, sessionID, parentThread, rootID, firstPrompt string,
	names map[string]string,
) string {
	name := CxName(newestID, sessionID, parentThread, names, "")
	if name == "" {
		name = CxName(rootID, "", "", names, firstPrompt)
	}
	return name
}

// LaunchNameRunes caps a launch name. A launch name rides argv — ps,
// /proc/{pid}/cmdline — and Linux caps one argument at 128 KiB, so a label that
// fell back to a pasted first prompt is clipped rather than failing the exec.
const LaunchNameRunes = 120

// LaunchName is the one normalizer between a chat's pfm label and the
// --name Claude is launched with: every whitespace run collapses to one space,
// every other control rune (NUL included) is dropped, and the result is
// trimmed and clipped to LaunchNameRunes. An empty label and the Unnamed
// sentinel return "" — nothing to name. A _KILL / _HIDE label passes through
// verbatim: the kill marker is the chat's real label, and Claude records the
// name it is given, so a stripped name written back would un-kill the chat.
func LaunchName(label string) string {
	var cleaned strings.Builder
	cleaned.Grow(len(label))
	inSpace := false
	for _, r := range label {
		switch {
		case unicode.IsSpace(r):
			if !inSpace {
				cleaned.WriteByte(' ')
				inSpace = true
			}
		case unicode.IsControl(r):
		default:
			cleaned.WriteRune(r)
			inSpace = false
		}
	}
	name := strings.TrimSpace(cleaned.String())
	if name == "" || name == Unnamed || ReservedLabel(name) {
		return ""
	}
	return strings.TrimSpace(ClipRunes(name, LaunchNameRunes))
}

// ClipRunes returns at most limit runes without splitting UTF-8.
func ClipRunes(value string, limit int) string {
	count := 0
	for index := range value {
		if count == limit {
			return value[:index]
		}
		count++
	}
	return value
}

// SquashTabsAndNewlines turns each run of tabs and newlines into one space,
// the form a prompt or a name takes on one listed row.
func SquashTabsAndNewlines(value string) string {
	first := strings.IndexAny(value, "\t\n")
	if first < 0 {
		return value
	}

	var flattened strings.Builder
	flattened.Grow(len(value))
	flattened.WriteString(value[:first])
	inRun := false
	for index := first; index < len(value); index++ {
		switch value[index] {
		case '\t', '\n':
			if !inRun {
				flattened.WriteByte(' ')
				inRun = true
			}
		default:
			flattened.WriteByte(value[index])
			inRun = false
		}
	}
	return flattened.String()
}
