package doctor

import (
	"bytes"
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/resolve"
	"github.com/rezzminator/professor/pfm/internal/stale"
)

// mcpProc is one fixture process: what each probe of it answers.
type mcpProc struct {
	argv       []string
	argvErr    error
	env        map[string]string
	envErr     error
	image      gather.FileID
	imageErr   error
	links      []gather.FDLink
	linkErr    error
	identity   gather.ProcessIdentity
	identErr   error
	aliveErr   error // what signal 0 answers
	wantReads  int
	wantProbes int
}

type mcpTable struct {
	procs         map[int]mcpProc
	pidsErr       error
	reads, probes map[int]int
	failRereads   bool // a second command read of a process fails
}

func (table *mcpTable) PIDs() ([]int, error) {
	return slices.Sorted(maps.Keys(table.procs)), table.pidsErr
}

func (table *mcpTable) Cmdline(pid int) ([]string, error) {
	table.reads[pid]++
	if table.failRereads && table.reads[pid] > 1 {
		return nil, errors.New("command probe failed")
	}
	return table.procs[pid].argv, table.procs[pid].argvErr
}

func (table *mcpTable) Environ(pid int) (map[string]string, error) {
	return table.procs[pid].env, table.procs[pid].envErr
}

func (table *mcpTable) FDLinks(pid int) ([]gather.FDLink, error) {
	return table.procs[pid].links, table.procs[pid].linkErr
}

func (*mcpTable) Stat(int) (gather.ProcStat, error) { return gather.ProcStat{}, nil }

func (table *mcpTable) Image(pid int) (gather.FileID, error) {
	return table.procs[pid].image, table.procs[pid].imageErr
}

// mcpIdentityTable also answers who a process is.
type mcpIdentityTable struct{ *mcpTable }

func (table mcpIdentityTable) ProcessIdentity(pid int) (gather.ProcessIdentity, error) {
	return table.procs[pid].identity, table.procs[pid].identErr
}

type mcpImagelessTable struct{ gather.ProcFS }

const mcpUID = uint32(1200)

var (
	mcpBare  = []string{"pfm", "mcp", "serve"}
	mcpStdio = []string{"pfm", "mcp", "serve", "--stdio"}
	mcpChat  = []string{"pfm", "mcp", "serve", "--stdio", "--family", "chat"}
)

// Every fixture pid in this file sits above any kernel's pid ceiling (Linux
// PID_MAX_LIMIT is 4194304): stale.Find skips the scanning process's own pid,
// so a small fixture pid equal to the test binary's pid — likely in a fresh
// fence container — would silently drop that row.
func newMCPServeDoctorFixture(t *testing.T) (config.Runtime, gather.FileID, gather.FileID) {
	t.Helper()
	home := t.TempDir()
	// The pfm binary whose file identity the check compares; nothing stats its mode or runs it.
	binary := filepath.Join(home, ".local", "bin", "pfm")
	writeFile(t, binary, "fixture")
	fresh := mustValue(gather.FileIDOf(binary))(t)
	replaced := fresh
	replaced.Inode++
	return config.Runtime{Paths: paths.Values{Home: home}}, fresh, replaced
}

// checkMCPServe runs the section over procs and compares its warning count and
// which lines it holds and lacks; identities picks the table that names owners.
func checkMCPServe(
	t *testing.T, runtime config.Runtime, table *mcpTable, identities, imageless bool,
	warnings int, want, lacks []string,
) {
	t.Helper()
	table.reads, table.probes = map[int]int{}, map[int]int{}
	alive := func(pid int) error {
		table.probes[pid]++
		return table.procs[pid].aliveErr
	}
	var output bytes.Buffer
	var got int
	switch {
	case identities:
		got = printMCPServeProcessesDoctorWithProbeAndUID(&output, runtime, mcpIdentityTable{table}, alive, mcpUID)
	case imageless:
		got = printMCPServeProcessesDoctorWithProbe(&output, runtime, mcpImagelessTable{table}, alive)
	default:
		got = printMCPServeProcessesDoctorWithProbe(&output, runtime, table, alive)
	}
	if got != warnings {
		t.Fatalf("warnings=%d, want %d\n%s", got, warnings, output.String())
	}
	for _, line := range want {
		if !strings.Contains(output.String(), line) {
			t.Fatalf("output missing %q:\n%s", line, output.String())
		}
	}
	for _, line := range lacks {
		if strings.Contains(output.String(), line) {
			t.Fatalf("output unexpectedly contains %q:\n%s", line, output.String())
		}
	}
}

