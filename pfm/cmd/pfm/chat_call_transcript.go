package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	pfmchat "github.com/rezzminator/professor/pfm/internal/chat"
)

// sessionNamedByTranscript is the session a transcript names, by its path, its session id (or 8 characters of
// it), or an excerpt of what was said in it. A call asks it only once no chat answered to target.
func sessionNamedByTranscript(target string, runtimes ...commandRuntime) (string, bool, error) {
	if info, err := os.Stat(target); err == nil {
		if !info.Mode().IsRegular() {
			return "", false, fmt.Errorf("transcript target is not a regular file: %s", target)
		}
		path, err := filepath.Abs(target)
		if err != nil {
			return "", false, fmt.Errorf("resolve transcript path %q: %w", target, err)
		}
		return composeTranscriptIDFromPath(path), true, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", false, fmt.Errorf("stat transcript target %q: %w", target, err)
	}

	files, skipped, err := pfmchat.ClaudeTranscripts(firstRuntime(runtimes))
	if err != nil {
		return "", false, err
	}
	if sessionToken(target) {
		exact := make([]string, 0, 1)
		prefix := make([]string, 0, 2)
		for _, path := range files {
			id := composeTranscriptIDFromPath(path)
			switch {
			case id == target:
				exact = append(exact, id)
			case len(target) >= 8 && strings.HasPrefix(id, target):
				prefix = append(prefix, id)
			}
		}
		matches := exact
		if len(matches) == 0 {
			matches = prefix
		}
		slices.Sort(matches) // two accounts' copies of one session are one match
		matches = slices.Compact(matches)
		switch {
		case len(matches) == 1 && len(exact) == 0 && skipped > 0:
			return "", false, fmt.Errorf("session id prefix %q: %d transcript project director(ies) "+
				"could not be read, so the match may not be unique; give the full session id", target, skipped)
		case len(matches) == 1:
			return matches[0], true, nil
		case len(matches) > 1:
			return "", false, fmt.Errorf(
				"session id %q is ambiguous across %d transcripts",
				target,
				len(matches),
			)
		}
	}

	if len(pfmchat.ExcerptNeedles(target)) == 0 {
		return "", false, nil
	}
	matches, err := pfmchat.Find(
		context.Background(),
		firstRuntime(runtimes),
		pfmchat.FindRequest{Excerpt: target, Self: pfmchat.AskingSession(), Complete: true},
	)
	if err != nil {
		if errors.Is(err, pfmchat.ErrNoExcerptMatch) || errors.Is(err, pfmchat.ErrNoTranscriptRegistry) {
			return "", false, nil
		}
		return "", false, err
	}
	matches = deduplicateTranscriptMatches(matches)
	match := matches[0]
	if len(matches) > 1 && matches[1].Hits == match.Hits {
		return "", false, fmt.Errorf(
			"excerpt is ambiguous between %s and %s",
			match.ID,
			matches[1].ID,
		)
	}
	return match.ID, true, nil
}

// deduplicateTranscriptMatches collapses account or registry copies of one
// session before the ambiguity check. Find already orders matches by best hit
// count and then path, so retaining the first row preserves that deterministic
// winner while distinct session IDs remain candidates for ambiguity.
func deduplicateTranscriptMatches(matches []pfmchat.TranscriptMatch) []pfmchat.TranscriptMatch {
	unique := matches[:0]
	seen := make(map[string]bool, len(matches))
	for _, match := range matches {
		if seen[match.ID] {
			continue
		}
		seen[match.ID] = true
		unique = append(unique, match)
	}
	return unique
}

func sessionToken(value string) bool {
	if value == "" {
		return false
	}
	for _, character := range value {
		if (character < 'a' || character > 'z') &&
			(character < 'A' || character > 'Z') &&
			(character < '0' || character > '9') &&
			character != '-' && character != '_' {
			return false
		}
	}
	return true
}

// composeTranscriptIDFromPath is the cmd seam for compose's canonical, currently
// unexported transcriptIDFromPath. Exporting that helper requires a compose edit,
// which this package-scoped change cannot make.
func composeTranscriptIDFromPath(path string) string {
	return strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
}
