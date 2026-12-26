package stale

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/gather/gathertest"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

const (
	// sweepUID is the user the fixture's processes and the sweep run as.
	sweepUID = 4100
	// sweepInstallMark is the fixture install's mark, carried by its processes.
	sweepInstallMark = "5eed5eed5eed5eed"
	sweepWait        = 10 * time.Millisecond
)

// fixture is a process table on disk — <root>/<pid>/{cmdline,environ,stat,exe}
// — the shape gather.RealProcFS reads, so the sweep's classification runs
// against real file identities with no live process touched. uid and exe
// override what the kernel would report as a process's owner and executable
// path.
type fixture struct {
	t      *testing.T
	root   string
	home   string
	binary string
	old    string
	uid    map[int]uint32
	exe    map[int]string
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(path), 0o700))
	must(t, os.WriteFile(path, []byte(content), 0o600))
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	root := t.TempDir()
	fixture := &fixture{
		t:      t,
		root:   filepath.Join(root, "proc"),
		home:   filepath.Join(root, "home"),
		binary: filepath.Join(root, "bin", "pfm"),
		old:    filepath.Join(root, "bin", "pfm.replaced"),
		uid:    map[int]uint32{},
		exe:    map[int]string{},
	}
	// Two files are two inodes: the replaced image lives on only in its processes.
	writeFile(t, fixture.binary, "new")
	writeFile(t, fixture.old, "old")
	return fixture
}

func (fixture *fixture) pidPath(pid int, name ...string) string {
	return filepath.Join(append([]string{fixture.root, strconv.Itoa(pid)}, name...)...)
}

// process adds pid running image with argv, started at 1000+pid and carrying
// this install's mark.
func (fixture *fixture) process(pid int, image string, argv ...string) {
	fixture.t.Helper()
	must(fixture.t, os.MkdirAll(fixture.pidPath(pid, "fd"), 0o700))
	fixture.rewrite(pid, uint64(1000+pid), argv...)
	fixture.environ(pid, paths.EnvInstallMark+"="+sweepInstallMark)
	if image != "" {
		must(fixture.t, os.Symlink(image, fixture.pidPath(pid, "exe")))
	}
}

// server adds pid running the replaced binary as a stdio chat MCP server.
func (fixture *fixture) server(pid int) {
	fixture.t.Helper()
	fixture.process(pid, fixture.old, "pfm", "mcp", "serve", "--stdio", "--family", "chat")
}

// rewrite sets pid's start time and argv in place: a later generation on the
// same pid when start changes, an exec when it does not.
func (fixture *fixture) rewrite(pid int, start uint64, argv ...string) {
	fixture.t.Helper()
	writeFile(fixture.t, fixture.pidPath(pid, "cmdline"), strings.Join(argv, "\x00")+"\x00")
	writeFile(fixture.t, fixture.pidPath(pid, "stat"),
		fmt.Sprintf("%d (pfm) S 1 %d 0 0 %d 0 0 0 0 0 0 0 0 0 20 0 1 0 %d 0 0", pid, pid, pid, start))
}

// environ replaces pid's environment; no entries is a process without a mark.
func (fixture *fixture) environ(pid int, entries ...string) {
	fixture.t.Helper()
	writeFile(fixture.t, fixture.pidPath(pid, "environ"), strings.Join(append(entries, ""), "\x00"))
}

func (fixture *fixture) markProxy(pid int) {
	fixture.t.Helper()
	writeFile(fixture.t, compatibleProxyMarker(fixture.home), "")
	target, err := filepath.EvalSymlinks(compatibleProxyMarker(fixture.home))
	must(fixture.t, err)
	must(fixture.t, os.Symlink(target, fixture.pidPath(pid, "fd", "9")))
}

// fixtureTable reads the fixture as the kernel would. It is built on the
// fixture root directly, never gather.NewProcFS, which falls back to the live
// process table when the root does not exist.
type fixtureTable struct {
	gather.RealProcFS
	fixture *fixture
}