var mcpNotClean = []string{"clean"}

func TestMCPServeProcessesDoctorReportsFreshAndStaleRows(t *testing.T) {
	runtime, fresh, replaced := newMCPServeDoctorFixture(t)
	old := func(argv []string, env map[string]string) mcpProc {
		return mcpProc{argv: argv, env: env, image: replaced}
	}
	denied := errors.New("permission denied")
	for _, test := range []struct {
		name        string
		procs       map[int]mcpProc
		warnings    int
		want, lacks []string
	}{
		{
			name:  "all fresh",
			procs: map[int]mcpProc{50000101: {argv: mcpStdio, image: fresh}},
			want:  []string{"doctor: mcp-serve clean checked=1"}, lacks: []string{"STALE", "UNREAD"},
		},
		{
			name:     "one replaced with session identity",
			procs:    map[int]mcpProc{50000201: old(mcpStdio, map[string]string{resolve.ClaudeSessionEnv: "claude-session"})},
			warnings: 1,
			want:     []string{"doctor: mcp-serve STALE pid=50000201 chat=claude-session command=pfm mcp serve --stdio"},
			lacks:    mcpNotClean,
		},
		{
			name: "three replaced",
			procs: map[int]mcpProc{
				50000301: old(mcpStdio, map[string]string{resolve.CodexThreadEnv: "codex-thread"}),
				50000302: old(mcpStdio, map[string]string{"TMUX_PANE": "%2"}),
				50000303: old(mcpStdio, map[string]string{"TMUX": "/tmp/tmux-user/cx-chat,42,0"}),
			},
			warnings: 3,
			want: []string{
				"pid=50000301 chat=codex-thread",
				"pid=50000302 chat=%2",
				"pid=50000303 chat=/tmp/tmux-user/cx-chat",
			},
			lacks: mcpNotClean,
		},
		{
			name: "same pane on different sockets",
			procs: map[int]mcpProc{
				50000304: old(mcpStdio, map[string]string{"TMUX": "/tmp/tmux-user/cc-first,42,0", "TMUX_PANE": "%0"}),
				50000305: old(mcpStdio, map[string]string{"TMUX": "/tmp/tmux-user/cc-second,43,0", "TMUX_PANE": "%0"}),
			},
			warnings: 2,
			want: []string{
				"pid=50000304 chat=/tmp/tmux-user/cc-first:%0",
				"pid=50000305 chat=/tmp/tmux-user/cc-second:%0",
			},
			lacks: mcpNotClean,
		},
		{
			name: "configured servers",
			procs: map[int]mcpProc{
				50000351: old([]string{"pfm", "--config", "/config/pfm.json", "mcp", "serve", "--stdio"}, nil),
				50000352: old([]string{"pfm", "--config=/config/pfm.json", "mcp", "serve", "--stdio"}, nil),
			},
			warnings: 2,
			want:     []string{"pid=50000351 chat=UNRESOLVED", "pid=50000352 chat=UNRESOLVED"},
			lacks:    mcpNotClean,
		},
		{
			// The upgrade that brings the professor server replaces the binary
			// under stdio servers a chat launched with the retired argv; they
			// are exactly the stale processes this check exists to name.
			name: "pre-professor stdio servers still running",
			procs: map[int]mcpProc{
				50000361: old([]string{"pfm", "mcp"}, nil),
				50000362: old([]string{"pfm", "mcp", "chat", "serve"}, nil),
			},
			warnings: 2,
			want:     []string{"pid=50000361 chat=UNRESOLVED", "pid=50000362 chat=UNRESOLVED"},
			lacks:    mcpNotClean,
		},
		{
			name:     "unresolved chat",
			procs:    map[int]mcpProc{50000401: {argv: mcpBare, envErr: denied, image: replaced}},
			warnings: 1,
			want:     []string{"pid=50000401 chat=UNRESOLVED"},
		},
		{
			name: "non mcp serve is excluded",
			procs: map[int]mcpProc{
				50000501: old([]string{"pfm", "ls"}, nil),
				50000502: old([]string{"other", "mcp", "serve"}, nil),
			},
			want: []string{"doctor: mcp-serve clean checked=0"}, lacks: []string{"pid=50000501", "STALE", "UNREAD"},
		},
		{
			name:  "unreadable non mcp process is excluded",
			procs: map[int]mcpProc{50000551: {argv: []string{"pfm", "ls"}, imageErr: errors.New("readlink denied")}},
			want:  []string{"doctor: mcp-serve clean checked=0"}, lacks: []string{"pid=50000551", "STALE", "UNREAD"},
		},
		{
			name:     "unreadable unclassified process is reported",
			procs:    map[int]mcpProc{50000552: {argvErr: denied}},
			warnings: 1,
			want:     []string{"doctor: mcp-serve UNREAD — pid=50000552  read command: permission denied"},
			lacks:    mcpNotClean,
		},
		{
			name: "fresh server does not hide unreadable unclassified process",
			procs: map[int]mcpProc{
				50000553: {argv: mcpStdio, image: fresh},
				50000554: {argvErr: denied},
			},
			warnings: 1,
			want:     []string{"doctor: mcp-serve UNREAD — pid=50000554  read command: permission denied"},
			lacks:    mcpNotClean,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			checkMCPServe(t, runtime, &mcpTable{procs: test.procs}, false, false, test.warnings, test.want, test.lacks)
		})
	}
}

