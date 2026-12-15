package installer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// PluginPrePushMarker is the line that makes a pre-push hook pfm's own: a
// plugin checkout's hook carrying it is rewritten when its content drifts, any
// other pre-push there is foreign and left alone.
const PluginPrePushMarker = "# pfm-owned: pre-push leak gate for a plugin checkout (pfm install rewrites this file)"

// Plugin pre-push gate states.
const (
	PluginGateArmed      = "armed"
	PluginGateUnwired    = "unwired"
	PluginGateForeign    = "foreign"
	PluginGateUnresolved = "unresolved"
)

// PluginPrePush is one plugin checkout's push-time leak gate: its repository,
// the hook file it would run, the state and, for foreign or unresolved, why.
type PluginPrePush struct {
	Name   string
	Repo   string
	Hook   string
	State  string
	Detail string
}

// PluginPrePushHook is the hook a plugin checkout runs: a thin exec into the
// clone's .githooks/pre-push, which scans the plugin repository with the
// clone's leak-check.sh and terms file.
func PluginPrePushHook(clone string) []byte {
	quoted := "'" + strings.ReplaceAll(clone, "'", `'\''`) + "'"
	return []byte("#!/usr/bin/env bash\n" + PluginPrePushMarker + "\n" +
		"PFM_LEAK_CHECK_ROOT=" + quoted + " exec " + quoted + "/.githooks/pre-push \"$@\"\n")
}

// InspectPluginPrePush reads the push-time gate of every initialised plugin
// checkout under clone/plugins: a directory whose own `git rev-parse
// --show-toplevel` is itself (the in-tree plugins/professor is not a repository
// and is not listed). A read that fails is a row in state unresolved, never absence.
func InspectPluginPrePush(ctx context.Context, runner deps.Runner, clone string) ([]PluginPrePush, error) {
	entries, err := os.ReadDir(filepath.Join(clone, "plugins"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list plugin checkouts in %s: %w", clone, err)
	}
	want := PluginPrePushHook(clone)
	var gates []PluginPrePush
	for _, entry := range entries {
		dir := filepath.Join(clone, "plugins", entry.Name())
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err != nil {
			continue
		}
		gate := PluginPrePush{Name: entry.Name(), Repo: dir}
		git := func(args ...string) (string, int, error) {
			result, err := runner.Run(ctx, append([]string{"git", "-C", dir}, args...), deps.RunOptions{})
			if err != nil {
				return "", 0, err
			}
			return strings.TrimSpace(string(result.Stdout)), result.ExitCode, nil
		}
		top, code, err := git("rev-parse", "--show-toplevel")
		if err == nil && code == 0 {
			if same, sameErr := sameDirectory(top, dir); sameErr != nil {
				err = sameErr
			} else if !same {
				continue // inside another repository: not a checkout of its own
			}
		}
		if err != nil || code != 0 {
			gate.State, gate.Detail = PluginGateUnresolved, gitFailureDetail(
				[]string{"rev-parse", "--show-toplevel"}, code, err)
			gates = append(gates, gate)
			continue
		}
		// effective value, global included: git ignores the common-dir hook whenever any core.hooksPath is set
		hooksPathArgs := []string{"config", "--get", "core.hooksPath"}
		if value, code, err := git(hooksPathArgs...); err != nil || code > 1 {
			gate.State, gate.Detail = PluginGateUnresolved, gitFailureDetail(hooksPathArgs, code, err)
		} else if value != "" {
			gate.State, gate.Detail = PluginGateForeign, "core.hooksPath="+value
		} else if common, code, err := git("rev-parse", "--git-common-dir"); err != nil || code != 0 || common == "" {
			gate.State, gate.Detail = PluginGateUnresolved, gitFailureDetail(
				[]string{"rev-parse", "--git-common-dir"}, code, err)
		} else {
			// the hooks directory under the common git dir is what --git-path hooks names while core.hooksPath is unset;
			// for a submodule it lands under the clone's .git/modules/. Git prints it relative to -C.
			if !filepath.IsAbs(common) {
				common = filepath.Join(dir, common)
			}
			gate.Hook = filepath.Join(common, "hooks", "pre-push")
			gate.State, gate.Detail = classifyPluginHook(gate.Hook, want)
		}
		gates = append(gates, gate)
	}
	return gates, nil
}

// gitFailureDetail names the git command that ran and how it ended: exit code, then error if any.
func gitFailureDetail(args []string, code int, err error) string {
	if err != nil {
		return fmt.Sprintf("git %s: exit %d: %v", strings.Join(args, " "), code, err)
	}
	return fmt.Sprintf("git %s: exit %d", strings.Join(args, " "), code)
}

func sameDirectory(a, b string) (bool, error) {
	resolvedA, err := filepath.EvalSymlinks(a)
	if err != nil {
		return false, err
	}
	resolvedB, err := filepath.EvalSymlinks(b)
	if err != nil {
		return false, err
	}
	return resolvedA == resolvedB, nil
}

func classifyPluginHook(hook string, want []byte) (state, detail string) {
	content, err := os.ReadFile(hook)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return PluginGateUnwired, "no pre-push hook"
	case err != nil:
		return PluginGateUnresolved, fmt.Sprintf("read %s: %v", hook, err)
	case !bytes.Contains(content, []byte(PluginPrePushMarker)):
		return PluginGateForeign, "a pre-push hook pfm does not own"
	}
	info, err := os.Stat(hook)
	if err != nil {
		return PluginGateUnresolved, fmt.Sprintf("inspect %s: %v", hook, err)
	}
	if !bytes.Equal(content, want) || info.Mode().Perm()&0o111 == 0 {
		return PluginGateUnwired, "pfm's hook drifted"
	}
	return PluginGateArmed, ""
}

