package professor

import (
	"path/filepath"
	"testing"
)

// TestRenamedMoveNeedsItsSuccessor: a renamed template reads MOVED only while
// the store holds its successor, which then is no NEW row; without it, as for a
// template never renamed, the pin reads GONE-UPSTREAM.
func TestRenamedMoveNeedsItsSuccessor(t *testing.T) {
	t.Parallel()
	const old, successor = "project/docs-agents/standards.md", "project/docs-hub/standards.md"
	held := t.TempDir()
	writeFile(t, filepath.Join(held, filepath.FromSlash(successor)), "# standards\n")
	for _, row := range []struct {
		name, templates, template string
		status                    projectStatus
		move                      projectMove
	}{
		{"successor held", held, old, projectMoved, projectMove{MovedTo: successor, MovedLocal: "docs/standards.md"}},
		{"successor retired too", t.TempDir(), old, projectGoneUpstream, projectMove{}},
		{"never renamed", held, "project/rules/own.md", projectGoneUpstream, projectMove{}},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			pinned := map[string]bool{}
			status, move, err := renamedMove(row.templates, row.template, pinned)
			if err != nil || status != row.status || move != row.move {
				t.Fatalf("renamedMove = %q, %+v, %v; want %q, %+v", status, move, err, row.status, row.move)
			}
			if want := row.status == projectMoved; pinned[successor] != want {
				t.Errorf("successor counted as pinned = %v, want %v", pinned[successor], want)
			}
		})
	}
}
