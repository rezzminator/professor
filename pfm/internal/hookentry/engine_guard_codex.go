package hookentry

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/codexmeta"
	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// engineGuardCodexScriptHint closes a Codex deny naming the worktree script.
const engineGuardCodexScriptHint = "the worktree script (~/" + gitGuardWorktreeSh +
	", or a project's own " + gitGuardWorktreeSh + ") is the Codex main chat's alone, run while git tracks it" +
	" and what it runs unchanged from HEAD; a sub-agent returns the change" +
	" to its main chat."

// engineGuardGit is the engine guard's git verdict on a shell command: gitGuardCheck in engine mode,
// where a Codex main chat (engineGuardCodexMainChat) runs the committed worktree script as a Claude
// main chat does. OpenCode is never a main chat here. A transcript is read only for a command
// naming the script.
func engineGuardGit(id pfmengine.ID, raw []byte, command, cwd string, stderr io.Writer, git deps.Runner) string {
	codex := id == pfmengine.Codex
	mainChat := codex && strings.Contains(command, gitGuardScriptName) && engineGuardCodexMainChat(raw, stderr)
	reason := gitGuardCheck(command, cwd, true, mainChat, stderr, git)
	if codex && strings.Contains(reason, gitGuardScriptName) {
		reason += "\n" + engineGuardCodexScriptHint
	}
	return reason
}

// engineGuardCodexMainChat reports a Codex hook call made by a main chat: the rollout at the
// payload's transcript_path opens with a session_meta codexmeta reads as a user thread, whose id
// is the payload's session_id. A user's fork of a main chat is a user thread (thread_source
// user), so a main chat too; a sub-agent thread is not. Anything unread, unmatched or unknown
// is not a main chat.
func engineGuardCodexMainChat(raw []byte, stderr io.Writer) bool {
	var hook struct {
		SessionID      string `json:"session_id"`
		TranscriptPath string `json:"transcript_path"`
	}
	if err := json.Unmarshal(raw, &hook); err != nil || hook.SessionID == "" || !filepath.IsAbs(hook.TranscriptPath) {
		return false
	}
	header, err := codexmeta.ReadHeader(hook.TranscriptPath)
	if err != nil {
		fmt.Fprintf(stderr, "pfm internal engine-guard: rollout %s, not a main chat: %v\n", hook.TranscriptPath, err)
		return false
	}
	return header.Kind == codexmeta.User && cmp.Or(header.ID, header.SessionID) == hook.SessionID
}
