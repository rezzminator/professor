package installer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/professor"
	"github.com/rezzminator/professor/pfm/internal/store"
)

// The adopted-projects rule is an always-on global rule in the Claude rules
// directory: pfm writes this one source, and engine-sync global carries it into
// each Codex home's AGENTS.md and OpenCode's instructions like any such rule.
const (
	adoptedProjectsRuleName = "pfm-adopted-projects.md"
	adoptedProjectsBegin    = "<!-- BEGIN pfm adopted-projects — owned, rewritten by every pfm install -->"
	adoptedProjectsEnd      = "<!-- END pfm adopted-projects — owned -->"
)

// AdoptedProjectsInput is what the adopted-projects rule is computed from.
type AdoptedProjectsInput struct {
	ChatCwds   []string // every indexed chat's working directory
	IndexErr   error    // the chat index could not be read: the rule is kept as it is
	SearchDirs []string // projects.searchDirs
}

// ReadAdoptedProjectsInput reads the chat index read-only and the config's search directories.
func ReadAdoptedProjectsInput(ctx context.Context, config pfmconfig.Config) AdoptedProjectsInput {
	cwds, err := store.ReadChatCwds(ctx, store.WithWarningWriter(io.Discard))
	return AdoptedProjectsInput{ChatCwds: cwds, IndexErr: err, SearchDirs: config.Projects.SearchDirs}
}

// AdoptedProjectsPlan is the rule file as it is and as install would leave it.
type AdoptedProjectsPlan struct {
	Path          string
	Projects      []professor.Adopted
	Current, Next string
	// State is "" in sync, else MISSING (no block yet), STALE (another list)
	// or ORPHAN (a block left with no project to list).
	State string
	// Partial: candidates not inspected; Projects keeps each listed one not disproved.
	Partial error
}

// PlanAdoptedProjects lists this host's adopted projects (never the recorded
// Professor clone or one in exclude) and splices their block into the rule,
// every byte outside the markers kept. An unreadable index is an error; an
// uninspectable candidate is Partial, and a failed look never shortens the list.
func PlanAdoptedProjects(
	home, configDir string, input AdoptedProjectsInput, exclude ...string,
) (AdoptedProjectsPlan, error) {
	if input.IndexErr != nil {
		return AdoptedProjectsPlan{}, fmt.Errorf("chat index unreadable: %w", input.IndexErr)
	}
	clone, _, err := RecordedGlobalClone(home)
	if err != nil {
		return AdoptedProjectsPlan{}, fmt.Errorf("resolve the Professor clone: %w", err)
	}
	exclude = append(exclude, clone)
	projects, partial := professor.AdoptedProjects(home, input.ChatCwds, input.SearchDirs, exclude)
	path := AdoptedProjectsRulePath(configDir)
	if partial != nil {
		current, err := planAdoptedProjectsBlock(path, "")
		if err != nil {
			return current, err
		}
		projects = keepListedProjects(projects, current.Current, exclude)
	}
	plan, err := planAdoptedProjectsBlock(path, renderAdoptedProjects(projects))
	plan.Projects, plan.Partial = projects, partial
	return plan, err
}

// keepListedProjects adds to found every project content's block lists that
// is still adopted or cannot be inspected, so a partial look removes only a
// project it disproved.
func keepListedProjects(found []professor.Adopted, content string, exclude []string) []professor.Adopted {
	known := map[string]bool{}
	for _, root := range exclude {
		known[paths.PhysicalPath(root)] = true
	}
	for _, project := range found {
		known[project.Root] = true
	}
	start, stop := strings.Index(content, adoptedProjectsBegin), strings.Index(content, adoptedProjectsEnd)
	if start < 0 || stop < start {
		return found
	}
	for _, line := range strings.Split(content[start:stop], "\n") {
		_, quoted, ok := strings.Cut(line, " — ")
		if !ok || !strings.HasPrefix(line, "- ") {
			continue
		}
		root := strings.Trim(quoted, "`")
		if unquoted, err := strconv.Unquote(quoted); err == nil {
			root = unquoted
		}
		if !filepath.IsAbs(root) || known[root] {
			continue
		}
		if adopted, err := professor.IsAdopted(root); adopted || err != nil {
			known[root] = true
			found = append(found, professor.Adopted{Name: filepath.Base(root), Root: root})
		}
	}
	sort.Slice(found, func(i, j int) bool { return found[i].Root < found[j].Root })
	return found
}

