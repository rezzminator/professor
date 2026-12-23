package engine

import (
	"slices"
	"strings"
)

// Claude Code's folder-trust dialog offers one confirm row and one cancel row,
// in either order. It confirms in one of two wordings: "Accessing workspace …
// Quick safety check" names the folder, and 2.1.354's "Trust this repository?",
// drawn in a git repository, names the repository and opens on the exit row.
const (
	claudeTrustFolderRow     = "Yes, I trust this folder"
	claudeTrustRepositoryRow = "Yes, I trust this repository"
	claudeTrustExitRow       = "No, exit"
	claudeTrustContinueRow   = "No, continue without these permissions"
)

// ClaudeTrustYesOption names the confirm row in a message to the user, in words
// true of both wordings.
const ClaudeTrustYesOption = `the "Yes, I trust …" option`

var (
	claudeTrustConfirmRows = []string{claudeTrustFolderRow, claudeTrustRepositoryRow}
	claudeTrustCancelRows  = []string{claudeTrustExitRow, claudeTrustContinueRow}
)

// ClaudeTrustOptions is every option row the dialog draws, both wordings.
func ClaudeTrustOptions() []string {
	return slices.Concat(claudeTrustConfirmRows, claudeTrustCancelRows)
}

// ClaudeTrustDialog reports whether a pane capture is Claude Code's folder-trust
// dialog. Where its cursor opens on "No, exit", Enter or Escape sent to it ends
// the chat, and trusting it makes Claude run that folder's
// project hooks and MCP servers — a decision for the human, never for pfm.
//
// Both halves are required. A composer whose prompt, or a transcript that
// quotes, one of the phrases is not the dialog; only a confirm row together
// with a cancel row (the exit row, or the continue-without-permissions variant)
// is.
func ClaudeTrustDialog(capture string) bool {
	drawn := func(row string) bool { return strings.Contains(capture, row) }
	return slices.ContainsFunc(claudeTrustConfirmRows, drawn) && slices.ContainsFunc(claudeTrustCancelRows, drawn)
}
