package claudelaunch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/gitroot"
	"github.com/rezzminator/professor/pfm/internal/obs"
)

// SkillFiles names where Claude Code keeps a chat's user's own skill choices: the settings.json of
// ConfigDir, the .claude/settings.json and settings.local.json of Dir, the chat's directory, and the
// settings.local.json of the repository root above Dir (the main checkout's, from a linked worktree), where
// Claude Code keeps that file. "" reads none there.
type SkillFiles struct{ ConfigDir, Dir string }

func (files SkillFiles) paths() []string {
	var paths []string
	if files.ConfigDir != "" {
		paths = append(paths, filepath.Join(files.ConfigDir, "settings.json"))
	}
	if files.Dir != "" {
		project := filepath.Join(files.Dir, ".claude")
		paths = append(paths,
			filepath.Join(project, "settings.json"), filepath.Join(project, "settings.local.json"))
		if root := gitroot.RepoRoot(files.Dir); root != filepath.Clean(files.Dir) {
			paths = append(paths, filepath.Join(root, ".claude", "settings.local.json"))
		}
	}
	return paths
}

// InheritedDir is the directory of a chat pfm execs or starts where it stands, pfm's own; "" when it cannot
// be resolved, which is logged: the chat still launches, its directory's skill choices unread.
func InheritedDir() string {
	dir, err := os.Getwd()
	if err != nil {
		obs.Logger(context.Background()).Warn(
			"claudelaunch: launch directory unresolved; its skill choices are not read", obs.FieldErr, err.Error(),
		)
		return ""
	}
	return dir
}

// keepUserSkillChoices takes out of settings, still the shipped defaults, the skillOverrides entry of every
// skill one of files sets: a launch's --settings outranks those files, so a default carried there would
// override what the user chose in Claude Code. A file that cannot be read or parsed is logged and keeps the
// defaults, since what it chooses is unknown.
func keepUserSkillChoices(settings map[string]any, files SkillFiles) {
	skills, ok := settings[pfmconfig.KeyClaudeSkillOverrides].(map[string]any)
	if !ok {
		return
	}
	for _, path := range files.paths() {
		chosen, err := skillChoices(path)
		if err != nil {
			obs.Logger(context.Background()).Warn(
				"claudelaunch: skill choices unreadable; launching with the default skill entries",
				obs.FieldErr, err.Error(),
			)
			continue
		}
		for name, value := range chosen {
			if value != nil {
				delete(skills, name)
			}
		}
	}
}

// skillChoices is the skillOverrides of the settings file at path, none for an absent or empty file.
func skillChoices(path string) (map[string]any, error) {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("inspect %s: %w", path, err)
	}
	// A FIFO or a device would block the launch or never end.
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, nil
	}
	var settings struct {
		SkillOverrides map[string]any `json:"skillOverrides"`
	}
	if err := json.Unmarshal(raw, &settings); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return settings.SkillOverrides, nil
}
