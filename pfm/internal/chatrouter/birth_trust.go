package chatrouter

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"

	"github.com/BurntSushi/toml"

	"github.com/rezzminator/professor/pfm/internal/gitroot"
)

const codexUntrusted = "untrusted"

// codexFolderTrust is the launch arguments that mark directory trusted for this chat alone, so a Codex started
// where nobody sits does not stand at its folder question. A folder the person marked untrusted, or one under
// such a folder or in such a repository, gets none; neither does a home whose config cannot be read.
func codexFolderTrust(home, directory string) ([]string, error) {
	var config struct {
		Projects map[string]struct {
			Level string `toml:"trust_level"`
		} `toml:"projects"`
	}
	path := filepath.Join(home, "config.toml")
	if _, err := toml.DecodeFile(path, &config); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("read %s: %w; %s is left to Codex's folder question", path, err, directory)
	}
	folders := []string{filepath.Clean(directory)}
	if resolved, err := filepath.EvalSymlinks(directory); err == nil && resolved != folders[0] {
		folders = append(folders, resolved)
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("resolve %s: %w; it is left to Codex's folder question", directory, err)
	}
	for _, folder := range folders {
		for _, root := range []string{folder, gitroot.RepoRoot(folder)} {
			for current := root; ; current = filepath.Dir(current) {
				if config.Projects[current].Level == codexUntrusted {
					return nil, nil
				}
				if current == filepath.Dir(current) {
					break
				}
			}
		}
	}
	entries := ""
	for _, folder := range folders {
		key, err := json.Marshal(folder) // a JSON string is a TOML basic string
		if err != nil {
			return nil, fmt.Errorf("quote %s for Codex: %w", folder, err)
		}
		if entries != "" {
			entries += ","
		}
		entries += string(key) + `={trust_level="trusted"}`
	}
	return []string{"-c", "projects={" + entries + "}"}, nil
}
