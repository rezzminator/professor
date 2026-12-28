package mockengine

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/codexmeta"
)

func codexPaneFixture(t *testing.T) (*fixture, *tui) {
	t.Helper()
	fix := newFixture(t)
	fix.write(Scenario{SessionID: fixtureThread, Pane: codexShapes})
	session := fix.codex()
	return fix, session
}

// An /exit typed while a turn runs ends the engine at once, the turn unfinished.
func TestClaudeExitsInTheMiddleOfATurn(t *testing.T) {
	fix := newFixture(t)
	session := fix.claude("--session-id", fixtureSession)
	session.typeLine(`work mock-engine: {"type":"turn","busy_ms":60000,"reply":"unsaid"}`)
	session.see("✻ Thinking…")
	session.typeLine("/exit")
	session.wantExit(0)
	if frame := session.out.frame(); strings.Contains(frame, "⏺ unsaid") {
		t.Fatalf("the turn ended before the engine left:\n%s", frame)
	}
}

func TestPaneCodexIdleComposer(t *testing.T) {
	_, session := codexPaneFixture(t)
	session.waitFrame("idle Codex composer with nearby footer", codexComposerFrame)
	session.typeRaw("typed draft")
	session.waitFrame("typed draft", func(frame string) bool {
		return strings.Contains(frame, "› typed draft") && !strings.Contains(frame, "Ask Codex to do anything")
	})
	session.typeRaw(strings.Repeat("\x7f", len("typed draft")))
	session.quit()
	session.out.mu.Lock()
	output := session.out.buf.String()
	session.out.mu.Unlock()
	if !strings.Contains(output, "\x1b[?1049h") || !strings.HasSuffix(output, "\x1b[?1049l") {
		t.Fatalf("Codex did not enter and leave tmux's alternate screen: %q", output)
	}
}

func TestPaneCodexRenameOffer(t *testing.T) {
	_, session := codexPaneFixture(t)
	draft := ""
	for _, letter := range "/rename" {
		draft += string(letter)
		session.typeRaw(string(letter))
		session.waitFrame("rename offer", func(frame string) bool {
			return strings.Contains(frame, "› "+draft+"\r\n") && strings.Contains(frame, "rename the current thread")
		})
	}
	session.typeRaw(" extra")
	session.waitFrame("ordinary typed draft", func(frame string) bool {
		return strings.Contains(frame, "› /rename extra") && !strings.Contains(frame, "rename the current thread")
	})
}

func openCodexRename(t *testing.T, session *tui) {
	t.Helper()
	session.typeLine("/rename")
	session.waitFrame("rename dialog", func(frame string) bool {
		return strings.Contains(frame, "Rename thread") && strings.Contains(frame, "Type a name and press Enter") &&
			strings.Contains(frame, "Press enter to confirm or esc to go back") &&
			!strings.Contains(
				frame,
				"Ask Codex to do anything",
			) && !strings.Contains(frame, "rename the current thread")
	})
}

func TestPaneCodexRenameDialog(t *testing.T) {
	_, session := codexPaneFixture(t)
	openCodexRename(t, session)
	session.typeRaw("draft name")
	session.see("› draft name")
}

func TestPaneCodexRenameConfirm(t *testing.T) {
	fix, session := codexPaneFixture(t)
	openCodexRename(t, session)
	session.typeRaw("discard" + strings.Repeat("\x7f", 80) + "  orbit worker  \r")
	session.waitFrame("named composer", func(frame string) bool {
		return codexComposerFrame(frame) && strings.Contains(frame, "orbit worker · ") &&
			!strings.Contains(frame, "Rename thread")
	})
	rows := strings.Split(
		strings.TrimSpace(readFile(t, filepath.Join(fix.codexHome, codexmeta.SessionIndexFile))),
		"\n",
	)
	if len(rows) != 1 {
		t.Fatalf("rename wrote %d session index rows, want one", len(rows))
	}
	var entry codexmeta.SessionIndexEntry
	if err := json.Unmarshal([]byte(rows[0]), &entry); err != nil {
		t.Fatal(err)
	}
	if _, err := time.Parse(time.RFC3339Nano, entry.UpdatedAt); err != nil ||
		entry.ID != fixtureThread || entry.ThreadName != "orbit worker" {
		t.Fatalf("rename entry = %+v, timestamp error=%v", entry, err)
	}
}

func TestPaneCodexRenameEmptyName(t *testing.T) {
	fix, session := codexPaneFixture(t)
	openCodexRename(t, session)
	session.typeRaw("  \r")
	session.waitFrame("empty-name refusal in the dialog", func(frame string) bool {
		return strings.Contains(frame, "Thread name cannot be empty.") && strings.Contains(frame, "Rename thread") &&
			!codexComposerFrame(frame)
	})
	wantAbsent(t, "empty name wrote a rename row", filepath.Join(fix.codexHome, codexmeta.SessionIndexFile))
}

func TestPaneCodexRenameEscape(t *testing.T) {
	fix, session := codexPaneFixture(t)
	openCodexRename(t, session)
	session.typeRaw("unused\x1b")
	session.waitFrame("composer after Escape", func(frame string) bool {
		return codexComposerFrame(frame) && !strings.Contains(frame, "Rename thread")
	})
	wantAbsent(t, "Escape wrote a rename row", filepath.Join(fix.codexHome, codexmeta.SessionIndexFile))
}
