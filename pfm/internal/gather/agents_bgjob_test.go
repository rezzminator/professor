package gather

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"syscall"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
)

// TestDetectAgentsFindsClaudeDaemonJobs pins the daemon-job door. Claude Code
// runs a backgrounded chat in a pre-started spare whose argv names no session
// ("claude bg-spare --bg-spare <claim socket>"); the session it claimed is
// only in <config>/sessions/<pid>.json. Missing it made pfm treat a running
// chat as dormant and resume it in a second process on the same session.
// The record is believed only for the very process that wrote it, and only
// when it says "bg".
func TestDetectAgentsFindsClaudeDaemonJobs(t *testing.T) {
	const jobSession = "66666666-7777-4888-8999-aaaaaaaaaaaa"
	const recycledSession = "77777777-8888-4999-8aaa-bbbbbbbbbbbb"
	const interactiveSession = "88888888-9999-4aaa-8bbb-cccccccccccc"
	const primaryJobSession = "99999999-aaaa-4bbb-8ccc-dddddddddddd"
	const firstSession = "aaaaaaaa-1111-4222-8333-444444444444"
	const typedSession = "bbbbbbbb-1111-4222-8333-444444444444"
	home := t.TempDir()
	configDir := filepath.Join(home, ".cc", "3")
	primaryDir := filepath.Join(home, ".claude")
	record := func(dir string, pid int, session, kind string, procStart uint64) {
		t.Helper()
		sessions := filepath.Join(dir, "sessions")
		if err := os.MkdirAll(sessions, 0o700); err != nil {
			t.Fatal(err)
		}
		body := `{"pid":` + strconv.Itoa(pid) + `,"sessionId":"` + session + `","cwd":"/work/app","procStart":"` +
			strconv.FormatUint(procStart, 10) + `","version":"2.1.275","kind":"` + kind + `","jobId":"66666666"}`
		if err := os.WriteFile(filepath.Join(sessions, strconv.Itoa(pid)+".json"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	spare := func(dir string, start uint64) fakeProcess {
		return fakeProcess{
			cmdline: []string{"claude bg-spare", "--bg-spare", "/tmp/cc-daemon/spare/c351c249.claim.sock"},
			environ: map[string]string{"CLAUDE_CONFIG_DIR": dir},
			stat:    ProcStat{ParentPID: 1, StartTime: start},
		}
	}
	// unreadable is a Claude process whose /proc environ read fails as the kernel fails it.
	unreadable := func(op string, pid int, errno syscall.Errno) fakeProcess {
		path := "/proc/" + strconv.Itoa(pid) + "/environ"
		return fakeProcess{cmdline: []string{"claude"}, environErr: &fs.PathError{Op: op, Path: path, Err: errno}}
	}
	record(configDir, 800, jobSession, "bg", 27840284)
	record(primaryDir, 801, primaryJobSession, "bg", 500)          // primary config dir: still a job
	record(configDir, 802, recycledSession, "bg", 111)             // pid recycled since the record was written
	record(configDir, 803, interactiveSession, "interactive", 222) // a pane chat: its crumb names it
	record(
		primaryDir,
		809,
		firstSession,
		"bg",
		600,
	) // the daemon's first job: no spare yet, its argv names it
	record(primaryDir, 810, typedSession, "interactive", 601) // a chat on the primary config dir: no job
	named := func(session string, start uint64) fakeProcess {
		process := spare(primaryDir, start)
		process.cmdline = []string{"claude", "--session-id", session}
		return process
	}
	proc := &fakeProcFS{processes: map[int]fakeProcess{
		809: named(firstSession, 600),
		810: named(typedSession, 601),
		800: spare(configDir, 27840284),
		801: spare(primaryDir, 500),
		802: spare(configDir, 999),
		803: spare(configDir, 222),
		804: spare(configDir, 333), // an unclaimed spare: no record at all
		805: spare(configDir, 444), // a record that exists but cannot be parsed
		// An environment the kernel would not hand over: a failure to look.
		806: unreadable("read", 806, syscall.EIO),
		// Another user's process, and one gone since the listing: no agent here.
		807: unreadable("open", 807, syscall.EACCES),
		808: unreadable("open", 808, syscall.ENOENT),
	}}
	corrupt := filepath.Join(configDir, "sessions", "805.json")
	if err := os.WriteFile(corrupt, []byte(`{"pid":805,"sessionId":`), 0o600); err != nil {
		t.Fatal(err)
	}

	agents, warnings, err := DetectAgents(proc, home, nil)
	if err != nil {
		t.Fatalf("DetectAgents() error = %v", err)
	}
	wantWarnings := []string{
		"claude process record " + corrupt + " malformed; a daemon job there may be missing: unexpected end of JSON input",
		"claude process 806 environment unreadable; an agent session there may be missing: " +
			"read /proc/806/environ: input/output error",
	}
	if !slices.Equal(warnings, wantWarnings) {
		t.Fatalf(
			"DetectAgents() warnings = %q, want %q — "+
				"a record or environment that failed to read is a job the scan could not see, not an absent one",
			warnings, wantWarnings,
		)
	}
	if len(agents) != 3 {
		t.Fatalf("DetectAgents() = %#v, want exactly the three live daemon jobs", agents)
	}
	if agents[0].SessionID != jobSession || agents[0].PID != 800 || agents[0].ParentPID != 1 ||
		agents[0].ConfigDir != configDir || agents[0].Socket != "" {
		t.Fatalf("DetectAgents()[0] = %#v, want pid 800 on %s with no pane", agents[0], configDir)
	}
	if agents[1].SessionID != primaryJobSession || agents[1].PID != 801 ||
		agents[1].ConfigDir != primaryDir {
		t.Fatalf("DetectAgents()[1] = %#v, want pid 801 on the primary config dir", agents[1])
	}
	if agents[2].SessionID != firstSession || agents[2].PID != 809 || agents[2].ConfigDir != primaryDir {
		t.Fatalf("DetectAgents()[2] = %#v, want pid 809 on the primary config dir", agents[2])
	}

	// Asked of one session, the same records answer the same way, never by leaving out one that could not be read.
	unread := "claude process record " + corrupt + " malformed; a daemon job there may be missing: unexpected end of JSON input"
	record(filepath.Join(home, "gone"), 890, jobSession, "bg", 1)
	for _, test := range []struct {
		name, dir, session string
		want               bool
		wantErr            string
	}{
		{"a running job beside an unreadable record", configDir, jobSession, true, ""},
		{"a job on the primary dir", primaryDir, primaryJobSession, true, ""},
		{"a session no record names", primaryDir, jobSession, false, ""},
		{"a recycled pid", configDir, recycledSession, false, unread},
		{"an interactive chat", configDir, interactiveSession, false, unread},
		{"a process that is gone", filepath.Join(home, "gone"), jobSession, false, ""},
		{"a dir with no records", filepath.Join(home, "none"), jobSession, false, ""},
	} {
		got, err := RunsBackgroundJob(proc, test.dir, test.session)
		gotErr := ""
		if err != nil {
			gotErr = err.Error()
		}
		if got != test.want || gotErr != test.wantErr {
			t.Errorf("%s: RunsBackgroundJob() = %t, %q; want %t, %q", test.name, got, gotErr, test.want, test.wantErr)
		}
	}
}

// TestDetectAgentsKeepsLoginDefaultClaudesOffTheAgentList: a Claude started
// outside pfm used to carry no CLAUDE_CONFIG_DIR and was never an agent; the
// login default must not turn it into one. Its dir stays the truth: an
// explicit value is an agent on it, and a daemon job is still found there.
func TestDetectAgentsKeepsLoginDefaultClaudesOffTheAgentList(t *testing.T) {
	const session = "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee"
	const jobSession = "bbbbbbbb-cccc-4ddd-8eee-ffffffffffff"
	home := t.TempDir()
	one := filepath.Join(home, ".cc", "1")
	for _, test := range []struct {
		name       string
		env        map[string]string
		wantAgents int
	}{
		{"neither set", map[string]string{}, 0},
		{"login default", map[string]string{"CLAUDE_CONFIG_DIR": one, claudelaunch.ConfigDirDefaultEnv: one}, 0},
		{"explicit", map[string]string{"CLAUDE_CONFIG_DIR": one}, 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			proc := &fakeProcFS{processes: map[int]fakeProcess{
				900: {
					cmdline: []string{"claude", "--session-id", session},
					environ: test.env,
					stat:    ProcStat{ParentPID: 1},
				},
			}}
			agents, _, err := DetectAgents(proc, home, nil)
			if err != nil || len(agents) != test.wantAgents {
				t.Fatalf("DetectAgents() = %#v, %v; want %d agents", agents, err, test.wantAgents)
			}
			if test.wantAgents == 1 && agents[0].ConfigDir != one {
				t.Fatalf("agent dir = %s, want %s", agents[0].ConfigDir, one)
			}
		})
	}
	sessions := filepath.Join(one, "sessions")
	if err := os.MkdirAll(sessions, 0o700); err != nil {
		t.Fatal(err)
	}
	body := `{"pid":901,"sessionId":"` + jobSession + `","procStart":"700","kind":"bg"}`
	if err := os.WriteFile(filepath.Join(sessions, "901.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	proc := &fakeProcFS{processes: map[int]fakeProcess{901: {
		cmdline: []string{"claude", "bg-spare", "--bg-spare", "/tmp/claim.sock"},
		environ: map[string]string{"CLAUDE_CONFIG_DIR": one, claudelaunch.ConfigDirDefaultEnv: one},
		stat:    ProcStat{ParentPID: 1, StartTime: 700},
	}}}
	agents, _, err := DetectAgents(proc, home, nil)
	if err != nil || len(agents) != 1 || agents[0].SessionID != jobSession || agents[0].ConfigDir != one {
		t.Fatalf("DetectAgents() = %#v, %v; want the daemon job on %s", agents, err, one)
	}
}