func TestMCPServeProcessesDoctorClassifiesCompatibleProxies(t *testing.T) {
	runtime, _, replaced := newMCPServeDoctorFixture(t)
	// A jail proc root that does not exist: the descriptor census has no table
	// and the fixture's links alone decide, so the host's /proc is never read.
	runtime.Paths.ProcRoot = filepath.Join(t.TempDir(), "proc")
	handle := mustValue(stale.HoldCompatibleProxy(runtime.Paths.Home))(t)
	t.Cleanup(func() {
		if closeErr := handle.Close(); closeErr != nil {
			t.Errorf("close compatibility marker: %v", closeErr)
		}
	})
	marker := mustValue(filepath.EvalSymlinks(handle.Name()))(t)
	proxy := mcpProc{argv: mcpChat, image: replaced}
	held, unlisted, vanished := proxy, proxy, proxy
	held.links = []gather.FDLink{{FD: 9, Target: marker}}
	unlisted.linkErr = errors.New("descriptor denied")
	vanished.linkErr, vanished.aliveErr = errors.New("process vanished"), syscall.ESRCH
	const staleRow = " chat=UNRESOLVED command=pfm mcp serve --stdio --family chat"
	for _, test := range []struct {
		name        string
		procs       map[int]mcpProc
		warnings    int
		want, lacks []string
	}{
		{
			name:  "compatible only",
			procs: map[int]mcpProc{50000211: held},
			want:  []string{"doctor: mcp-serve COMPATIBLE pid=50000211" + staleRow},
			lacks: []string{"STALE", "clean"},
		},
		{
			name:     "mixed compatible and obsolete",
			procs:    map[int]mcpProc{50000212: held, 50000213: proxy},
			warnings: 1,
			want:     []string{"COMPATIBLE pid=50000212", "STALE pid=50000213"},
			lacks:    mcpNotClean,
		},
		{
			name:     "descriptor unreadable",
			procs:    map[int]mcpProc{50000214: unlisted},
			warnings: 2,
			want: []string{
				"doctor: mcp-serve UNREAD — inspect descriptors for pid=50000214", marker, "descriptor denied",
				"doctor: mcp-serve STALE pid=50000214" + staleRow,
			},
			lacks: []string{"COMPATIBLE", "clean"},
		},
		{
			name: "classification failure keeps every stale row",
			procs: map[int]mcpProc{
				50000216: unlisted,
				50000217: {argv: mcpBare, image: replaced},
				50000218: {argv: []string{"pfm", "mcp", "chat", "serve"}, image: replaced},
			},
			warnings: 4,
			want: []string{
				"doctor: mcp-serve UNREAD — inspect descriptors for pid=50000216",
				"doctor: mcp-serve STALE pid=50000216" + staleRow,
				"doctor: mcp-serve STALE pid=50000217 chat=UNRESOLVED command=pfm mcp serve",
				"doctor: mcp-serve STALE pid=50000218 chat=UNRESOLVED command=pfm mcp chat serve",
			},
			lacks: []string{"COMPATIBLE", "clean"},
		},
		{
			name:  "candidate exits during classification",
			procs: map[int]mcpProc{50000215: vanished},
			want:  []string{"doctor: mcp-serve clean checked=1"},
			lacks: []string{"pid=50000215", "STALE", "COMPATIBLE", "UNREAD"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			checkMCPServe(t, runtime, &mcpTable{procs: test.procs}, false, false, test.warnings, test.want, test.lacks)
		})
	}
}

