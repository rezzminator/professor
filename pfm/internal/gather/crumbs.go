package gather

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

const maxCrumbNameLength = 128

// ParseCrumbName validates the strict crumb filename grammar.
func ParseCrumbName(name string) (socket, paneID string, ok bool) {
	if _, ok := pfmengine.FromSocket(name); !ok {
		return "", "", false // the cheap refusal: a crumb's name starts with its socket's
	}
	if len(name) > maxCrumbNameLength || strings.ContainsAny(name, "/\x00\n\r\t") {
		return "", "", false
	}

	socket = name
	if marker := strings.LastIndex(name, ".%"); marker >= 0 {
		socket = name[:marker]
		number := name[marker+2:]
		if number == "" || !allDigits(number) {
			return "", "", false
		}
		paneID = "%" + number
	}
	if !validCrumbSocket(socket) {
		return "", "", false
	}
	return socket, paneID, true
}

func validCrumbSocket(socket string) bool {
	if strings.HasPrefix(socket, "cc-new-") {
		name := strings.TrimPrefix(socket, "cc-new-")
		if name == "" {
			return false
		}
		for _, character := range name {
			if (character < 'a' || character > 'z') &&
				(character < 'A' || character > 'Z') &&
				(character < '0' || character > '9') &&
				character != '_' &&
				character != '-' {
				return false
			}
		}
		return true
	}

	parts := strings.Split(socket, "-")
	if len(parts) != 4 {
		return false
	}
	if _, ok := pfmengine.FromSocket(socket); !ok {
		return false
	}
	return allDigits(parts[1]) && allDigits(parts[2]) && allDigits(parts[3])
}

func allDigits(value string) bool {
	if value == "" {
		return false
	}
	for _, character := range value {
		if character < '0' || character > '9' {
			return false
		}
	}
	return true
}

// ReadCrumbs reads valid crumbs and removes pane crumbs whose pane vanished.
func ReadCrumbs(sidDir string, panes []ProbePane) (CrumbProbe, error) {
	return scanCrumbs(sidDir, panes, true, nil)
}

// ReadCrumbsReadOnly reads live crumbs but leaves stale pane crumbs in place.
func ReadCrumbsReadOnly(sidDir string, panes []ProbePane) (CrumbProbe, error) {
	return scanCrumbs(sidDir, panes, false, nil)
}

// crumbNames is every crumb's name in sidDir, sorted, and how many names it
// holds: it holds thousands of other files, which cost no more than the read.
func crumbNames(sidDir string) (crumbs []string, seen int, returnErr error) {
	directory, err := os.Open(sidDir)
	if err != nil {
		return nil, 0, err
	}
	defer func() { returnErr = errors.Join(returnErr, directory.Close()) }()
	names, err := directory.Readdirnames(-1)
	for _, name := range names {
		if _, _, ok := ParseCrumbName(name); ok {
			crumbs = append(crumbs, name)
		}
	}
	slices.Sort(crumbs)
	return crumbs, len(names), err
}

// scanCrumbs reads sidDir's crumbs against panes. A pane crumb on a socket in
// unreadable is never swept: its pane may live on, unread. A crumb that cannot
// be read or swept costs that crumb only, named in Warnings.
func scanCrumbs(sidDir string, panes []ProbePane, sweep bool, unreadable map[string]string) (CrumbProbe, error) {
	var result CrumbProbe
	names, seen, err := crumbNames(sidDir)
	if errors.Is(err, fs.ErrNotExist) {
		return result, nil
	}
	if err != nil {
		return result, fmt.Errorf("read sid directory: %w", err)
	}

	livePanes := make(map[string]struct{}, len(panes))
	for index := range panes {
		pane := panes[index]
		livePanes[pane.Socket+"\x00"+pane.PaneID] = struct{}{}
	}

	result.FilesSeen, result.Ignored = seen, seen-len(names)
	for _, name := range names {
		socket, paneID, _ := ParseCrumbName(name)
		path := filepath.Join(sidDir, name)
		if info, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err == nil && !info.Mode().IsRegular() {
			result.Ignored++
			continue
		}
		if paneID != "" {
			if _, live := livePanes[socket+"\x00"+paneID]; !live {
				if _, unread := unreadable[socket]; sweep && !unread {
					if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
						result.Warnings = append(result.Warnings,
							fmt.Sprintf("stale pane crumb %s could not be removed; it stays: %v", path, err))
						continue
					}
					result.StaleSwept = append(result.StaleSwept, name)
				}
				continue
			}
		}

		content, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			result.Ignored++
			result.Warnings = append(result.Warnings,
				fmt.Sprintf("crumb %s unreadable; its chat may lack its transcript this scan: %v", path, err))
			result.Unread = append(result.Unread, Crumb{Filename: name, Socket: socket, PaneID: paneID})
			continue
		}
		transcriptPath := strings.TrimRight(string(content), "\r\n")
		if transcriptPath == "" {
			result.Ignored++
			continue
		}
		result.Crumbs = append(result.Crumbs, Crumb{
			Filename:       name,
			Socket:         socket,
			PaneID:         paneID,
			TranscriptPath: transcriptPath,
		})
		result.Accepted++
	}

	sort.Slice(result.Crumbs, func(left, right int) bool {
		return result.Crumbs[left].Filename < result.Crumbs[right].Filename
	})
	sort.Strings(result.StaleSwept)
	return result, nil
}
