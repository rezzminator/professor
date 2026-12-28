package professor

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
	"github.com/rezzminator/professor/pfm/internal/clock"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/obs"
)

// ClaudeInstructionsFile is the orientation file at a repository root.
const ClaudeInstructionsFile = "CLAUDE.md"

var initTemplatePaths = []struct {
	source string
	target string
}{
	{source: "project/settings.json", target: ".claude/settings.json"},
	{source: "project/rumdl-policy.toml", target: ".rumdl.toml"},
	{source: "project/pfm.config.json", target: pfmconfig.FileName},
	{source: "project/commands", target: ".claude/commands"},
	{source: "project/agents", target: ".claude/agents"},
	{source: "project/scripts", target: ".claude/scripts"},
	{source: "project/skills", target: ".claude/skills"},
	{source: "project/epics", target: "docs/epics"},
	{source: "project/codex", target: ".codex"},
	{source: "project/docs-commands", target: "docs/commands"},
	{source: "project/docs-hub", target: "docs"},
}

// renamedProjectTemplates are the project templates a release renamed, with the
// target each was deployed to and the one its successor deploys to. A pin of
// the old template reads MOVED, naming the successor, never GONE-UPSTREAM next
// to an unrelated NEW row; keep the targets in step with initTemplatePaths.
// A template the interview deploys under a project's own name has no fixed old
// target (left empty), and its newTarget holds {project}, filled from each
// pinned copy's own path (renamedTarget).
var renamedProjectTemplates = []struct {
	oldTemplate, newTemplate string
	oldTarget, newTarget     string
}{
	{"project/docs-agents/_index.md", "project/docs-hub/_index.md", "docs/agents/_index.md", "docs/_index.md"},
	{
		"project/docs-agents/standards.md",
		"project/docs-hub/standards.md",
		"docs/agents/standards.md",
		"docs/standards.md",
	},
	{
		"project/commands/per-project/testing-manual.md",
		"project/rules/per-project/testing.md",
		"",
		".claude/rules/{project}-testing.md",
	},
}

// deprecatedTemplate is a project template a release retired because what it
// held now ships once machine-global: the target it was deployed to, the
// successor that serves in its place, and what the project does before it
// deletes its copy. pinnedOnly is a path a project may hold a file of its own
// at, so only a pinned copy is the template's.
type deprecatedTemplate struct {
	template, local, successor, first string
	pinnedOnly                        bool
}

// deprecatedProjectTemplates read DEPRECATED in a project that holds a copy,
// never GONE-UPSTREAM.
var deprecatedProjectTemplates = []deprecatedTemplate{
	{
		template:  "project/rules/git-writes-through-gitter.md",
		local:     ".claude/rules/git-writes-through-gitter.md",
		successor: "the machine-global rule ~/.claude/rules/git-writes-through-gitter.md",
		first:     "so the project loads the rule twice — move any project-only lines into their own rule",
	},
	{
		template:  "project/scripts/worktree.sh",
		local:     ".claude/scripts/worktree.sh",
		successor: "the machine-global script ~/.claude/scripts/worktree.sh",
		first: "which reads this project's settings from .claude/scripts/worktree.conf — write the copy's values there," +
			" a commit proof as its check, a verb of its own as a verb line, and commit it with the deletion",
		pinnedOnly: true,
	},
}

type initCopy struct {
	template string
	local    string
	source   string
	mode     os.FileMode
}