// Rows with identities: a process's owner and command name decide before its command is read.
func TestMCPServeProcessesDoctorScopesCommandReadsByIdentity(t *testing.T) {
	runtime, fresh, _ := newMCPServeDoctorFixture(t)
	mine := gather.ProcessIdentity{EffectiveUID: mcpUID, Command: "pfm"}
	other := gather.ProcessIdentity{EffectiveUID: mcpUID + 1, Command: "pfm"}
	statusDenied := errors.New("status denied")
	denied := errors.New("permission denied")
	excluded := []string{"doctor: mcp-serve clean checked=0"}
	// liveness is a server whose identity probe failed: signal 0 decides its row.
	liveness := func(argvErr, aliveErr error) mcpProc {
		return mcpProc{
			argv: mcpBare, argvErr: argvErr, image: fresh, identErr: statusDenied, aliveErr: aliveErr,
			wantReads: 1, wantProbes: 1,
		}
	}
	for _, test := range []struct {
		name        string
		pid         int
		proc        mcpProc
		warnings    int
		want, lacks []string
	}{
		{
			name: "confirmed zombie cannot serve MCP", pid: 50000700,
			proc: mcpProc{
				identity: gather.ProcessIdentity{EffectiveUID: mcpUID, Command: "pfm", Zombie: true},
				argvErr:  syscall.EINVAL,
			},
			want: excluded, lacks: []string{"UNREAD"},
		},
		{
			name: "live EINVAL is unreadable", pid: 50000709,
			proc:     mcpProc{identity: mine, argvErr: syscall.EINVAL, wantReads: 1, wantProbes: 1},
			warnings: 1, want: []string{"doctor: mcp-serve UNREAD"}, lacks: mcpNotClean,
		},
		{
			name: "other owner is excluded before command read", pid: 50000701,
			proc: mcpProc{identity: other, argvErr: denied},
			want: excluded, lacks: []string{"pid=50000701"},
		},
		{
			name: "same owner other command is excluded before command read", pid: 50000702,
			proc: mcpProc{
				identity: gather.ProcessIdentity{EffectiveUID: mcpUID, Command: "sleep"},
				argvErr:  errors.New("operation not permitted"),
			},
			want: excluded, lacks: []string{"pid=50000702"},
		},
		{
			name: "same owner pfm command failure remains unread", pid: 50000703,
			proc:     mcpProc{identity: mine, argvErr: denied, wantReads: 1, wantProbes: 1},
			warnings: 1,
			want:     []string{"doctor: mcp-serve UNREAD — pid=50000703  read command: permission denied"},
			lacks:    mcpNotClean,
		},
		{
			name: "identity failure with another pfm subcommand is dropped", pid: 50000704,
			proc: mcpProc{identErr: statusDenied, argv: []string{"pfm", "ls"}, wantReads: 1},
			want: excluded, lacks: []string{"pid=50000704"},
		},
		{
			name: "identity failure with an mcp serve command is checked as a candidate", pid: 50000706,
			proc:     mcpProc{identErr: statusDenied, argv: mcpStdio, wantReads: 1, wantProbes: 1},
			warnings: 2,
			want: []string{
				"doctor: mcp-serve STALE pid=50000706 chat=UNRESOLVED command=pfm mcp serve --stdio",
				"doctor: mcp-serve UNREAD — pid=50000706  read process identity: status denied",
			},
			lacks: mcpNotClean,
		},
		{
			name: "empty command identity of a candidate remains unread", pid: 50000705,
			proc: mcpProc{
				identity: gather.ProcessIdentity{EffectiveUID: mcpUID}, argv: mcpBare, wantReads: 1, wantProbes: 1,
			},
			warnings: 2,
			want: []string{
				"doctor: mcp-serve STALE pid=50000705",
				"doctor: mcp-serve UNREAD — pid=50000705  read process identity: empty command name",
			},
			lacks: mcpNotClean,
		},
		{
			name: "process exits after identity failure", pid: 50000557,
			proc: liveness(nil, syscall.ESRCH),
			want: []string{"doctor: mcp-serve clean checked=1"}, lacks: []string{"pid=50000557", "UNREAD"},
		},
		{
			name: "identity liveness is indeterminate", pid: 50000558,
			proc: liveness(nil, syscall.EPERM), warnings: 1,
			want: []string{"doctor: mcp-serve UNREAD — pid=50000558  read process identity: status denied; " +
				"probe liveness with signal 0: operation not permitted"},
			lacks: mcpNotClean,
		},
		{
			name: "both failed probes share one row", pid: 50000559,
			proc: liveness(errors.New("command denied"), nil), warnings: 1,
			want: []string{"doctor: mcp-serve UNREAD — pid=50000559  read process identity: status denied; " +
				"read command: command denied\n"},
			lacks: mcpNotClean,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			table := &mcpTable{procs: map[int]mcpProc{test.pid: test.proc}}
			checkMCPServe(t, runtime, table, true, false, test.warnings, test.want, test.lacks)
			if reads := table.reads[test.pid]; reads != test.proc.wantReads {
				t.Errorf("Cmdline(%d) reads=%d, want %d", test.pid, reads, test.proc.wantReads)
			}
			// Only the liveness rows pin the probe count.
			if test.pid >= 50000557 && test.pid <= 50000559 {
				if got := table.probes[test.pid]; got != test.proc.wantProbes || len(table.probes) != 1 {
					t.Errorf("probes=%v, want %d of pid %d", table.probes, test.proc.wantProbes, test.pid)
				}
			}
		})
	}
}