// wirePluginPrePushGates installs the pfm-owned pre-push hook in each plugin
// checkout of the clone, on a checkout host only: the hook execs the clone's
// leak-check, which no plugin repository carries. A foreign hook or a
// plugin-set core.hooksPath is left alone and reported.
func (installer *engine) wirePluginPrePushGates(ctx context.Context) error {
	if !installer.options.ClaudePluginsFromCheckout {
		return nil
	}
	clone, err := installer.globalSourceRepoRoot()
	if err != nil {
		return fmt.Errorf("plugin pre-push gates: resolve source clone: %w", err)
	}
	if PluginPrePushFenced(clone) {
		installer.skip("plugin pre-push gates not wired — the fence mounts git read-only; the host install wires them")
		return nil
	}
	gates, err := InspectPluginPrePush(ctx, installer.processRunner(), clone)
	if err != nil {
		return err
	}
	var failures []error
	for _, gate := range gates {
		switch gate.State {
		case PluginGateArmed:
			installer.ok("pre-push gate armed in plugin " + gate.Name + " (" + gate.Hook + ")")
		case PluginGateForeign:
			installer.skip("pre-push gate not wired in plugin " + gate.Name + " — left alone: " + gate.Detail)
		case PluginGateUnresolved:
			// advisory hook: doctor rates this a warning, so it never fails the run
			installer.warn("pre-push gate in plugin "+gate.Name+" unresolved: "+gate.Detail, errors.New(gate.Detail))
		default:
			hook := gate.Hook
			failures = append(
				failures,
				installer.change("install pre-push leak gate in plugin "+gate.Name+" ("+hook+")", func() error {
					if err := os.MkdirAll(filepath.Dir(hook), 0o755); err != nil {
						return fmt.Errorf("create hooks directory for %s: %w", hook, err)
					}
					if err := os.WriteFile(hook, PluginPrePushHook(clone), 0o755); err != nil {
						return fmt.Errorf("write %s: %w", hook, err)
					}
					return os.Chmod(hook, 0o755)
				}),
			)
		}
	}
	return errors.Join(failures...)
}

// PluginPrePushFenced reports a clone whose git directory the fence mounts
// read-only: install wires no plugin pre-push hook there, so doctor claims none.
func PluginPrePushFenced(clone string) bool { _, fenced := paths.DevRepoGitDir(clone); return fenced }

// LocalHooksPathArgs is the git arguments reading a repository's own
// core.hooksPath: a global ~/.gitconfig value is not the owner pointing this
// clone elsewhere, so only the repo-local one counts.
func LocalHooksPathArgs() []string { return []string{"config", "--local", "--get", "core.hooksPath"} }

// skipOtherHooksPath reports a clone whose core.hooksPath holds another value:
// the owner's choice, never overwritten, always named.
func (installer *engine) skipOtherHooksPath(repo, actual string) bool {
	if actual == "" {
		return false
	}
	installer.skip(
		"pre-push gate not armed in " + repo + " — core.hooksPath=" + actual + " is set; left alone (want .githooks)",
	)
	return true
}

// PrePushGateArmed reports whether a recorded core.hooksPath value resolves
// to repository's shipped .githooks directory — a relative spelling
// (git's own default reading) and its absolute equivalent are the same
// armed state. Both the install-time arm step (armSourceRepoPrePushGate,
// update_metadata.go) and `pfm doctor`'s inspectPrePushGateWithRunner compare through this one
// function, so a clone armed with either spelling is recognised the same
// way by both and install never rewrites an already-armed clone.
func PrePushGateArmed(repository, actual string) bool {
	if actual == "" {
		return false
	}
	configured := actual
	if !filepath.IsAbs(configured) {
		configured = filepath.Join(repository, configured)
	}
	return filepath.Clean(configured) == filepath.Join(repository, ".githooks")
}
