package professor

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// renamedMove is goneOrMoved's answer for a template that is not DEPRECATED:
// MOVED when renamedProjectTemplates names a successor the store holds,
// GONE-UPSTREAM otherwise.
func renamedMove(templates, template string, pinned map[string]bool) (projectStatus, projectMove, error) {
	for _, renamed := range renamedProjectTemplates {
		if renamed.oldTemplate != template {
			continue
		}
		successor := filepath.Join(templates, filepath.FromSlash(renamed.newTemplate))
		if _, err := os.Stat(successor); errors.Is(err, fs.ErrNotExist) {
			break
		} else if err != nil {
			return "", projectMove{}, fmt.Errorf("UNREADABLE %s: %w", successor, err)
		}
		pinned[renamed.newTemplate] = true
		return projectMoved, projectMove{MovedTo: renamed.newTemplate, MovedLocal: renamed.newTarget}, nil
	}
	return projectGoneUpstream, projectMove{}, nil
}

// writeProjectMovedRow is a MOVED item's report row: the renamed template's
// successor and the verbs that carry the adopter's file over.
func writeProjectMovedRow(stdout io.Writer, item projectReportItem) {
	fmt.Fprintf(
		stdout,
		"    %s   %s — moved upstream to %s (%s): keep your file, move it to %s, then pfm update pin --template %s %s and pfm update drop %s\n",
		item.Local,
		item.Template,
		item.MovedTo,
		item.MovedLocal,
		item.MovedLocal,
		item.MovedTo,
		item.MovedLocal,
		item.Local,
	)
}
