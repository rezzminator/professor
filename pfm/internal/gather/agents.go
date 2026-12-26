package gather

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// DetectAgents returns strict session identities for Claude processes using a
// non-primary config directory, plus every Claude daemon job. The warnings
// name each daemon-job record that exists but could not be read — a job the
// scan failed to see, never one it proved absent.
func DetectAgents(proc ProcFS, home string, panes []ProbePane, binaries ...string) ([]Agent, []string, error) {
	cmdlines, err := processCmdlines(proc)
	if err != nil {
		return nil, nil, fmt.Errorf("list processes for agent scan: %w", err)
	}
	return detectAgentsFrom(cmdlines, proc, home, panes, binaries...)
}

// detectAgentsFrom is DetectAgents over an already-fetched pid->cmdline
// snapshot — see processCmdlines.
func detectAgentsFrom(
	cmdlines map[int][]string,
	proc ProcFS,
	home string,
	panes []ProbePane, binaries ...string,
) ([]Agent, []string, error) {
	pids := sortedPIDs(cmdlines)
	paneByPID := panesByPID(panes)
	primaryRoot := filepath.Clean(filepath.Join(home, ".claude"))
	seenSessions := make(map[string]struct{})
	agents := make([]Agent, 0)
	var warnings []string

	for _, pid := range pids {
		cmdline := cmdlines[pid]
		if !IsClaudeCommand(cmdline, binaries...) {
			continue
		}
		sessionIDs := ClaudeSessionIDs(cmdline)
		environment, err := proc.Environ(pid)
		if err != nil {
			// Gone since the listing, or another user's process (macOS SIP
			// too): no agent of this user's to find. Anything else is a
			// failure to look.
			if !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, fs.ErrPermission) {
				warnings = append(warnings, fmt.Sprintf(
					"claude process %d environment unreadable; an agent session there may be missing: %v", pid, err,
				))
			}
			continue
		}
		// A Claude started outside pfm carries no CLAUDE_CONFIG_DIR, or the
		// login default; either way no pfm crumb names it, so a session in its
		// argv makes it no agent. Its dir stays what it truly runs on.
		configDir := environment["CLAUDE_CONFIG_DIR"]
		outsideFleet := configDir == "" ||
			claudelaunch.InheritedConfigDir(func(name string) string { return environment[name] })
		if configDir == "" {
			configDir = primaryRoot
		}
		stat, _ := proc.Stat(pid)
		if len(sessionIDs) == 0 || outsideFleet || filepath.Clean(configDir) == primaryRoot {
			// Most Claude daemon jobs run in a pre-started spare whose argv
			// names no session; the session it claimed lives only in Claude's
			// own per-process record. A job is an agent on every config dir,
			// the primary one included, because no pane crumb ever names it.
			record, err := readClaudeProcessRecord(configDir, pid)
			if err != nil {
				warnings = append(warnings, err.Error())
			}
			if !record.backgroundJob(pid, stat.StartTime) {
				continue
			}
			sessionIDs = []string{record.SessionID}
		}

		pane, paneFound := paneForProcess(proc, pid, paneByPID)
		for _, sessionID := range sessionIDs {
			if _, duplicate := seenSessions[sessionID]; duplicate {
				continue
			}
			seenSessions[sessionID] = struct{}{}
			agent := Agent{
				PID:       pid,
				ParentPID: stat.ParentPID,
				SessionID: sessionID,
				ConfigDir: configDir,
				StartTime: stat.StartTime,
			}
			if paneFound {
				agent.PanePID = pane.PID
				agent.Socket = pane.Socket
				agent.PaneID = pane.PaneID
			}
			agents = append(agents, agent)
		}
	}
	sort.Slice(agents, func(left, right int) bool {
		return agents[left].SessionID < agents[right].SessionID
	})
	return agents, warnings, nil
}

// IsClaudeCommand reports whether an argv belongs to a Claude Code process.
// The reaper asks the same question the agent scan does — a process tree
// hosting a chat is not a process tree hosting somebody's dev server — so
// there is one spelling of it (K3).
func IsClaudeCommand(cmdline []string, binaries ...string) bool {
	return pfmengine.MatchCommand(pfmengine.Claude, cmdline, true, binaries...)
}

// IsCodexCommand reports whether an argv belongs to a Codex process.
func IsCodexCommand(cmdline []string, binaries ...string) bool {
	return pfmengine.MatchCommand(pfmengine.Codex, cmdline, false, binaries...)
}

// ClaudeSessionIDs is every session a Claude argv names, in the forms Claude
// takes one: --session-id and --resume (or -r) as a separate word or with "=",
// the value a session UUID or a transcript path whose base name is one. A
// session id elsewhere in argv (a prompt, a path argument) names nothing.
func ClaudeSessionIDs(cmdline []string) []string {
	seen := make(map[string]struct{})
	sessionIDs := make([]string, 0, 2)
	for index := 1; index < len(cmdline); index++ {
		argument := cmdline[index]
		var value string
		switch {
		case argument == "--session-id" || argument == "--resume" || argument == "-r":
			if index+1 >= len(cmdline) {
				continue
			}
			index++
			value = cmdline[index]
		case strings.HasPrefix(argument, "--session-id="):
			value = strings.TrimPrefix(argument, "--session-id=")
		case strings.HasPrefix(argument, "--resume="):
			value = strings.TrimPrefix(argument, "--resume=")
		default:
			continue
		}
		value = strings.TrimSuffix(filepath.Base(value), filepath.Ext(value))
		if !pfmengine.IsUUID(value) {
			continue
		}
		if _, duplicate := seen[value]; duplicate {
			continue
		}
		seen[value] = struct{}{}
		sessionIDs = append(sessionIDs, value)
	}
	return sessionIDs
}
