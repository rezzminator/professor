package installer

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/deps"
)

// chatEnginePlugin is the plugin every chat verb of pfm runs on.
const chatEnginePlugin = "crosschat"

// initChatEngineSubmodule checks the chat engine out into a checkout host's source clone when an
// update brought only its registration: left empty, the listed plugin's gap would roll every update
// from a release older than the plugin back. A preview names the checkout and plans without it.
func (installer *engine) initChatEngineSubmodule(
	ctx context.Context, targets []ClaudePluginTarget, build ClaudePluginBuild,
) ([]ClaudePluginTarget, error) {
	index := slices.IndexFunc(targets, func(target ClaudePluginTarget) bool {
		return target.Own && target.Name == chatEnginePlugin && target.Uninitialised && !target.InstallOnly
	})
	if index < 0 {
		return targets, nil
	}
	if err := installer.initialiseChatEngineSubmodule(ctx, build.SourceRepo); err != nil {
		return targets, err
	}
	if !installer.apply {
		return slices.Delete(slices.Clone(targets), index, index+1), nil
	}
	return ClaudePluginTargets(build), nil
}

// initialiseChatEngineSubmodule checks the chat engine's submodule out in clone; a preview only says so.
func (installer *engine) initialiseChatEngineSubmodule(ctx context.Context, clone string) error {
	path := "plugins/" + chatEnginePlugin
	return installer.change("initialise submodule "+path+" in "+clone, func() error {
		return installer.runClaudePluginCommand(ctx, []string{
			"git", "-C", clone, "submodule", updateVerb, "--init", "--", path,
		}, deps.RunOptions{})
	})
}

// uninitialisedSubmodule reports whether the clone's .gitmodules registers
// plugins/{name} while that directory holds no .git: a submodule git never
// initialised, whose directory a clone without --recurse-submodules leaves
// empty. An unreadable .gitmodules reports false, leaving the plain no-checkout
// reason. The `path = ` lines are matched by hand, a quoted value unquoted:
// one key of git's config format needs no git process.
func uninitialisedSubmodule(clone, name string) bool {
	content, err := os.ReadFile(filepath.Join(clone, ".gitmodules"))
	if err != nil {
		return false
	}
	registered := false
	for line := range strings.SplitSeq(string(content), "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if ok && strings.TrimSpace(key) == "path" && strings.Trim(strings.TrimSpace(value), `"`) == "plugins/"+name {
			registered = true
		}
	}
	if !registered {
		return false
	}
	_, gitErr := os.Lstat(filepath.Join(clone, "plugins", name, ".git"))
	return errors.Is(gitErr, fs.ErrNotExist)
}
