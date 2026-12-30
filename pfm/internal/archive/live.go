package archive

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/lazyregexp"
	"github.com/rezzminator/professor/pfm/internal/resolve"
)

// uuidPattern matches a session id wherever one appears — an argv, a
// transcript pathname, a rollout filename.
var uuidPattern = lazyregexp.MustCompile(
	`[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}`,
)

// Live is one reading of the running chats.
type Live struct {
	// IDs are the chats that run, by lower-case session id.
	IDs map[string]struct{}
	// OMPUnknown says which running omp could not be tied to its chat, nil when every one was: with one unknown,
	// no omp chat is known to be closed.
	OMPUnknown error
}

func (live *Live) add(id string) { live.IDs[strings.ToLower(id)] = struct{}{} }

// ompUnknownCause is why an omp chat is left as it is while an omp runs that no reading ties to its chat.
func ompUnknownCause(unknown error) string {
	return fmt.Sprintf("it may be the chat of a running omp: %v", unknown)
}

// liveSessions is the runner's own live reading.
func (runner *Runner) liveSessions() (Live, error) {
	return LiveSessions(
		runner.proc,
		firstEngineRoot(runner.paths.Roots[pfmengine.Codex]),
		runner.paths.SIDDir,
		runner.paths.Roots[pfmengine.OMP],
		runner.codexBinary,
		runner.ompBinary,
	)
}

// LiveSessions is every chat that is running RIGHT NOW, by id.
//
// It is recomputed on every run and never read from a cached list: moving a
// transcript out from under a running chat either corrupts it or spawns a
// phantom, and a list that was true a minute ago is not a safety check.
//
// Independent readings, because no single one covers every engine:
//
//   - every process's argv, which carries `claude --resume <uuid>` and
//     `codex … resume <uuid>`;
//   - a codex process's OPEN rollout descriptor and its exported thread id,
//     which is all a fresh codex session ever states;
//   - an omp process's OPEN session files and the note omp keeps per terminal
//     (gather.ShownOMPSession), since the chat moves to a new session on /new
//     while its argv keeps the first, and a resumed one holds no file until it
//     writes;
//   - the sid crumbs, which map a live socket to the transcript its chat is
//     writing even when the process states nothing at all.
//
// A reading that could not run is reported as an error, never as an empty
// result: `archive --apply` treats this list as the whole safety gate between
// itself and a running chat's transcript, so a process table or sid directory
// that could not be read must refuse the decision rather than silently narrow
// it — the same law reap/proc.go's NewProcessTree applies to the process
// table. An omp that cannot be tied to its chat costs the omp chats alone
// (Live.OMPUnknown).
func LiveSessions(
	proc gather.ProcFS,
	codexHome string,
	sidDir string,
	ompRoots []string,
	binaries ...string, // the configured Codex command, then omp's
) (Live, error) {
	codexBinary, ompBinary := "", ""
	if len(binaries) > 0 {
		codexBinary = binaries[0]
	}
	if len(binaries) > 1 {
		ompBinary = binaries[1]
	}
	live := Live{IDs: make(map[string]struct{})}
	pids, err := proc.PIDs()
	if err != nil {
		return Live{}, fmt.Errorf("list processes for the live-session reading: %w", err)
	}
	sessionsRoot := filepath.Join(codexHome, "sessions")
	for _, pid := range pids {
		cmdline, err := proc.Cmdline(pid)
		if err != nil {
			continue
		}
		for _, argument := range cmdline {
			for _, id := range uuidPattern.FindAllString(argument, -1) {
				live.add(id)
			}
		}
		if gather.IsOMPCommand(cmdline, ompBinary) {
			if err := live.addOMP(proc, ompRoots, pid, cmdline); err != nil {
				live.OMPUnknown = errors.Join(live.OMPUnknown, fmt.Errorf("omp process %d: %w", pid, err))
			}
			continue
		}
		if !gather.IsCodexCommand(cmdline, codexBinary) {
			continue
		}
		if environment, err := proc.Environ(pid); err == nil {
			if id := resolve.ProcessEnvironment(environment).CodexThreadID; id != "" {
				live.add(id)
			}
		}
		links, err := proc.FDLinks(pid)
		if err != nil {
			continue
		}
		for _, link := range links {
			if !strings.HasPrefix(filepath.Clean(link.Target), sessionsRoot) {
				continue
			}
			for _, id := range uuidPattern.FindAllString(link.Target, -1) {
				live.add(id)
			}
		}
	}

	entries, err := os.ReadDir(sidDir)
	if os.IsNotExist(err) {
		// No chat has ever spawned on this box, so there is nothing to read —
		// genuine absence, not a failed reading.
		return live, nil
	}
	if err != nil {
		return Live{}, fmt.Errorf("read the sid crumb directory %s: %w", sidDir, err)
	}
	for _, entry := range entries {
		if _, _, ok := gather.ParseCrumbName(entry.Name()); !ok {
			continue
		}
		content, err := os.ReadFile(filepath.Join(sidDir, entry.Name()))
		if err != nil {
			continue
		}
		for _, id := range uuidPattern.FindAllString(string(content), -1) {
			live.add(id)
		}
	}
	return live, nil
}

// addOMP adds the chats the omp process pid has open. The error is a chat on its screen that nothing names, or
// open files that could not be read; a process that ended since the listing has neither.
func (live *Live) addOMP(proc gather.ProcFS, roots []string, pid int, cmdline []string) error {
	links, err := proc.FDLinks(pid)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("its open files could not be read: %w", err)
	}
	held := false
	for _, link := range links {
		if id, ok := pfmengine.OMPFileID(link.Target); ok {
			live.add(id)
			held = true
		}
	}
	if held || !pfmengine.OMPOpensScreen(cmdline[1:]) {
		return nil
	}
	id, err := gather.ShownOMPSession(proc, roots, pid, links)
	if err != nil {
		return fmt.Errorf("the chat on its screen could not be read: %w", err)
	}
	if id == "" {
		return errors.New("neither an open file nor its terminal's note names the chat on its screen")
	}
	live.add(id)
	return nil
}