func (fixture *fixture) table() fixtureTable {
	return fixtureTable{RealProcFS: gather.RealProcFS{Root: fixture.root}, fixture: fixture}
}

// ProcessIdentity is pid's owner: the sweep's user unless uid says otherwise.
func (table fixtureTable) ProcessIdentity(pid int) (gather.ProcessIdentity, error) {
	if _, err := os.Stat(table.fixture.pidPath(pid)); err != nil {
		return gather.ProcessIdentity{}, err
	}
	uid, found := table.fixture.uid[pid]
	if !found {
		uid = sweepUID
	}
	return gather.ProcessIdentity{EffectiveUID: uid, Command: "pfm"}, nil
}

// Executable is the path pid was executed from: the installed binary unless
// exe says otherwise, as the kernel still reports a replaced image's path.
func (table fixtureTable) Executable(pid int) (string, error) {
	if _, err := os.Stat(table.fixture.pidPath(pid)); err != nil {
		return "", err
	}
	if executable, found := table.fixture.exe[pid]; found {
		return executable, nil
	}
	return table.fixture.binary, nil
}

// probe answers signal 0: ESRCH once pid's directory is gone.
func (fixture *fixture) probe(pid int) error {
	if _, err := os.Stat(fixture.pidPath(pid)); err != nil {
		return syscall.ESRCH
	}
	return nil
}

// kernel plays the kernel: a pid whose directory is gone cannot be opened, and
// a TERM or KILL a pid honours removes its directory (the process exited).
func (fixture *fixture) kernel(ignoreTerm, ignoreKill map[int]bool) *gathertest.Kernel {
	return &gathertest.Kernel{
		OnOpen: fixture.probe,
		OnSignal: func(pid int, sig syscall.Signal) error {
			if (sig == syscall.SIGTERM && ignoreTerm[pid]) || (sig == syscall.SIGKILL && ignoreKill[pid]) {
				return nil
			}
			return os.RemoveAll(fixture.pidPath(pid))
		},
	}
}

// signalled is every signal kernel delivered, as "terminated 301,killed 302".
func signalled(kernel *gathertest.Kernel) string {
	delivered := make([]string, 0, len(kernel.Sent))
	for _, sent := range kernel.Sent {
		delivered = append(delivered, sent.Sig.String()+" "+strconv.Itoa(sent.PID))
	}
	return strings.Join(delivered, ",")
}

func (fixture *fixture) install() gather.Install {
	return gather.Install{Mark: sweepInstallMark, Binary: fixture.binary}
}

func (fixture *fixture) find(table gather.ProcFS) Scan {
	fixture.t.Helper()
	scan, err := Find(table, fixture.binary, fixture.probe)
	must(fixture.t, err)
	return scan
}

// expand fills the fixture's paths into a wanted text.
func (fixture *fixture) expand(text string) string {
	return strings.NewReplacer("{root}", fixture.root, "{home}", fixture.home,
		"{old}", fixture.old, "{binary}", fixture.binary).Replace(text)
}

type imageless struct{ gather.ProcFS }

type unreadableDescriptors struct {
	fixtureTable
	err error
}

func (table unreadableDescriptors) FDLinks(int) ([]gather.FDLink, error) { return nil, table.err }

