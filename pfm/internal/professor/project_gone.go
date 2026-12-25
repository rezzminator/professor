package professor

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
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

// addDeprecatedCopies adds a DEPRECATED row for each deprecated copy on disk
// in root at a path files does not pin (a pinned one is its pin's row, and a
// pinnedOnly one has no other),
// and marks every deprecated template pinned, so a store still holding one
// never offers it as NEW.
func (r *projectReport) addDeprecatedCopies(root string, files map[string]FilePin, pinned map[string]bool) {
	for _, deprecated := range deprecatedProjectTemplates {
		pinned[deprecated.template] = true
		if _, isPinned := files[deprecated.local]; isPinned || deprecated.pinnedOnly {
			continue
		}
		item := projectReportItem{Status: projectDeprecated, Local: deprecated.local, Template: deprecated.template}
		move, err := deprecatedMove(root, deprecated.local, deprecated)
		if err != nil {
			r.addUnreadable(item, err)
			continue
		}
		if !move.localPresent {
			continue
		}
		item.projectMove = move
		r.Counts[projectDeprecated]++
		r.Items = append(r.Items, item)
	}
}

// deprecatedAction is a DEPRECATED row's successor and the verbs that close
// it in the state it is in: a pinned copy, a pin whose file is gone, or a copy
// no pin records.
func deprecatedAction(item projectReportItem) string {
	first := "replaced by " + item.ReplacedBy + ", " + item.first + ", "
	switch {
	case item.Pin.Template != "" && !item.localPresent:
		return fmt.Sprintf("replaced by %s; the file is gone — pfm update drop %s", item.ReplacedBy, item.Local)
	case item.Pin.Template != "":
		return fmt.Sprintf("%sdelete %s, then pfm update drop %s", first, item.Local, item.Local)
	}
	return fmt.Sprintf("%sthen delete %s (it has no pin)", first, item.Local)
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

// deprecatedRoot is the directory a no-baseline report runs in — the --root
// flag, else the current directory — when it holds a deprecated rule copy;
// found is false when it holds none or is home, whose own copy is the
// machine-global link itself. With no baseline ResolveProjectRoot names no
// root, so no directory above start is a project of start's: the scan never
// walks up.
func deprecatedRoot(start, home string) (root string, found bool, err error) {
	if start = strings.TrimSpace(start); start == "" {
		if start, err = os.Getwd(); err != nil {
			return "", false, fmt.Errorf("resolve current directory: %w", err)
		}
	}
	dir, err := filepath.Abs(start)
	if err != nil {
		return "", false, fmt.Errorf("resolve project root %s: %w", start, err)
	}
	if dir == filepath.Clean(home) {
		return "", false, nil
	}
	for _, deprecated := range deprecatedProjectTemplates {
		if deprecated.pinnedOnly {
			continue
		}
		move, err := deprecatedMove(dir, deprecated.local, deprecated)
		if err != nil || move.localPresent {
			return dir, err == nil, err
		}
	}
	return "", false, nil
}

// deprecatedWithoutBaseline is the DEPRECATED rows of a repository with no
// baseline, one that copied the rule by hand: its root is the directory the
// report runs in, and every row reads unpinned.
func deprecatedWithoutBaseline(start, home string) (projectReport, error) {
	root, found, err := deprecatedRoot(start, home)
	report := projectReport{Root: root, Counts: map[projectStatus]int{}}
	if err != nil || !found {
		return report, err
	}
	report.addDeprecatedCopies(root, nil, map[string]bool{})
	return report, nil
}

// writeProjectMissingBaseline is `pfm doctor --project-updates` with no
// baseline: the missing-baseline failure, preceded by the DEPRECATED rows of
// a repository holding a deprecated rule copy.
func writeProjectMissingBaseline(stdout io.Writer, jsonOutput bool, start, home string) {
	report, err := deprecatedWithoutBaseline(start, home)
	if err != nil {
		writeProjectFailure(stdout, jsonOutput, fmt.Errorf("%w; %w", errBaselineNotFound, err))
		return
	}
	if len(report.Items) == 0 {
		writeProjectFailure(stdout, jsonOutput, errBaselineNotFound)
		return
	}
	terminal := projectTerminalEnvelope{Error: missingBaselineMessage, Terminal: "FAILED — " + missingBaselineMessage}
	if jsonOutput {
		payload := struct {
			Professor string              `json:"professor"`
			Items     []projectReportItem `json:"items"`
			projectTerminalEnvelope
		}{report.Root, report.Items, terminal}
		encoder := json.NewEncoder(stdout)
		encoder.SetEscapeHTML(false)
		if err := encoder.Encode(payload); err != nil {
			fmt.Fprintf(stdout, "FAILED — encode project report: %v\n", err)
		}
		return
	}
	fmt.Fprintf(stdout, "professor: %s  no .professor/baseline.json\n", report.Root)
	fmt.Fprintf(stdout, "  %-13s %d\n", projectDeprecated, report.Counts[projectDeprecated])
	for index := range report.Items {
		if item := &report.Items[index]; item.Status == projectDeprecated {
			writeProjectDeprecatedRow(stdout, *item)
		}
	}
	writeUnreadableHuman(stdout, report)
	fmt.Fprintln(stdout, terminal.Terminal)
}

// PrintDeprecatedDoctor is plain doctor's project_updates row for a directory
// under no baseline (a baselined one's DEPRECATED rows come from its report):
// a warning line per deprecated rule copy, returned as project_updates
// warnings, which never reach doctor's exit code.
func PrintDeprecatedDoctor(stdout io.Writer, start, home string) int {
	if _, found, err := ResolveProjectRoot(start); err != nil || found {
		return 0 // a baseline, or one that cannot be read, is the report's and adopterRoots' row
	}
	report, err := deprecatedWithoutBaseline(start, home)
	if err != nil {
		fmt.Fprintf(stdout, "doctor: warning project_updates cwd=%s UNREADABLE: %v\n", start, err)
		return 1
	}
	var rows []OpenRow
	for index := range report.Items {
		item := &report.Items[index]
		if item.Status != projectDeprecated {
			fmt.Fprintf(stdout, "doctor: warning project_updates root=%s UNREADABLE: %s\n", report.Root, item.Error)
			continue
		}
		rows = append(rows, OpenRow{Status: string(item.Status), Name: item.Local, Action: deprecatedAction(*item)})
	}
	lines, _ := SplitDeprecatedRows(report.Root, rows)
	fmt.Fprint(stdout, lines)
	return len(report.Items)
}