// Scaffold deploys the blueprint's mapped project templates and pins exactly the deployed set.
func Scaffold(source, target string, force bool, stdout io.Writer) (count int, err error) {
	trail := obs.NewTrail(context.Background(), "professor", "requested")
	defer func() { trail.End(err) }()
	store, err := InspectStore(source)
	if err != nil {
		return 0, err
	}
	plan, err := planInitCopies(store)
	if err != nil {
		return 0, err
	}
	if err := os.MkdirAll(target, 0o700); err != nil {
		return 0, fmt.Errorf("create target %s: %w", target, err)
	}
	baseline := Baseline{
		Version: BaselineVersion,
		Blueprint: BlueprintPin{
			Version: store.Version,
			SHA:     store.SHA,
		},
		Files: make(map[string]FilePin),
	}
	pinnedAt := clock.Real.Now().Format(time.DateOnly)
	// One entry that cannot be read or written is named SKIPPED and left
	// unpinned (it reads NEW); every other entry still deploys and pins.
	var skipped []error
	skip := func(err error) {
		fmt.Fprintf(stdout, "SKIPPED %v\n", err)
		skipped = append(skipped, err)
	}
	for _, entry := range plan {
		targetPath := filepath.Join(target, filepath.FromSlash(entry.local))
		if _, err := os.Stat(targetPath); err == nil && !force {
			fmt.Fprintf(stdout, "CONFLICT %s: exists\n", entry.local)
			continue
		} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
			skip(fmt.Errorf("inspect target %s: %w", entry.local, err))
			continue
		}
		raw, err := readStoreFile(entry.source)
		if err != nil {
			skip(fmt.Errorf("read template %s: %w", entry.template, err))
			continue
		}
		raw = addScaffoldMarker(entry.local, entry.template, store.SHA, raw)
		if err := atomicfile.Write(targetPath, raw, entry.mode); err != nil {
			skip(fmt.Errorf("deploy %s to %s: %w", entry.template, entry.local, err))
			continue
		}
		hash, err := HashTemplate(entry.source)
		if err != nil {
			skip(err)
			continue
		}
		baseline.Files[entry.local] = FilePin{
			Template: entry.template, TemplateHash: hash, PinnedSHA: store.SHA, PinnedAt: pinnedAt,
		}
	}
	if err := Save(target, baseline); err != nil {
		return 0, errors.Join(append(skipped, err)...)
	}
	if len(skipped) != 0 {
		return len(baseline.Files), fmt.Errorf(
			"%d template(s) not deployed (SKIPPED above); the other %d are deployed and pinned",
			len(skipped),
			len(baseline.Files),
		)
	}
	trail.Reach("scaffolded", "files pinned")
	return len(baseline.Files), nil
}

func planInitCopies(store Store) ([]initCopy, error) {
	plan := make([]initCopy, 0)
	for _, mapping := range initTemplatePaths {
		sourcePath := filepath.Join(store.Templates, filepath.FromSlash(mapping.source))
		info, err := os.Stat(sourcePath)
		if err != nil {
			return nil, fmt.Errorf("recorded clone template is missing %s: %w", mapping.source, err)
		}
		if !info.IsDir() {
			plan = append(
				plan,
				initCopy{
					template: filepath.ToSlash(mapping.source),
					local:    filepath.ToSlash(mapping.target),
					source:   sourcePath,
					mode:     info.Mode().Perm(),
				},
			)
			continue
		}
		err = filepath.WalkDir(sourcePath, func(path string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			relative, err := filepath.Rel(sourcePath, path)
			if err != nil {
				return err
			}
			if relative == "." {
				return nil
			}
			if entry.IsDir() {
				return nil
			}
			if entry.Type()&os.ModeSymlink != 0 {
				return fmt.Errorf("symlink template entry is not allowed: %s", path)
			}
			info, err := entry.Info()
			if err != nil {
				return err
			}
			plan = append(
				plan,
				initCopy{
					template: filepath.ToSlash(filepath.Join(mapping.source, relative)),
					local:    filepath.ToSlash(filepath.Join(mapping.target, relative)),
					source:   path,
					mode:     info.Mode().Perm(),
				},
			)
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("walk template %s: %w", mapping.source, err)
		}
	}
	sort.Slice(plan, func(i, j int) bool { return plan[i].local < plan[j].local })
	// Mappings nest (project/docs-hub deploys into docs/, the parent of
	// docs/epics and docs/commands): two templates on one local path would
	// overwrite each other's file and pin, so the store is refused.
	for i := 1; i < len(plan); i++ {
		if plan[i].local == plan[i-1].local {
			return nil, fmt.Errorf(
				"templates %s and %s both deploy to %s",
				plan[i-1].template,
				plan[i].template,
				plan[i].local,
			)
		}
	}
	return plan, nil
}

func addScaffoldMarker(local, template, sha string, raw []byte) []byte {
	marker := fmt.Sprintf(
		"# pfm-scaffold: %s@%s — this file is YOURS; upstream deltas arrive via pfm update, reviewed and hand-applied\n",
		template,
		sha,
	)
	if strings.HasSuffix(local, ".md") && strings.HasPrefix(string(raw), "---\n") {
		return append(append([]byte("---\n"), []byte(marker)...), raw[len("---\n"):]...)
	}
	if strings.HasSuffix(local, ".sh") {
		if newline := strings.IndexByte(string(raw), '\n'); newline >= 0 && strings.HasPrefix(string(raw), "#!") {
			marked := make([]byte, 0, len(raw)+len(marker))
			marked = append(marked, raw[:newline+1]...)
			marked = append(marked, marker...)
			marked = append(marked, raw[newline+1:]...)
			return marked
		}
	}
	return raw
}