func TestFindNamesOnlyPfmProcessesRunningAReplacedBinary(t *testing.T) {
	t.Parallel()
	fixture := newFixture(t)
	fixture.server(101)
	fixture.process(102, fixture.binary, fixture.binary, "mcp", "serve")
	fixture.process(103, fixture.old, "/usr/bin/sleep", "60")
	fixture.process(104, fixture.old, "pfm", strings.Repeat("é", 80))
	fixture.process(105, fixture.old, "pfm")
	// "Could not look" is never "nothing there": an unreadable image is named.
	fixture.process(201, "", "pfm", "ls")
	scan := fixture.find(fixture.table())
	var stale []string
	for _, process := range scan.Stale {
		stale = append(stale, fmt.Sprintf("%d mcp=%t %s", process.PID, process.MCP, process.Command))
	}
	// The command column is clipped at 70 runes, never inside one.
	want := "101 mcp=true pfm mcp serve --stdio --family chat, 104 mcp=false pfm " + strings.Repeat("é", 66) +
		", 105 mcp=false pfm"
	if got := strings.Join(stale, ", "); got != want {
		t.Fatalf("stale = %q, want %q", got, want)
	}
	got := strings.Join(scan.Unreadable, "\n")
	if want = fixture.expand("pid=201  pfm ls: stat {root}/201/exe: no such file or directory"); got != want {
		t.Fatalf("unreadable = %q, want %q", got, want)
	}
	// A table that cannot say which file a process runs would read all as fresh.
	_, err := Find(imageless{fixture.table()}, fixture.binary, fixture.probe)
	want = "this process table cannot read which file a process executes, " +
		"so stale processes cannot be told from fresh ones"
	if fmt.Sprint(err) != want {
		t.Fatalf("imageless table: err = %v, want %q", err, want)
	}
}