// AdoptedProjectsRulePath is the rule file under a Claude config dir.
func AdoptedProjectsRulePath(configDir string) string {
	return filepath.Join(configDir, globalRulesRegistry, adoptedProjectsRuleName)
}

func planAdoptedProjectsBlock(path, block string) (AdoptedProjectsPlan, error) {
	plan := AdoptedProjectsPlan{Path: path}
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return plan, fmt.Errorf("inspect %s: %w", path, err)
	case !info.Mode().IsRegular():
		return plan, fmt.Errorf("%s is not a regular file; preserved", path)
	default:
		raw, err := os.ReadFile(path)
		if err != nil {
			return plan, fmt.Errorf("read %s: %w", path, err)
		}
		plan.Current = string(raw)
	}
	plan.Next, err = spliceAdoptedProjects(plan.Current, block)
	if err != nil {
		return plan, fmt.Errorf("%s: %w", path, err)
	}
	switch {
	case plan.Next == plan.Current:
	case block == "":
		plan.State = "ORPHAN"
	case !strings.Contains(plan.Current, adoptedProjectsBegin):
		plan.State = "MISSING"
	default:
		plan.State = "STALE"
	}
	return plan, nil
}

// renderAdoptedProjects is the owned block; no project is no block.
func renderAdoptedProjects(projects []professor.Adopted) string {
	if len(projects) == 0 {
		return ""
	}
	var text strings.Builder
	text.WriteString(adoptedProjectsBegin + "\n# Professor-adopted projects on this host\n\n")
	text.WriteString("Professor manages these projects on this machine (`pfm install` rewrites this list):\n\n")
	for _, project := range projects {
		// A backtick or line break would end the code span or the line.
		if strings.ContainsAny(project.Root, "`\r\n") {
			fmt.Fprintf(&text, "- %q — %q\n", project.Name, project.Root)
			continue
		}
		fmt.Fprintf(&text, "- %s — `%s`\n", project.Name, project.Root)
	}
	return text.String() + adoptedProjectsEnd + "\n"
}

// spliceAdoptedProjects replaces the owned block of content with block,
// appends it when content has none (one "\n" between) and removes it when
// block is empty; text outside the markers is kept byte for byte, and a fence
// that is not one BEGIN before one END is refused.
func spliceAdoptedProjects(content, block string) (string, error) {
	begins, ends := strings.Count(content, adoptedProjectsBegin), strings.Count(content, adoptedProjectsEnd)
	if begins == 0 && ends == 0 {
		if block == "" || content == "" {
			return content + block, nil
		}
		return content + "\n" + block, nil
	}
	start, stop := strings.Index(content, adoptedProjectsBegin), strings.Index(content, adoptedProjectsEnd)
	if begins != 1 || ends != 1 || stop < start {
		return "", errors.New("the pfm adopted-projects fence is not one BEGIN line before one END line; preserved")
	}
	end := stop + len(adoptedProjectsEnd)
	if strings.HasPrefix(content[end:], "\n") {
		end++
	}
	before := content[:start]
	if block == "" && end == len(content) && strings.HasSuffix(before, "\n") {
		before = before[:len(before)-1]
	}
	return before + block + content[end:], nil
}

// wireAdoptedProjects writes the rule before engine-sync global carries it;
// uninstall takes its block back. A list that could not be computed keeps
// the file as it is and warns.
func (installer *engine) wireAdoptedProjects() error {
	var plan AdoptedProjectsPlan
	var err error
	if installer.options.Mode == ModeUninstall {
		plan, err = planAdoptedProjectsBlock(AdoptedProjectsRulePath(installer.options.ConfigDir), "")
	} else {
		plan, err = PlanAdoptedProjects(
			installer.options.Home, installer.options.ConfigDir, installer.options.AdoptedProjects,
			installer.options.SourceRepo,
		)
	}
	if err != nil {
		installer.warn("adopted projects rule kept as it is: "+err.Error(), err)
		return nil
	}
	if plan.Partial != nil {
		installer.warn("adopted projects: kept every listed project a look could not disprove: "+
			plan.Partial.Error(), plan.Partial)
	}
	message := fmt.Sprintf("%s adopted projects=%d", plan.Path, len(plan.Projects))
	if plan.State == "" {
		installer.ok(message)
		return nil
	}
	return installer.change(message+" ("+plan.State+")", func() error {
		if plan.Next == "" {
			if err := os.Remove(plan.Path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("remove %s: %w", plan.Path, err)
			}
			return nil
		}
		return atomicfile.Write(plan.Path, []byte(plan.Next), 0o644)
	})
}
