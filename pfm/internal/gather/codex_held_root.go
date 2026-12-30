package gather

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/codexmeta"
	"github.com/rezzminator/professor/pfm/internal/obs"
)

var errHeldSubagents = errors.New("held rollouts identify only subagents")

// heldCodexRoot examines every held rollout. Descriptor order cannot establish
// authority: a parent commonly opens its children's transcripts as well.
func heldCodexRoot(links []FDLink, roots []string) (string, error) {
	seen := map[string]bool{}
	selected := ""
	observed := false
	unwritten := ""
	var unreadable error
	for _, link := range links {
		path := filepath.Clean(link.Target)
		if seen[path] {
			continue
		}
		matches := false
		for _, root := range roots {
			if strings.TrimSpace(root) != "" && isRolloutUnder(filepath.Join(root, "sessions"), path) {
				matches = true
				break
			}
		}
		if !matches {
			continue
		}
		observed = true
		seen[path] = true
		header, err := codexmeta.ReadHeader(path)
		if errors.Is(err, codexmeta.ErrNoSessionMeta) {
			// Opened and not yet headed — a child the parent just spawned. It
			// refuses only when no other held rollout verifies as the root.
			unwritten = path
			continue
		}
		if err != nil {
			// A child rollout whose header cannot be read costs that rollout
			// only: it refuses the pane only when no other held rollout
			// verifies as the root, and the skip is logged.
			unreadable = fmt.Errorf("read held rollout %s: %w", path, err)
			obs.Logger(context.Background()).
				Warn("gather.codex.held_rollout_unreadable", "path", path, obs.FieldErr, err.Error())
			continue
		}
		if header.Kind == codexmeta.Subagent {
			continue
		}
		if header.Kind != codexmeta.User || header.ID == "" || header.ID != CodexRolloutID(path) {
			return "", fmt.Errorf("held rollout %s has unverified root metadata", path)
		}
		if selected != "" && CodexRolloutID(selected) != header.ID {
			return "", fmt.Errorf("conflicting held root rollouts %s and %s", selected, path)
		}
		selected = path
	}
	if selected == "" && unreadable != nil {
		return "", unreadable
	}
	if selected == "" && unwritten != "" {
		return "", fmt.Errorf("read held rollout %s: %w", unwritten, codexmeta.ErrNoSessionMeta)
	}
	if observed && selected == "" {
		return "", errHeldSubagents
	}
	return selected, nil
}

func hasCodexAncestor(proc ProcFS, pid, panePID int, cmdlines map[int][]string, binaries []string) bool {
	return hasPaneAncestor(proc, pid, panePID, func(at int) bool { return IsCodexCommand(cmdlines[at], binaries...) })
}

// hasPaneAncestor reports whether a process between pid and its pane's own, that one included, satisfies is.
func hasPaneAncestor(proc ProcFS, pid, panePID int, is func(pid int) bool) (found bool) {
	_, _ = walkLineage(proc, pid, func(depth, at int) bool {
		if depth > 0 {
			if at <= 1 {
				return true
			}
			found = is(at)
		}
		return found || depth == 4 || at == panePID
	})
	return found
}