// The sweep signals a stale pfm only when it is this install's — its mark, or
// no mark and this install's binary path — and only the generation it
// identified, re-read through the door right before each signal.
func TestSweepSignalsOnlyThisInstallsIdentifiedProcesses(t *testing.T) {
	t.Parallel()
	const (
		term      = "sweep: TERM pid=301  pfm chat watch\n"
		done      = "sweep: done — no obsolete pfm process runs a replaced binary\n"
		none      = "sweep: none — no obsolete pfm process runs a replaced binary\n"
		keep      = "sweep: KEEP pid=301 another install's process  pfm chat watch\n"
		reconnect = "sweep: a session whose chat MCP server was swept reconnects it with /mcp\n"
		server    = "  pfm mcp serve --stdio --family chat\n"
		marker    = "{home}/.local/state/pfm/mcp-proxy-compatible"
	)
	denied := errors.New("descriptor probe denied")
	unreadable := func(fixture *fixture) gather.ProcFS {
		return unreadableDescriptors{fixtureTable: fixture.table(), err: denied}
	}
	otherBuild := testjail.Place("/work/tree/bin/pfm")
	one := func(fixture *fixture) { fixture.process(301, fixture.old, "pfm", "chat", "watch") }
	tests := []struct {
		name      string
		procs     func(fixture *fixture) // nil is pid 301 alone
		setup     func(fixture *fixture, kernel *gathertest.Kernel)
		table     func(fixture *fixture) gather.ProcFS
		vanished  int // the pid signal 0 reports gone
		oldBinary bool
		wantSent  string
		wantOut   string
		wantErr   string
		wantIs    error
	}{
		{name: "this install's stale process", wantSent: "terminated 301", wantOut: term + done},
		{
			name:     "unmarked process from the installed path",
			setup:    func(fixture *fixture, _ *gathertest.Kernel) { fixture.environ(301) },
			wantSent: "terminated 301",
			wantOut:  term + done,
		},
		{
			name: "unmarked process from another path",
			setup: func(fixture *fixture, _ *gathertest.Kernel) {
				fixture.environ(301)
				fixture.exe[301] = otherBuild
			},
			wantOut: keep + none,
		},
		{
			name: "another install's mark",
			setup: func(fixture *fixture, _ *gathertest.Kernel) {
				fixture.environ(301, paths.EnvInstallMark+"=0123456789abcdef")
			},
			wantOut: keep + none,
		},
		{
			name:    "this install's mark on a build from another path",
			setup:   func(fixture *fixture, _ *gathertest.Kernel) { fixture.exe[301] = otherBuild },
			wantOut: keep + none,
		},
		{
			name: "pid reused before TERM",
			setup: func(fixture *fixture, kernel *gathertest.Kernel) {
				kernel.OnOpen = func(pid int) error {
					fixture.rewrite(pid, 9301, "/usr/bin/sleep", "60")
					return nil
				}
			},
			wantOut: term + "sweep: GONE pid=301 exited or was replaced before TERM; not signalled\n" + done,
		},
		{
			name: "exec'd another program before TERM",
			setup: func(fixture *fixture, kernel *gathertest.Kernel) {
				kernel.OnOpen = func(pid int) error {
					fixture.rewrite(pid, 1301, "/usr/bin/vim")
					return nil
				}
			},
			wantOut: term + "sweep: SKIP pid=301 changed before TERM; not signalled\n" + done,
		},
		{
			name:    "another user's process",
			setup:   func(fixture *fixture, _ *gathertest.Kernel) { fixture.uid[301] = 0 },
			wantOut: term,
			wantErr: "SWEEP-INCOMPLETE: still running a replaced binary: 301 (pid 301: signal refused: runs as uid 0, not 4100)",
		},
		{
			name: "pid reused after TERM",
			setup: func(fixture *fixture, kernel *gathertest.Kernel) {
				kernel.OnSignal = func(pid int, _ syscall.Signal) error {
					fixture.rewrite(pid, 9301, "/usr/bin/sleep", "60")
					return nil
				}
			},
			wantSent: "terminated 301",
			wantOut:  term + done,
		},
		{
			name: "ignores TERM",
			setup: func(fixture *fixture, kernel *gathertest.Kernel) {
				*kernel = *fixture.kernel(map[int]bool{301: true}, nil)
			},
			wantSent: "terminated 301,killed 301",
			wantOut:  term + "sweep: KILL pid=301 (ignored TERM for 10ms)\n" + done,
		},
		{
			name: "survives TERM and KILL",
			setup: func(fixture *fixture, kernel *gathertest.Kernel) {
				*kernel = *fixture.kernel(map[int]bool{301: true}, map[int]bool{301: true})
			},
			wantSent: "terminated 301,killed 301",
			wantOut:  term + "sweep: KILL pid=301 (ignored TERM for 10ms)\n",
			wantErr:  "SWEEP-INCOMPLETE: still running a replaced binary: 301",
		},
		{
			name:      "a build other than the installed one",
			oldBinary: true,
			wantErr: "sweep refused: {old} is not this install's pfm {binary}, " +
				"and only the installed binary tells this install's stale processes",
		},
		{
			name: "the chat server ignoring TERM, beside a fresh daemon",
			procs: func(fixture *fixture) {
				fixture.process(301, fixture.old, "pfm", "chat", "watch")
				fixture.server(302)
				fixture.process(303, fixture.binary, fixture.binary, "mcp", "serve")
			},
			setup: func(fixture *fixture, kernel *gathertest.Kernel) {
				*kernel = *fixture.kernel(map[int]bool{302: true}, nil)
			},
			wantSent: "terminated 301,terminated 302,killed 302",
			wantOut:  term + "sweep: TERM pid=302" + server + "sweep: KILL pid=302 (ignored TERM for 10ms)\n" + reconnect + done,
		},
		{
			name: "a proxy holding the marker beside a server that does not",
			procs: func(fixture *fixture) {
				fixture.process(311, fixture.old,
					"pfm", "--config", "/tmp/pfm.json", "mcp", "serve", "--stdio", "--family", "chat")
				fixture.markProxy(311)
				fixture.server(312)
			},
			wantSent: "terminated 312",
			wantOut: "sweep: KEEP pid=311 compatible stdio proxy\nsweep: TERM pid=312" +
				server + reconnect + done,
		},
		{
			name: "a marker file nobody holds",
			procs: func(fixture *fixture) {
				fixture.server(301)
				writeFile(fixture.t, compatibleProxyMarker(fixture.home), "")
			},
			wantSent: "terminated 301",
			wantOut:  "sweep: TERM pid=301" + server + reconnect + done,
		},
		{
			name: "unreadable descriptors fail before the first signal",
			procs: func(fixture *fixture) {
				fixture.server(301)
				fixture.process(302, fixture.old, "pfm", "ls")
			},
			table:  unreadable,
			wantIs: denied,
			wantErr: "inspect descriptors for pid=301 pfm mcp serve --stdio --family chat against marker " +
				marker + ": descriptor probe denied",
		},
		{
			name: "one descriptor omitted from the readable links",
			procs: func(fixture *fixture) {
				fixture.server(301)
				writeFile(fixture.t, fixture.pidPath(301, "fd", "8"), "")
			},
			wantErr: "inspect descriptors for pid=301 pfm mcp serve --stdio --family chat: descriptor 8 was not readable",
		},
		{
			name:     "a proxy that exits during the descriptor probe",
			procs:    func(fixture *fixture) { fixture.server(301) },
			table:    unreadable,
			vanished: 301,
			wantOut:  none,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fixture := newFixture(t)
			if tt.procs == nil {
				tt.procs = one
			}
			tt.procs(fixture)
			kernel := fixture.kernel(nil, nil)
			if tt.setup != nil {
				tt.setup(fixture, kernel)
			}
			binary := fixture.binary
			if tt.oldBinary {
				binary = fixture.old
			}
			var table gather.ProcFS = fixture.table()
			if tt.table != nil {
				table = tt.table(fixture)
			}
			probe := fixture.probe
			if tt.vanished != 0 {
				probe = func(pid int) error {
					if pid == tt.vanished {
						return syscall.ESRCH
					}
					return nil
				}
			}
			var stdout bytes.Buffer
			err := SweepStaleProcesses(
				gathertest.Door(table, kernel, sweepUID, os.Getpid()), fixture.install(), binary,
				fixture.root, fixture.home, probe, &stdout, sweepWait,
			)
			if wantErr := fixture.expand(tt.wantErr); (err == nil && wantErr != "") ||
				(err != nil && err.Error() != wantErr) {
				t.Fatalf("sweep error = %v; want %q", err, wantErr)
			}
			if tt.wantIs != nil && !errors.Is(err, tt.wantIs) {
				t.Fatalf("sweep error = %v does not wrap %v", err, tt.wantIs)
			}
			if got := signalled(kernel); got != tt.wantSent {
				t.Fatalf("signals = %q; want %q", got, tt.wantSent)
			}
			if got, want := stdout.String(), fixture.expand(tt.wantOut); got != want {
				t.Fatalf("sweep output:\n%s\nwant:\n%s", got, want)
			}
		})
	}
}

