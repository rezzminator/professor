package mockengine

import (
	"os"
	"path/filepath"
	"strings"
)

// claudeRepositoryTrustFrame is the dialog Claude Code draws in a git
// repository: unnumbered, its cursor opening on "No, exit".
func claudeRepositoryTrustFrame(directory string, confirm bool) string {
	exitRow, yesRow := " ❯ No, exit", "   Yes, I trust this repository"
	if confirm {
		exitRow, yesRow = "   No, exit", " ❯ Yes, I trust this repository"
	}
	return "\x1b[2J\x1b[H" + strings.Join([]string{
		" Trust this repository?",
		"",
		" " + directory,
		"",
		" Files here can run code without asking.",
		"",
		exitRow,
		yesRow,
		"",
		" enter to confirm · esc to cancel",
	}, "\r\n") + "\r\n"
}

// inGitRepository reports whether directory or a parent of it holds .git. A
// level whose .git cannot be read is passed over for its parent.
func inGitRepository(directory string) bool {
	for {
		if _, err := os.Stat(filepath.Join(directory, ".git")); err == nil {
			return true
		}
		parent := filepath.Dir(directory)
		if parent == directory {
			return false
		}
		directory = parent
	}
}

// claudeTrustFrame is Claude Code's folder-trust dialog for directory; its
// confirm and exit rows are what internal/engine/trust_dialog.go reads.
func claudeTrustFrame(directory string) string {
	return "\x1b[2J\x1b[H" + strings.Join([]string{
		"Accessing workspace:",
		"",
		" " + directory,
		"",
		" Quick safety check: Is this a project you created or one you trust?",
		"",
		" ❯ 1. Yes, I trust this folder",
		"   2. No, exit",
		"",
		" Enter to confirm · Esc to cancel",
	}, "\r\n") + "\r\n"
}

// trustDialogDeclined is the exit code of a pane whose folder-trust dialog
// was answered "No, exit".
const trustDialogDeclined = 1

// trustDialog holds the pane at Claude Code's folder-trust dialog, in the
// repository wording under a .git, until a key answers it. It reports exited when the engine ends there: declined, or its
// input or context gone.
func (loop *paneLoop) trustDialog() (int, bool) {
	repository := inGitRepository(loop.proc.cwd)
	confirm := false // the repository dialog's cursor is on its confirm row
	paint := func() bool {
		frame := claudeTrustFrame(loop.proc.cwd)
		if repository {
			frame = claudeRepositoryTrustFrame(loop.proc.cwd, confirm)
		}
		if _, err := loop.proc.stdout.Write([]byte(frame)); err != nil {
			loop.warn("paint the folder-trust dialog: %v", err)
			return false
		}
		return true
	}
	if !paint() {
		return ExitUsage, true
	}
	for {
		select {
		case <-loop.proc.ctx.Done():
			return 0, true
		case event, ok := <-loop.keys:
			if !ok {
				return 0, true
			}
			switch {
			case event.kind == keyResize:
				if !paint() {
					return ExitUsage, true
				}
			case repository && event.kind == keyDown:
				confirm = true
				if !paint() {
					return ExitUsage, true
				}
			case repository && confirm && event.kind == keyEnter,
				!repository && event.kind == keyRune && event.r == '1':
				return 0, false
			case event.kind == keyEnter, event.kind == keyEscape,
				!repository && event.kind == keyRune && event.r == '2':
				return trustDialogDeclined, true
			}
		}
	}
}
