package gather

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// SessionFromCrumb is the session a pane's breadcrumb names, else its socket's; "" for neither.
func SessionFromCrumb(sidDir, socket, pane string) (string, string, error) {
	for _, name := range []string{socket + "." + pane, socket} {
		id, transcript, found, err := readSessionCrumb(filepath.Join(sidDir, name))
		if err != nil {
			return "", "", err
		}
		if !found {
			continue
		}
		return id, transcript, nil
	}
	return "", "", nil
}

// ErrInvalidPaneCrumb reports a socket/pane pair that cannot name one exact
// pane breadcrumb under gather's strict filename grammar.
var ErrInvalidPaneCrumb = errors.New("invalid pane breadcrumb name")

// SessionFromPaneCrumb reads only the exact pane binding. It deliberately has
// no socket-level fallback: split callers must prove which pane owns an ID.
func SessionFromPaneCrumb(sidDir, socket, pane string) (string, string, error) {
	if !filepath.IsAbs(sidDir) {
		return "", "", fmt.Errorf("pane breadcrumb directory %q is not absolute", sidDir)
	}
	name := socket + "." + pane
	parsedSocket, parsedPane, ok := ParseCrumbName(name)
	if pane == "" || !ok || parsedSocket != socket || parsedPane != pane {
		return "", "", fmt.Errorf("%w: socket %q pane %q", ErrInvalidPaneCrumb, socket, pane)
	}
	id, transcript, _, err := readSessionCrumb(filepath.Join(sidDir, name))
	return id, transcript, err
}

func readSessionCrumb(path string) (id, transcript string, found bool, err error) {
	content, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", "", false, nil
		}
		return "", "", false, fmt.Errorf("read reload breadcrumb %q: %w", path, err)
	}
	transcript = strings.TrimSpace(string(content))
	if transcript == "" {
		return "", "", false, nil
	}
	id = strings.TrimSuffix(filepath.Base(transcript), filepath.Ext(transcript))
	return id, transcript, true, nil
}
