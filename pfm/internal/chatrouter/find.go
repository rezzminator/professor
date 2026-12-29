package chatrouter

// Excerpt search on crosschat: the Claude transcripts of pfm's registry that hold an excerpt.

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
	"github.com/rezzminator/professor/pfm/internal/chat"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// claudeProjects is the folder of a Claude home that holds its transcripts.
const claudeProjects = "projects"

// Find is the Claude transcripts of pfm's registry holding the excerpt in excerptPath, most needles
// first, the asking session's own left out, in chat.Find's contract: crosschat searches, pfm keeps the
// hits under its roots.
func (verbs Verbs) Find(ctx context.Context, excerptPath string) ([]chat.TranscriptMatch, error) {
	content, err := os.ReadFile(excerptPath)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(string(content)) == "" {
		return nil, chat.ErrNoExcerpt
	}
	roots := verbs.Runtime.Paths.Roots[pfmengine.Claude]
	var homes []string
	for _, root := range roots {
		if filepath.Base(root) != claudeProjects {
			fmt.Fprintf(verbs.Warnings, "pfm: crosschat searches no transcripts under %s: not a %s folder\n",
				root, claudeProjects)
			continue
		}
		homes = append(homes, filepath.Dir(root))
	}
	excerpt, done, err := verbs.regularExcerpt(excerptPath, content)
	if err != nil {
		return nil, err
	}
	defer done()
	server, err := verbs.connect(ctx)
	if err != nil {
		return nil, err
	}
	defer server.close()
	flags := map[string]any{flagJSON: true}
	if len(homes) > 0 {
		flags["also-home"] = homes
	}
	answer, err := server.ask(ctx, newRequest("find", flags, excerpt))
	if err != nil {
		return nil, err
	}
	// Exit 1 with a result is crosschat's "no match".
	if answer.Exit != 0 && (answer.Exit != codeFailed || len(answer.JSON) == 0 || string(answer.JSON) == "null") {
		return nil, errors.New(failureLine(answer.Text))
	}
	var found struct {
		Hits []struct {
			Engine, Path, First, Last string
			Hits, Needles             int
		} `json:"hits"`
		Unread []struct{ Engine, Path string } `json:"unread"`
	}
	if err := json.Unmarshal(answer.JSON, &found); err != nil {
		return nil, fmt.Errorf("read crosschat find --json: %w", err)
	}
	files, skipped, err := chat.ClaudeTranscripts(verbs.Runtime)
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		if skipped > 0 {
			return nil, fmt.Errorf(
				"%w; %d project director(ies) could not be read",
				chat.ErrNoTranscriptRegistry,
				skipped,
			)
		}
		return nil, chat.ErrNoTranscriptRegistry
	}
	under := func(path string) bool {
		return slices.ContainsFunc(roots, func(root string) bool {
			return strings.HasPrefix(path, filepath.Clean(root)+string(filepath.Separator))
		})
	}
	// A directory pfm could not list is in its count already; an unread transcript is crosschat's to say.
	for _, part := range found.Unread {
		if part.Engine == engineName(pfmengine.Claude) && filepath.Ext(part.Path) == ".jsonl" && under(part.Path) {
			skipped++
		}
	}
	self := chat.AskingSession()
	var matches []chat.TranscriptMatch
	for _, hit := range found.Hits {
		id := strings.TrimSuffix(filepath.Base(hit.Path), filepath.Ext(hit.Path))
		if hit.Engine != engineName(pfmengine.Claude) || !under(hit.Path) || self != "" && id == self {
			continue
		}
		matches = append(matches, chat.TranscriptMatch{
			ID: id, Path: hit.Path, First: hit.First, Last: hit.Last, Hits: hit.Hits, Needles: hit.Needles,
		})
	}
	if len(matches) == 0 {
		if skipped > 0 {
			return nil, fmt.Errorf("%w; %d transcript(s) or project director(ies) could not be read and were skipped",
				chat.ErrNoExcerptMatch, skipped)
		}
		return nil, chat.ErrNoExcerptMatch
	}
	slices.SortStableFunc(matches, func(left, right chat.TranscriptMatch) int {
		return cmp.Or(cmp.Compare(right.Hits, left.Hits), cmp.Compare(left.Path, right.Path))
	})
	return matches, nil
}

// regularExcerpt is the excerpt as a file crosschat can read, which is a regular one: excerptPath made
// absolute, or a copy of content under the scratch directory when it is a pipe. done removes the copy.
func (verbs Verbs) regularExcerpt(excerptPath string, content []byte) (string, func(), error) {
	info, err := os.Stat(excerptPath)
	if err != nil {
		return "", nil, err
	}
	if info.Mode().IsRegular() {
		absolute, err := filepath.Abs(excerptPath)
		return absolute, func() {}, err
	}
	copied, remove, err := atomicfile.WriteScratch(
		filepath.Join(verbs.Runtime.Paths.SIDDir, paths.SIDScratchChatLoads), "excerpt-*.txt", content)
	if err != nil {
		return "", nil, fmt.Errorf("copy the excerpt: %w", err)
	}
	return copied, remove, nil
}
