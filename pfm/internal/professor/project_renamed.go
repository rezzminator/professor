package professor

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// renamedMove is goneOrMoved's answer for a template that is not DEPRECATED:
// MOVED when renamedProjectTemplates names a successor the store holds,
// GONE-UPSTREAM otherwise.
func renamedMove(
	templates, root, local, template string,
	pinned map[string]bool,
) (projectStatus, projectMove, error) {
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
		movedLocal, err := renamedTarget(root, local, renamed.newTarget)
		if err != nil {
			return "", projectMove{}, err
		}
		pinned[renamed.newTemplate] = true
		return projectMoved, projectMove{MovedTo: renamed.newTemplate, MovedLocal: movedLocal}, nil
	}
	return projectGoneUpstream, projectMove{}, nil
}

// renamedTarget fills a successor target's {project} from the pinned copy at
// local: the name the copy's file carries ahead of its testing suffix, else
// the folder of its own under .claude/commands, else the project directory's
// name without a leading dot (a flight worktree's is its project's).
func renamedTarget(root, local, target string) (string, error) {
	if !strings.Contains(target, "{project}") {
		return target, nil
	}
	name := strings.TrimSuffix(strings.TrimSuffix(path.Base(local), ".md"), "-manual")
	if name == "testing" {
		name = ""
	}
	name = strings.TrimSuffix(name, "-testing")
	if folder, ok := strings.CutPrefix(path.Dir(local), ".claude/commands/"); name == "" && ok &&
		folder != "per-project" {
		name = path.Base(folder)
	}
	if name == "" {
		absolute, err := filepath.Abs(root)
		if err != nil {
			return "", fmt.Errorf("resolve project root %s: %w", root, err)
		}
		if filepath.Base(filepath.Dir(absolute)) == ".worktrees" {
			absolute = filepath.Dir(filepath.Dir(absolute))
		}
		name = strings.TrimPrefix(filepath.Base(absolute), ".")
	}
	return strings.ReplaceAll(target, "{project}", name), nil
}

// writeProjectMovedRow is a MOVED item's report row: the renamed template's
// successor and the verbs that carry the adopter's file over.
func writeProjectMovedRow(stdout io.Writer, item projectReportItem) {
	// A file moved by hand before its re-pin: dropping item.Local would drop
	// the new pin, so the pin alone closes the row.
	if item.MovedLocal == item.Local {
		fmt.Fprintf(
			stdout,
			"    %s   %s — moved upstream to %s (%s): your file is already there: pfm update pin --template %s %s\n",
			item.Local,
			item.Template,
			item.MovedTo,
			item.MovedLocal,
			item.MovedTo,
			item.MovedLocal,
		)
		return
	}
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
