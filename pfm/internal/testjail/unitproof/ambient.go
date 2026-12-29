package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"github.com/rezzminator/professor/pfm/internal/paths"
)

// ambientKeep are the caller's variables a test binary still gets; every other one is dropped.
// PFM_TEST_TIER is the run's own word to a jail-tagged binary (run.go).
var ambientKeep = []string{
	"PFM_TEST_ARTIFACT_DIR", "PFM_DEV_FENCE", "GITHUB_ACTIONS", "RUNNER_ENVIRONMENT", paths.EnvTestTier,
}

const ambientUmask = 0o002

func ambientDir(out string) string { return filepath.Join(out, "ambient") }

func ambientBin(out string) string { return filepath.Join(ambientDir(out), "bin") }

func testProfiles(out string) string { return filepath.Join(out, "profile") }

func tripwireLog(out string) string { return filepath.Join(out, "tripwire.log") }

// ambientEnv is what a lived-in machine would hand a test binary, every location under out. The one place a
// variable of the test binaries' environment is set.
func ambientEnv(out string, env paths.Env) []string {
	dir, home, bin := ambientDir(out), filepath.Join(ambientDir(out), "home"), ambientBin(out)
	set := []string{
		"HOME=" + home, "PATH=" + bin, "HERDR_BIN_PATH=" + filepath.Join(bin, "herdr"), "CLAUDECODE=1",
		"CLAUDE_CONFIG_DIR=" + filepath.Join(home, ".claude"), "CODEX_HOME=" + filepath.Join(home, ".codex"),
		"TMUX=" + filepath.Join(dir, "tmux", "default") + ",4242,0", "TMUX_PANE=%9",
		"SHELL=" + filepath.Join(bin, "zsh"),
	}
	for _, name := range ambientKeep {
		if value, ok := env.Lookup(name); ok {
			set = append(set, name+"="+value)
		}
	}
	return set
}

// tripwireScript stands behind every name of the caller's PATH. bash, as its PATH holds only tripwires: an
// argv's newlines fold to spaces, one log line a call.
const tripwireScript = `#!/bin/bash
a="$*"; a="${a//$'\n'/ }"
printf '%%s\t%%s\n' "${0##*/}" "$a" >> '%s'
echo "UNIT-PROOF TRIPWIRE ${0##*/} $a" >&2
exit 97
`

var toolName = regexp.MustCompile(`^[A-Za-z0-9_+-][A-Za-z0-9._+-]*$`)

// plantAmbient makes the empty home, the tripwire and its link under every executable name on searchPath.
func plantAmbient(out, searchPath string) error {
	for _, dir := range []string{"bin", "home", "tmux"} {
		if err := os.MkdirAll(filepath.Join(ambientDir(out), dir), 0o755); err != nil {
			return fmt.Errorf("plant the ambient: %w", err)
		}
	}
	if err := os.MkdirAll(testProfiles(out), 0o755); err != nil {
		return fmt.Errorf("plant the ambient: %w", err)
	}
	tripwire := filepath.Join(ambientDir(out), "tripwire")
	// a program started meanwhile would inherit the open file and keep the kernel from running it (ETXTBSY)
	syscall.ForkLock.RLock()
	err := os.WriteFile(tripwire, fmt.Appendf(nil, tripwireScript, tripwireLog(out)), 0o755)
	syscall.ForkLock.RUnlock()
	if err != nil {
		return fmt.Errorf("plant the tripwire: %w", err)
	}
	planted := map[string]bool{}
	for _, dir := range strings.Split(searchPath, ":") {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue // a PATH entry that is no readable directory hands a shell no tool either
		}
		for _, entry := range entries {
			name := entry.Name()
			if planted[name] || !toolName.MatchString(name) {
				continue
			}
			info, err := os.Stat(filepath.Join(dir, name))
			if err != nil || info.IsDir() || info.Mode()&0o111 == 0 {
				continue // a dangling link or a plain file is no tool
			}
			if err := os.Symlink(tripwire, filepath.Join(ambientBin(out), name)); err != nil {
				return fmt.Errorf("plant the tripwire %s: %w", name, err)
			}
			planted[name] = true
		}
	}
	return nil
}