func TestMCPServeProcessesDoctorChecksUnreadableCommandLiveness(t *testing.T) {
	runtime, _, _ := newMCPServeDoctorFixture(t)
	for _, test := range []struct {
		name        string
		pid         int
		aliveErr    error
		warnings    int
		want, lacks []string
	}{
		{
			name: "process exited while reading command", pid: 50000555, aliveErr: syscall.ESRCH,
			want: []string{"doctor: mcp-serve clean checked=0"}, lacks: []string{"pid=50000555", "UNREAD"},
		},
		{
			name: "liveness probe is indeterminate", pid: 50000556, aliveErr: syscall.EPERM, warnings: 1,
			want: []string{"doctor: mcp-serve UNREAD — pid=50000556  read command: permission denied; " +
				"probe liveness with signal 0: operation not permitted"},
			lacks: mcpNotClean,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			table := &mcpTable{procs: map[int]mcpProc{
				test.pid: {argvErr: errors.New("permission denied"), aliveErr: test.aliveErr},
			}}
			checkMCPServe(t, runtime, table, false, false, test.warnings, test.want, test.lacks)
			if !maps.Equal(table.probes, map[int]int{test.pid: 1}) {
				t.Errorf("probes=%v, want one liveness probe of pid %d", table.probes, test.pid)
			}
		})
	}
}

func TestMCPServeProcessesDoctorReportsUnreadableStates(t *testing.T) {
	runtime, _, replaced := newMCPServeDoctorFixture(t)
	imageFailed := mcpProc{argv: mcpStdio, imageErr: errors.New("image probe failed"), image: replaced}
	for _, test := range []struct {
		name      string
		table     *mcpTable
		imageless bool
		want      string
	}{
		{
			name:  "one process image unreadable",
			table: &mcpTable{procs: map[int]mcpProc{50000601: {argv: mcpStdio, imageErr: errors.New("readlink denied")}}},
			want:  "doctor: mcp-serve UNREAD — pid=50000601  pfm mcp serve --stdio: readlink denied",
		},
		{
			name:  "pid table unreadable",
			table: &mcpTable{pidsErr: errors.New("process table denied")},
			want:  "doctor: mcp-serve UNREAD — list processes: process table denied",
		},
		{
			name:      "image capability unavailable",
			table:     &mcpTable{procs: map[int]mcpProc{50000602: {argv: mcpBare, image: replaced}}},
			imageless: true,
			want:      "doctor: mcp-serve UNREAD — this process table cannot read which file a process executes",
		},
		{
			name:  "one command snapshot serves classification and the row",
			table: &mcpTable{procs: map[int]mcpProc{50000603: imageFailed}, failRereads: true},
			want:  "doctor: mcp-serve UNREAD — pid=50000603  pfm mcp serve --stdio: image probe failed",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			checkMCPServe(t, runtime, test.table, false, test.imageless, 1, []string{test.want}, mcpNotClean)
		})
	}
}

func TestMCPServeProcessesDoctorReportsMissingInstalledBinary(t *testing.T) {
	home := t.TempDir()
	runtime := config.Runtime{Paths: paths.Values{Home: home}}
	want := "doctor: mcp-serve UNREAD — identify the installed binary " + filepath.Join(home, ".local", "bin", "pfm")
	checkMCPServe(t, runtime, &mcpTable{}, false, false, 1, []string{want}, mcpNotClean)
}
