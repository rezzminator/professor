package professor

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// projectDeprecated is a project copy of a rule or script that now ships
// machine-global (deprecatedProjectTemplates).
const projectDeprecated projectStatus = "DEPRECATED"

// projectMove is where a template the store no longer holds went: a renamed
// template's successor template and the local path that successor deploys to,
// or what serves in a DEPRECATED file's place. The zero value is no move.
type projectMove struct {
	MovedTo    string `json:"movedTo,omitempty"`
	MovedLocal string `json:"movedLocal,omitempty"`
	ReplacedBy string `json:"replacedBy,omitempty"`
	// first is what the project does before it deletes a DEPRECATED file, and
	// localPresent whether that file is still on disk.
	first        string
	localPresent bool
}

// goneOrMoved classifies a pinned template the store no longer holds:
// DEPRECATED when what it held moved machine-global (local, the pinned file in
// root, is inspected for the verbs that close the row), MOVED when this
// release renamed it and the store holds the successor (which is then marked
// in pinned, so the successor is no separate NEW row for an adopter who holds
// the old pin), GONE-UPSTREAM otherwise. Only an absent successor leaves the
// pin GONE-UPSTREAM; a successor the store cannot be asked about is an error,
// never advice to delete.
func goneOrMoved(templates, root, local, template string, pinned map[string]bool) (projectStatus, projectMove, error) {
	for _, deprecated := range deprecatedProjectTemplates {
		if deprecated.template == template {
			move, err := deprecatedMove(root, local, deprecated)
			return projectDeprecated, move, err
		}
	}
	return renamedMove(templates, template, pinned)
}

// deprecatedMove is a DEPRECATED row's successor and whether its file is on
// disk, a symlink counting, a dangling one too; an error is a path that could
// not be inspected for any cause but absence.
func deprecatedMove(root, local string, deprecated deprecatedTemplate) (projectMove, error) {
	path := filepath.Join(root, filepath.FromSlash(local))
	_, err := os.Lstat(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) {
		return projectMove{}, fmt.Errorf("UNREADABLE %s: %w", path, err)
	}
	return projectMove{ReplacedBy: deprecated.successor, first: deprecated.first, localPresent: err == nil}, nil
}

// markDeprecatedPinned marks every deprecated template pinned, so a store
// still holding one never offers it as NEW; only a pinned copy is a row.
func markDeprecatedPinned(pinned map[string]bool) {
	for _, deprecated := range deprecatedProjectTemplates {
		pinned[deprecated.template] = true
	}
}

// deprecatedAction is a DEPRECATED pin's successor and the verbs that close
// it: the pinned copy's, or the pin's whose file is gone.
func deprecatedAction(item projectReportItem) string {
	if !item.localPresent {
		return fmt.Sprintf("replaced by %s; the file is gone — pfm update drop %s", item.ReplacedBy, item.Local)
	}
	return fmt.Sprintf("replaced by %s, %s, delete %s, then pfm update drop %s", item.ReplacedBy, item.first, item.Local, item.Local)
}

func writeProjectDeprecatedRow(stdout io.Writer, item projectReportItem) {
	fmt.Fprintf(stdout, "    %s   %s — %s\n", item.Local, item.Template, deprecatedAction(item))
}

// SplitDeprecatedRows is plain doctor's warning line for each DEPRECATED row
// of root, naming the project, the file and its successor, and the rows left.
func SplitDeprecatedRows(root string, rows []OpenRow) (lines string, rest []OpenRow) {
	for _, row := range rows {
		if row.Status != string(projectDeprecated) {
			rest = append(rest, row)
			continue
		}
		lines += fmt.Sprintf("doctor: warning project_updates root=%s DEPRECATED %s — %s\n", root, row.Name, row.Action)
	}
	return lines, rest
}
