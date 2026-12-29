package chat

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/rezzminator/professor/pfm/internal/lazyregexp"
)

var namedKeys = map[string]bool{
	"Enter": true, "Escape": true, "Space": true, "Tab": true, "BTab": true,
	"BSpace": true, "Delete": true, "DC": true, "Insert": true, "IC": true,
	"Home": true, "End": true, "Up": true, "Down": true, "Left": true,
	"Right": true, "PageUp": true, "PPage": true, "PageDown": true,
	"NPage": true, "PgUp": true, "PgDn": true,
}

var (
	functionKey = lazyregexp.MustCompile(`^F([1-9]|1[012])$`)
	modifier    = lazyregexp.MustCompile(`^([CMS]-)+`)
)

// KeysDefaultDelay spaces consecutive keystrokes. A TUI still painting a
// frame drops a key that lands in the same millisecond as the one before it —
// the failure that leaves a delivered prompt sitting unsent in the composer —
// so the default gap is wide enough for a redraw.
const KeysDefaultDelay = 120 * time.Millisecond

// KeysRequest is one keys verb call: what to press on a resolved seat and how.
type KeysRequest struct {
	Keys []string
	// Literal types each entry as text instead of pressing it as a key name.
	Literal bool
	// Delay is the pause between consecutive keys; zero or less sends them back to back.
	Delay time.Duration
	// Capture reads the visible screen once the keys land and the pane settles.
	Capture bool
}

// KeysSent is what landed: the count of keys sent and, with Capture, the screen.
type KeysSent struct {
	Count  int
	Screen string
}

// KeyValid reports whether key satisfies the tmux key-name contract the chat
// keys verb and its MCP tool validate against. Unknown names must be rejected
// by callers before a key is sent.
func KeyValid(key string) bool {
	if key == "" {
		return false
	}
	base := modifier.ReplaceAllString(key, "")
	if base == "" {
		return false
	}
	if base != key && len([]rune(base)) == 1 {
		return true
	}
	return namedKeys[base] || functionKey.MatchString(base)
}

// KeyNames returns the stable refusal-message suffix every keys door uses.
func KeyNames() string {
	names := make([]string, 0, len(namedKeys))
	for name := range namedKeys {
		names = append(names, name)
	}
	sort.Strings(names)
	return strings.Join(names, " ") + " F1-F12, each optionally prefixed C- M- S-"
}

// Validate refuses words tmux would otherwise type as literal text,
// a literal request having no names to refuse. Callers run it at data entry,
// before any chat is asked for.
func (request KeysRequest) Validate() error {
	if len(request.Keys) == 0 {
		return errors.New("keys must contain at least one key")
	}
	if request.Literal {
		return nil
	}
	for _, key := range request.Keys {
		if !KeyValid(key) {
			return fmt.Errorf(
				"%q is not a tmux key — tmux would type it as text; send it literal (--literal, MCP literal=true) to mean that, or use one of: %s",
				key,
				KeyNames(),
			)
		}
	}
	return nil
}