func TestClassifyCompatibleProxyCommandForms(t *testing.T) {
	t.Parallel()
	const tail = "mcp serve --stdio --family chat"
	chat := strings.Fields(tail)
	with := func(head ...string) []string { return append(head, chat...) }
	fields := strings.Fields
	tests := []struct {
		name       string
		argv       []string
		compatible bool
	}{
		{"chat family", with("pfm"), true},
		{"stdio split config", with("/opt/pfm", "--config", "/tmp/pfm.json"), true},
		{"stdio joined config", with("pfm", "--config=/tmp/pfm.json"), true},
		{"other family", fields("pfm mcp serve --stdio --family other"), false},
		{"unknown family", fields("pfm mcp serve --stdio --family unknown"), false},
		{"daemon", fields("pfm mcp serve"), false},
		{"daemon split config", fields("pfm --config /tmp/pfm.json mcp serve"), false},
		{"daemon joined config", fields("pfm --config=/tmp/pfm.json mcp serve"), false},
		{"list", fields("pfm mcp ls"), false},
		{"chat enable", fields("pfm mcp chat enable"), false},
		{"trailing argument", fields("pfm mcp serve --stdio extra"), false},
		{"config after mcp", fields("pfm mcp serve --stdio --config /tmp/pfm.json"), false},
		{"repeated split config", with("pfm", "--config", "/tmp/one.json", "--config", "/tmp/two.json"), false},
		{"repeated joined config", with("pfm", "--config=/tmp/one.json", "--config=/tmp/two.json"), false},
		{"empty split config", with("pfm", "--config", ""), false},
		{"whitespace split config", with("pfm", "--config", "   "), false},
		{"missing split config", fields("pfm --config"), false},
		{"empty joined config", with("pfm", "--config="), false},
		{"whitespace joined config", with("pfm", "--config=   "), false},
		{"unrelated leading flag", with("pfm", "--verbose"), false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fixture := newFixture(t)
			fixture.process(401, fixture.old, test.argv...)
			fixture.markProxy(401)
			// The unmarked twin of a compatible command is obsolete.
			if test.compatible {
				fixture.process(402, fixture.old, test.argv...)
			}
			table := fixture.table()
			obsolete, compatible, err := ClassifyCompatibleProxies(
				table, fixture.root, fixture.home, fixture.probe, fixture.find(table).Stale,
			)
			must(t, err)
			want := "obsolete [401] compatible []"
			if test.compatible {
				want = "obsolete [402] compatible [401]"
			}
			pids := func(processes []Process) (out []int) {
				for _, process := range processes {
					out = append(out, process.PID)
				}
				return out
			}
			if got := fmt.Sprintf("obsolete %v compatible %v", pids(obsolete), pids(compatible)); got != want {
				t.Fatalf("%q: got %s, want %s", test.argv, got, want)
			}
		})
	}
}

