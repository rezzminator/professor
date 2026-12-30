package compose

import (
	"cmp"
	"maps"
	"slices"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

type projectDir struct {
	path       string
	activityNS int64
	seeded     bool
}

func cloneStringMap(values map[string]string) map[string]string {
	cloned := make(map[string]string, len(values))
	for key, value := range values {
		cloned[key] = value
	}
	return cloned
}

func withNewRows(output Output) Output {
	chatRows := output.Rows
	for len(chatRows) > 0 &&
		IsNewChatKind(chatRows[0].Kind) && chatRows[0].Workbench == "" {
		chatRows = chatRows[1:]
	}
	newCount := boolInt(output.includeNewClaude) + boolInt(output.includeNewCodex) +
		boolInt(output.includeNewOpenCode) + boolInt(output.includeNewOMP)
	rows := make([]Row, 0, newCount+len(chatRows))
	project, directory := newTarget(output)
	if output.includeNewClaude {
		rows = append(rows, Row{
			Kind:    NewClaude,
			Name:    "New Claude chat",
			Project: project,
			CWD:     directory,
			Account: output.primaryAccount,
		})
	}
	if output.includeNewCodex {
		rows = append(rows, Row{
			Kind:    NewCodex,
			Name:    "New Codex chat",
			Project: project,
			CWD:     directory,
			Account: output.primaryCodex,
		})
	}
	if output.includeNewOpenCode {
		rows = append(rows, Row{
			Kind:    NewOpenCode,
			Name:    NewOpenCodeName,
			Project: project,
			CWD:     directory,
			Account: output.primaryOpenCode,
		})
	}
	if output.includeNewOMP {
		rows = append(rows, Row{
			Kind:    NewOMP,
			Name:    NewOMPName,
			Project: project,
			CWD:     directory,
			Account: output.primaryOMP,
		})
	}
	rows = append(rows, chatRows...)
	output.Rows = rows
	return output
}

// NewOpenCodeName names an OpenCode chat that has no title yet.
const NewOpenCodeName = "New OpenCode chat"

// NewOMPName names an omp chat that has no title yet.
const NewOMPName = "New omp chat"

func newTarget(output Output) (string, string) {
	project := ""
	if len(output.ProjectOrder) > 0 {
		project = output.ProjectOrder[0]
	}
	if project == "" {
		project = output.projects.of(output.fallbackDir)
	}
	project, familyDir := output.workbenchTarget(project)
	directory := output.ProjectDirs[project]
	if familyDir != "" {
		directory = familyDir
	}
	if directory == "" {
		directory = output.fallbackDir
	}
	return project, directory
}

// leadWithCurrentProject puts the project the picker was OPENED IN at the top,
// ahead of activity order, and keeps every other project ranked by activity
// behind it.
//
// Without it the busiest project leads, and since the generated new-chat
// rows target ProjectOrder[0], opening the list inside one project offered a
// "New chat" that would launch in ANOTHER — the picker answering a question
// nobody asked. The current project leads even with no chats of its own: it is
// still where a new chat belongs.
func leadWithCurrentProject(output Output, currentDir string) Output {
	if currentDir == "" {
		return output
	}
	current := output.projects.of(currentDir)
	if current == "" || current == "?" {
		return output
	}
	if len(output.ProjectOrder) > 0 && output.ProjectOrder[0] == current {
		return output
	}

	order := make([]string, 0, len(output.ProjectOrder)+1)
	order = append(order, current)
	for _, project := range output.ProjectOrder {
		if project != current {
			order = append(order, project)
		}
	}

	// The rows stand project by project already: the current one's move ahead,
	// the others keep their order.
	rows := make([]Row, 0, len(output.Rows))
	for _, ahead := range []bool{true, false} {
		for index := range output.Rows {
			row := &output.Rows[index]
			if !IsNewChatKind(row.Kind) && (row.Project == current) == ahead {
				rows = append(rows, *row)
			}
		}
	}

	output.Rows = rows
	output.ProjectOrder = order
	if _, found := output.ProjectDirs[current]; !found {
		if output.ProjectDirs == nil {
			output.ProjectDirs = make(map[string]string, 1)
		}
		output.ProjectDirs[current] = cleanPath(currentDir)
	}
	return output
}

// IsNewChatKind reports whether a row of kind starts a new chat rather than
// resuming or reaching one.
func IsNewChatKind(kind Kind) bool {
	return kind == NewClaude || kind == NewCodex || kind == NewOpenCode || kind == NewOMP
}

// NewKindFor is the new-chat row kind of engine id; false for an engine no
// new-chat row starts.
func NewKindFor(id pfmengine.ID) (Kind, bool) {
	switch id {
	case pfmengine.Claude:
		return NewClaude, true
	case pfmengine.Codex:
		return NewCodex, true
	case pfmengine.OpenCode:
		return NewOpenCode, true
	case pfmengine.OMP:
		return NewOMP, true
	default:
		return 0, false
	}
}

// sortProjectRows groups rows by project, the project with the newest activity
// first, each group newest first. It orders pointers and copies each row once:
// a row is wide, and a listing composes thousands.
func sortProjectRows(rows []Row) ([]Row, []string) {
	sorted := make([]*Row, len(rows))
	newestNS := make(map[string]int64)
	for index := range rows {
		row := &rows[index]
		sorted[index] = row
		if newest, found := newestNS[row.Project]; !found || row.ActivityNS > newest {
			newestNS[row.Project] = row.ActivityNS
		}
	}
	slices.SortFunc(sorted, compareByActivity)
	order := slices.SortedFunc(maps.Keys(newestNS), func(left, right string) int {
		return cmp.Or(cmp.Compare(newestNS[right], newestNS[left]), cmp.Compare(left, right))
	})
	rank := make(map[string]int, len(order))
	for index, project := range order {
		rank[project] = index
	}
	groups := make([][]*Row, len(order))
	for _, row := range sorted {
		groups[rank[row.Project]] = append(groups[rank[row.Project]], row)
	}
	sortedRows := make([]Row, 0, len(rows))
	for _, group := range groups {
		for _, row := range group {
			sortedRows = append(sortedRows, *row)
		}
	}
	return sortedRows, order
}

func rememberProjectDir(
	names projectNames,
	directories map[string]projectDir,
	path string,
	activityNS int64,
) {
	if path == "" {
		return
	}
	ref := names.resolve(path)
	incumbent, found := directories[ref.name]
	if found && (incumbent.seeded || incumbent.activityNS > activityNS) {
		return
	}
	// A project's launch directory is its repository root: a new chat in
	// the repo never opens inside a worktree that a merge will delete.
	directories[ref.name] = projectDir{
		path:       cleanPath(ref.root),
		activityNS: activityNS,
	}
}
