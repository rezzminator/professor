package themesync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
)

// restoreOmpHome puts each slot still naming the theme back to its snapshot
// value, or unsets it, then removes the theme file or puts the user's own
// back. A slot the user has since pointed elsewhere is left, and named in note.
func (s *session) restoreOmpHome(ctx context.Context, home string, snapshot ompSnapshot) (note string, err error) {
	if _, err := os.Stat(home); errors.Is(err, os.ErrNotExist) {
		return home + " is gone", nil
	}
	values, _, err := ompSlotValues(home)
	if err != nil {
		return "", err
	}
	var notes []string
	for _, slot := range ompSlots {
		prior, wasSet := snapshot.Slots[slot]
		switch value, set := values[slot]; {
		case value == prior && set == wasSet: // never pointed at the theme
		case value != ompThemeName:
			notes = append(notes, slot+" changed by hand since, left as it is")
		case !wasSet:
			err = s.ompConfig(ctx, home, "reset", slot)
		default:
			var quoted []byte // JSON, so omp takes a name with spaces or quotes as it is
			if quoted, err = json.Marshal(prior); err == nil {
				err = s.ompConfig(ctx, home, "set", slot, string(quoted))
			}
		}
		if err != nil {
			return "", err
		}
	}
	path := ompThemePath(home)
	if snapshot.Backup != "" {
		content, err := os.ReadFile(snapshot.Backup)
		if err != nil {
			return "", fmt.Errorf("themesync: read %s: %w", snapshot.Backup, err)
		}
		return strings.Join(notes, "; "), s.replaceFile(path, content)
	}
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return strings.Join(notes, "; "), nil
	}
	return strings.Join(notes, "; "), s.removeFile(path)
}

func (s *session) restoreOmp(ctx context.Context) SurfaceResult {
	if len(s.state.Omp) == 0 {
		return s.absent(surfaceOmp, "", "nothing applied")
	}
	homes := slices.Sorted(maps.Keys(s.state.Omp))
	path := ompThemePath(homes[0])
	var notes []string
	var failures error
	for _, home := range homes {
		note, err := s.restoreOmpHome(ctx, home, s.state.Omp[home])
		if err != nil {
			failures = errors.Join(failures, err)
			continue
		}
		if note != "" {
			notes = append(notes, note)
		}
		delete(s.state.Omp, home)
	}
	if failures != nil {
		return s.failed(surfaceOmp, path, failures)
	}
	return s.result(surfaceOmp, VerdictRestored, path, strings.Join(notes, "; "))
}
