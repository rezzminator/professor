package call

import (
	"fmt"
	"strings"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/lazyregexp"
)

// StartHold is the dialog a fresh chat waits at for its human, and what clears it.
type StartHold struct{ Dialog, Cure string }

// codexDialogFooter is the key hint a Codex dialog ends with, which tells one from a numbered draft.
var codexDialogFooter = lazyregexp.MustCompile(
	`(?i)\benter( to)? (confirm|continue|select)|\besc( to)? (cancel|go back|back|skip)`,
)

// codexSignIn is the title row of Codex's sign-in screen, whose options no selector glyph marks.
const codexSignIn = "Choose how you want to use Codex."

// startHolds names the dialogs an engine opens a fresh chat with, by a text each draws, read from live
// codex-cli 0.177.4 and 0.180.0 and OpenCode 1.18.18 panes; Codex's older trust question and its update
// prompt from the binary's strings.
var startHolds = map[pfmengine.ID][]struct {
	drawn string
	hold  StartHold
}{
	pfmengine.Codex: {
		{"Hooks need review", StartHold{"Codex's hooks review", "decide there whether to trust the hooks"}},
		{"Trust this folder?", StartHold{"Codex's folder-trust dialog", "decide there whether to trust the folder"}},
		{
			"Do you trust the contents of this directory?",
			StartHold{"Codex's folder-trust dialog", "decide there whether to trust the folder"},
		},
		{"Update now", StartHold{"Codex's update prompt", "update or skip there"}},
	},
	pfmengine.OpenCode: {
		{"Connect a provider", StartHold{"OpenCode's provider sign-in", "connect a provider there"}},
	},
}

// CodexSignInShown reports whether Codex's sign-in screen is what the screen shows.
func CodexSignInShown(screen string) bool {
	return strings.Contains(screen, codexSignIn) && !ComposerRowShown(screen)
}

// StartHoldShown reads the dialog holding a fresh Codex or OpenCode chat off its visible screen
// (Engine.CaptureScreen's, OpenCode's box projected): only an open dialog counts, never its words above
// a composer. One it cannot name is still a hold, a Codex one quoted and only when a dialog's key hint
// ends the screen.
func StartHoldShown(engine pfmengine.ID, screen string) (StartHold, bool) {
	quoted := ""
	switch engine {
	case pfmengine.Codex:
		if CodexSignInShown(screen) {
			return StartHold{"Codex's sign-in screen", "sign in there"}, true
		}
		if quoted = SelectorLine(screen); quoted == "" {
			return StartHold{}, false
		}
		quoted = fmt.Sprintf(" (%q)", quoted)
	case pfmengine.OpenCode:
		if lastNonEmptyLines(screen, 1) != openCodeMenuRow {
			return StartHold{}, false
		}
	default: // Claude's dialogs are read by their own rule; no omp dialog has been read off a live pane
		return StartHold{}, false
	}
	for _, known := range startHolds[engine] {
		if strings.Contains(screen, known.drawn) {
			return known.hold, true
		}
	}
	if engine == pfmengine.Codex && !codexDialogFooter.MatchString(lastNonEmptyLines(screen, 1)) {
		return StartHold{}, false
	}
	name := pfmengine.MustLookup(engine).Name
	return StartHold{"an unnamed " + name + " dialog" + quoted, "answer the dialog there"}, true
}