// An error asserts no partition; a candidate gone mid-probe is in neither half.
func TestClassifyCompatibleProxiesOnUnreadableDescriptors(t *testing.T) {
	t.Parallel()
	denied := errors.New("descriptor probe denied")
	for name, probed := range map[string]error{"alive": nil, "vanished": syscall.ESRCH} {
		t.Run(name, func(t *testing.T) {
			fixture := newFixture(t)
			fixture.server(315)
			table := fixture.table()
			obsolete, compatible, err := ClassifyCompatibleProxies(
				unreadableDescriptors{fixtureTable: table, err: denied}, fixture.root, fixture.home,
				func(int) error { return probed }, fixture.find(table).Stale,
			)
			if obsolete != nil || compatible != nil || errors.Is(err, denied) != (probed == nil) {
				t.Fatalf("obsolete=%+v compatible=%+v err=%v", obsolete, compatible, err)
			}
		})
	}
}

func TestRunReportsNoneAndStaleDistinctly(t *testing.T) {
	t.Parallel()
	fixture := newFixture(t)
	fixture.process(501, fixture.binary, fixture.binary, "mcp", "serve")
	check := func(args []string, wantCode int, wantOut string) {
		t.Helper()
		var stdout, stderr bytes.Buffer
		door := gathertest.Door(fixture.table(), fixture.kernel(nil, nil), sweepUID, os.Getpid())
		code := runStale(
			args, &stdout, &stderr, door, fixture.install(), fixture.binary, fixture.root, fixture.home, fixture.probe,
		)
		if code != wantCode || stdout.String() != wantOut {
			t.Fatalf("%q: code=%d stdout=%q stderr=%q, want %d %q",
				args, code, stdout.String(), stderr.String(), wantCode, wantOut)
		}
	}
	check(nil, 0, "stale: none — every running pfm process uses the binary now on disk\n")
	fixture.process(502, fixture.old, "pfm", "ls")
	check(nil, 0, "STALE pid=502  pfm ls\nstale: 1 process(es) above are running a REPLACED binary.\n"+
		"       They keep behaving like the old build and can write stale state over new fixes. "+
		"Close them, or run: make sweep-stale\n")
	check([]string{"--bogus"}, 2, "")
}
