package config

import (
	"fmt"
	"strings"
)

// checkClaudeStatusLine refuses a claude.statusLine that cannot apply: one in an account block, since
// the status line is the machine's, and one holding a NUL byte, which no shell runs.
func checkClaudeStatusLine(raw *string, path, scope string, index int) error {
	if raw == nil {
		return nil
	}
	if index >= 0 {
		return fmt.Errorf(
			"config %s: %s.statusLine is machine-wide: set %s", path, configScope(scope, index), KeyClaudeStatusLine,
		)
	}
	if strings.ContainsRune(*raw, '\x00') {
		return fmt.Errorf("config %s: %s must not contain NUL", path, KeyClaudeStatusLine)
	}
	return nil
}

// applyClaudeStatusLine sets claude.statusLine, kept verbatim but for surrounding blanks, as
// claude.binary is kept; an empty or blank value is unset, so the launch runs pfm's own status line
// and the key's source stays the default.
func applyClaudeStatusLine(target *ClaudePrefs, raw *string, sources map[string]Source) {
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return
	}
	target.StatusLine = strings.TrimSpace(*raw)
	sources[KeyClaudeStatusLine] = SourceFile
}
