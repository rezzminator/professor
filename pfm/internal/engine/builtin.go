package engine

import (
	"path/filepath"
)

// CodexNoDaemon is the Codex CLI flag (codex-cli 0.162.1) that runs a session in the TUI's own
// process instead of on the shared app-server daemon, so its hooks run under the pane that started it.
const CodexNoDaemon = "--no-daemon"

// ompName is omp's one spelling: its binary, and every name pfm shows.
const ompName = "omp"

func init() {
	Register(Descriptor{
		HerdrNativePrompt: true,
		ID:                Claude, Name: "Claude Code", Short: "Claude", LongName: "claude",
		Binary: "claude", BinaryPathHints: []string{"/claude/versions/", "/@anthropic-ai/claude-code/bin/"},
		SocketPrefix: "cc-",
		SessionEnv:   "CLAUDE_CODE_SESSION_ID",
		HomeEnv:      "CLAUDE_CONFIG_DIR",
		RootEnv:      "PFM_CLAUDE_ROOTS",
		DefaultRoots: claudeDefaultRoots,
	})
	Register(Descriptor{
		ID: Codex, Name: "Codex", Short: "Codex", LongName: "codex",
		Binary: "codex", BinaryPathHints: nil,
		SocketPrefix: "cx-",
		SessionEnv:   "CODEX_THREAD_ID",
		HomeEnv:      "CODEX_HOME",
		RootEnv:      "PFM_CODEX_ROOT",
		DefaultRoots: func(home string) []string { return []string{filepath.Join(home, ".codex")} },
	})
	Register(Descriptor{
		ID:              OpenCode,
		Name:            "OpenCode",
		Short:           "OpenCode",
		LongName:        "opencode",
		Binary:          "opencode",
		BinaryPathHints: nil,
		SocketPrefix:    "ox-",
		SessionEnv:      "", // OpenCode exports no session variable; whoami uses SocketPrefix
		HomeEnv:         "", // none today
		RootEnv:         "PFM_OPENCODE_ROOT",
		DefaultRoots:    func(home string) []string { return []string{filepath.Join(home, ".local", "share", "opencode")} },
	})
	Register(Descriptor{
		ID: OMP, Name: ompName, Short: ompName, LongName: ompName,
		Binary:       ompName,
		SocketPrefix: "om-",
		SessionEnv:   "PI_SESSION_ID",
		HomeEnv:      "PI_CODING_AGENT_DIR",
		RootEnv:      "PFM_OMP_ROOT",
		DefaultRoots: func(home string) []string { return []string{filepath.Join(home, ".omp", "agent")} },
	})
}

func claudeDefaultRoots(home string) []string {
	return []string{filepath.Join(home, ".claude", "projects")}
}
