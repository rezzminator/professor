package gather

import (
	"slices"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// codexOwnPairs are the screens of the chats that run on an app server of their own, told from their
// command lines. Such a screen and its server are one chat: the server holds the rollout, so it is the
// chat's process, and only its screen's command line says what it resumed.
type codexOwnPairs struct {
	screens  map[int]bool     // the screens whose server is listed: not chats of their own
	attached map[int][]string // server pid: its screen's command line
}

func codexOwnPairsOf(cmdlines map[int][]string, binaries []string) codexOwnPairs {
	screens, servers := map[string]int{}, map[string]int{}
	for pid, cmdline := range cmdlines {
		if socket, server := pfmengine.CodexOwnSocket(cmdline); socket == "" || !IsCodexCommand(cmdline, binaries...) {
			continue
		} else if server {
			servers[socket] = pid
		} else {
			screens[socket] = pid
		}
	}
	own := codexOwnPairs{screens: map[int]bool{}, attached: map[int][]string{}}
	for socket, screen := range screens {
		if server, found := servers[socket]; found {
			own.screens[screen], own.attached[server] = true, cmdlines[screen]
		}
	}
	return own
}

// CodexScreenOf is the screen attached to the app server crosschat runs for one Codex chat at pid, 0 when
// pid is no such server or no screen is on it.
func CodexScreenOf(proc ProcFS, pid int) int {
	argv, err := proc.Cmdline(pid)
	if err != nil {
		return 0 // gone, or another user's: no server of a chat of ours
	}
	socket, server := pfmengine.CodexOwnSocket(argv)
	if !server {
		return 0
	}
	pids, err := proc.PIDs()
	if err != nil {
		return 0
	}
	for _, other := range pids {
		argv, err := proc.Cmdline(other)
		if err != nil {
			continue
		}
		if attached, isServer := pfmengine.CodexOwnSocket(argv); attached == socket && !isServer {
			return other
		}
	}
	return 0
}

// ThroughCodexScreen is chain, a process and its ancestors, followed by the screen's where it passes a
// chat's own app server: the hooks and tool shells of such a chat run under the server, which is beside the
// chat's seat host, while the screen runs under it.
func ThroughCodexScreen(proc ProcFS, chain []int) []int {
	for _, pid := range chain {
		screen := CodexScreenOf(proc, pid)
		if screen == 0 {
			continue
		}
		through := slices.Clone(chain)
		// An ancestor that cannot be read ends the screen's chain, as the top of the tree does.
		_, _ = walkLineage(proc, screen, func(_, at int) bool {
			if at <= 1 {
				return true
			}
			through = append(through, at)
			return false
		})
		return through
	}
	return chain
}
