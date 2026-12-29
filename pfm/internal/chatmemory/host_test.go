package chatmemory

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/gather/gathertest"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

const (
	testUID = 1000
	manager = "/user.slice/user-1000.slice/user@1000.service"
	session = "/user.slice/user-1000.slice/session-1.scope"
	chatA   = "pfmchat-100-1000.scope" // herdrChat(100, …)'s
)

// running is one process of a fake host. Its start time is its pid times ten unless it says other.
type running struct {
	pid, parent int
	start       int
	argv        string // words parted by blanks
	name        string // the kernel's short name, else argv's first word
	env         []string
	group       string // session unless given
	megabytes   int
	score       int
	uid         int
	exe         string
	cwd         string // where its working folder leads, none when empty
}

// fakeHost is a Linux-shaped process table and control group tree with a systemd user manager over it.
type fakeHost struct {
	t        *testing.T
	groups   gather.Cgroups
	runner   *deps.FakeRunner
	calls    []string // the manager's methods and what they name
	clock    *hostClock
	log      bytes.Buffer
	alarm    bytes.Buffer
	keeper   *Keeper
	noPolicy bool      // systemd before 253
	noSplit  bool      // the kernel lets no group of a scope have limits of its own
	forks    []running // born in a scope while it is emptied, one at each look
	slow     int       // looks before a move is done, never when negative
	moves    []func()
	before   func(method string) // runs as the manager takes a call
	messages chan string         // what chats were sent, target first
	refuse   error               // the message door's answer
	kernel   *gathertest.Kernel  // takes the signals
	born     []int               // started since the keeper asked last
}

// hostClock steps on every sleep, and a move systemd still owes comes nearer.
type hostClock struct {
	*clock.Fake
	host *fakeHost
}

func (clk *hostClock) Sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if clk.host.slow < 0 {
		d = time.Hour // past any bound
	}
	clk.Advance(d)
	if host := clk.host; host.slow > 0 {
		host.slow--
		if host.slow == 0 {
			host.finish()
		}
	}
	return ctx.Err()
}

func (host *fakeHost) finish() {
	for _, move := range host.moves {
		move()
	}
	host.moves = nil
	host.list()
}

// list writes which processes are right in each scope, as the kernel lists them.
func (host *fakeHost) list() {
	inside := map[string]string{}
	entries, _ := os.ReadDir(host.groups.Proc)
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		inside[host.group(pid)] += entry.Name() + "\n"
	}
	scopes, _ := os.ReadDir(host.path(scopeFiles("")))
	for _, scope := range scopes {
		if scope.IsDir() {
			host.write(scopeFiles(scope.Name())+"/cgroup.procs", inside[manager+"/"+slice+"/"+scope.Name()])
		}
	}
}

// control answers the write of a control file as the kernel does.
func (host *fakeHost) control(path, text string) error {
	group := filepath.Dir(path)
	if _, err := os.Stat(group); err != nil {
		return err
	}
	name := strings.TrimPrefix(group, host.groups.Root)
	relative := "groups" + name
	if host.before != nil {
		host.before("write " + filepath.Base(path))
	}
	switch filepath.Base(path) {
	case "cgroup.procs":
		if _, err := os.Stat(host.path("proc/" + text)); err != nil {
			return syscall.ESRCH
		}
		host.write("proc/"+text+"/cgroup", "0::"+name+"\n")
		if len(host.forks) > 0 {
			host.start(host.forks[0])
			host.forks = host.forks[1:]
		}
		host.list()
	case "cgroup.subtree_control":
		if host.noSplit {
			return syscall.ENOENT
		}
		if host.read(relative+"/cgroup.procs") != "" {
			return syscall.EBUSY
		}
		for _, part := range []string{"chat", "jobs"} {
			host.memory(filepath.Base(group)+"/"+part, 0, 0)
			host.write(relative+"/"+part+"/memory.max", "max\n")
			host.write(relative+"/"+part+"/memory.swap.max", "max\n")
		}
	default:
		if _, err := os.Stat(path); err != nil {
			return err
		}
		host.write(relative+"/"+filepath.Base(path), text+"\n")
	}
	return nil
}

func newHost(t *testing.T, limitGB int, processes ...running) *fakeHost {
	t.Helper()
	root := t.TempDir()
	host := &fakeHost{
		t: t, groups: gather.Cgroups{Proc: filepath.Join(root, "proc"), Root: filepath.Join(root, "groups")},
		runner: &deps.FakeRunner{}, messages: make(chan string, 9), kernel: &gathertest.Kernel{},
	}
	host.clock = &hostClock{clock.NewFake(time.Unix(1_800_000_000, 0)), host}
	host.groups.Write = host.control
	host.write("groups/cgroup.controllers", "cpu memory\n")
	host.write("groups"+manager+"/cpu.weight", "100\n")
	for index := range processes {
		host.start(processes[index])
	}
	host.runner.Handle([]string{"busctl"}, host.manage)
	host.keeper = host.newKeeper(limitGB)
	return host
}

func (host *fakeHost) newKeeper(limitGB int) *Keeper {
	runtime := config.Runtime{Paths: paths.Values{Home: seatHome}}
	runtime.Config.Chat.MemoryLimitGB = limitGB
	return &Keeper{
		Runtime: runtime,
		Groups:  host.groups,
		born: func() ([]int, bool, error) {
			born := host.born
			host.born = nil
			return born, true, nil
		},
		Runner: host.runner,
		Clock:  host.clock,
		Log:    &host.log,
		Alarm:  &host.alarm,
		Env:    &paths.MapEnv{},
		UID:    testUID,
		Door: gather.Door{
			Procs: ownedProcs{gather.RealProcFS{Root: host.groups.Proc}, host.groups}, Kernel: host.kernel,
			Clock: host.clock, UID: testUID, Self: 1 << 30,
		},
		Send: func(_ context.Context, target, message string) error {
			host.messages <- target + " " + message
			return host.refuse
		},
	}
}

// ownedProcs is the fake process table with its owners, which the native table alone reads.
type ownedProcs struct {
	gather.RealProcFS
	groups gather.Cgroups
}

func (procs ownedProcs) ProcessIdentity(pid int) (gather.ProcessIdentity, error) {
	status, err := procs.groups.Status(pid)
	return status.ProcessIdentity, err
}

func (host *fakeHost) path(name string) string {
	return filepath.Join(filepath.Dir(host.groups.Proc), name)
}

func (host *fakeHost) write(name, content string) {
	host.t.Helper()
	path := host.path(name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		host.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		host.t.Fatal(err)
	}
}

func (host *fakeHost) read(name string) string {
	host.t.Helper()
	content, err := os.ReadFile(host.path(name))
	if err != nil {
		host.t.Fatal(err)
	}
	return strings.TrimSpace(string(content))
}

// ourMark is the environment entry of what this install launched.
func ourMark() string { return paths.EnvInstallMark + "=" + paths.InstallMark(seatHome) }

// ownPfm and ownCrosschat are the program files this install's helpers run.
func ownPfm() string { return filepath.Join(seatHome, ".local", "bin", "pfm") }

func ownCrosschat() string {
	return filepath.Join(seatHome, ".local", "share", "crosschat", "bin", "0.1.0", "crosschat")
}

func (host *fakeHost) start(one running) {
	host.t.Helper()
	words := strings.Fields(one.argv)
	if one.start == 0 {
		one.start = one.pid * 10
	}
	if one.name == "" {
		one.name = filepath.Base(words[0])
	}
	if one.group == "" {
		one.group = session
	}
	if one.uid == 0 {
		one.uid = testUID
	}
	host.born = append(host.born, one.pid)
	directory := fmt.Sprintf("proc/%d/", one.pid)
	host.write(directory+"stat", fmt.Sprintf("%d (%s) S %d %s%d 0\n",
		one.pid, one.name, one.parent, strings.Repeat("0 ", 17), one.start))
	host.write(directory+"status", fmt.Sprintf("Name:\t%s\nState:\tS (sleeping)\nUid:\t%[2]d\t%[2]d\t%[2]d\t%[2]d\n"+
		"VmRSS:\t%[3]d kB\nThreads:\t1\n", one.name, one.uid, one.megabytes*1024))
	host.write(directory+"cmdline", strings.Join(words, "\x00")+"\x00")
	host.write(directory+"environ", strings.Join(one.env, "\x00")+"\x00")
	host.write(directory+"cgroup", "0::"+one.group+"\n")
	host.write(directory+"oom_score_adj", strconv.Itoa(one.score)+"\n")
	for name, target := range map[string]string{"exe": one.exe, "cwd": one.cwd} {
		if target != "" {
			host.link(directory+name, target)
		}
	}
}

// link points name at target, whatever it was before.
func (host *fakeHost) link(name, target string) {
	host.t.Helper()
	removeAll(host.t, host.path(name))
	if err := os.Symlink(target, host.path(name)); err != nil {
		host.t.Fatal(err)
	}
}

func (host *fakeHost) end(pids ...int) {
	host.t.Helper()
	for _, pid := range pids {
		if err := os.RemoveAll(host.path(fmt.Sprintf("proc/%d", pid))); err != nil {
			host.t.Fatal(err)
		}
	}
}

func (host *fakeHost) group(pid int) string {
	return strings.TrimPrefix(host.read(fmt.Sprintf("proc/%d/cgroup", pid)), "0::")
}

// unit is the unit pid runs in and what it is in there: "pfmchat-1-10.scope/jobs".
func (host *fakeHost) unit(pid int) string {
	group := host.group(pid)
	if below, found := strings.CutPrefix(group, manager+"/"+slice+"/"); found {
		return below
	}
	return filepath.Base(group)
}

// limits is the memory.max and memory.swap.max of a scope or a part of one.
func (host *fakeHost) limits(unit string) string {
	return host.read(scopeFiles(unit)+"/memory.max") + " " + host.read(scopeFiles(unit)+"/memory.swap.max")
}

func (host *fakeHost) score(pid int) string {
	return host.read(fmt.Sprintf("proc/%d/oom_score_adj", pid))
}

func scopeFiles(unit string) string { return "groups" + manager + "/" + slice + "/" + unit }

// memory sets what a scope holds and how many of its processes the kernel has killed.
func (host *fakeHost) memory(unit string, heldMB, kills int) {
	host.write(scopeFiles(unit)+"/memory.current", strconv.Itoa(heldMB<<20)+"\n")
	host.write(scopeFiles(unit)+"/memory.stat", "anon 0\ninactive_file 0\nactive_file 0\nslab_reclaimable 0\n")
	host.write(scopeFiles(unit)+"/memory.events", fmt.Sprintf("oom %[1]d\noom_kill %[1]d\n", kills))
}

// limited is a scope or a part of one that is there already, with its limits.
func (host *fakeHost) limited(unit, limit, swap string) {
	host.memory(unit, 0, 0)
	host.write(scopeFiles(unit)+"/memory.max", limit+"\n")
	host.write(scopeFiles(unit)+"/memory.swap.max", swap+"\n")
}

// manage answers one busctl call as systemd's user manager does.
func (host *fakeHost) manage(_ context.Context, call deps.RunCall) (deps.RunResult, error) {
	refused := func(format string, values ...any) (deps.RunResult, error) {
		return deps.RunResult{ExitCode: 1, Stderr: []byte("Call failed: " + fmt.Sprintf(format, values...) + "\n")}, nil
	}
	method, unit := call.Argv[6], call.Argv[8]
	if host.before != nil {
		host.before(method)
	}
	property := func(name string) (string, bool) {
		at := slices.Index(call.Argv, name)
		if at < 0 {
			return "", false
		}
		return call.Argv[at+2], true
	}
	group := scopeFiles(unit)
	_, err := os.Stat(host.path(group))
	exists := err == nil
	move := func(below string, pids []string) (deps.RunResult, error) {
		host.calls = append(host.calls, method+" "+unit+below+" "+strings.Join(pids, ","))
		if _, err := os.Stat(host.path(group + "/jobs/memory.max")); err == nil && below == "" {
			return refused("Device or resource busy")
		}
		for _, pid := range pids {
			if _, err := os.Stat(host.path("proc/" + pid)); err != nil {
				return refused("Process with ID %s does not exist.", pid)
			}
		}
		host.moves = append(host.moves, func() {
			for _, pid := range pids {
				if _, err := os.Stat(host.path("proc/" + pid)); err == nil {
					host.write("proc/"+pid+"/cgroup", "0::"+strings.TrimPrefix(group, "groups")+below+"\n")
				}
			}
		})
		if host.slow == 0 {
			host.finish()
		}
		return deps.RunResult{}, nil
	}
	switch method {
	case "StartTransientUnit":
		if _, found := property("OOMPolicy"); found && host.noPolicy {
			host.calls = append(host.calls, method+" with OOMPolicy")
			return refused("Cannot set property OOMPolicy, or unknown property.")
		}
		if exists {
			return refused("Unit %s was already loaded or has a fragment file.", unit)
		}
		at := slices.Index(call.Argv, "PIDs")
		count, err := strconv.Atoi(call.Argv[at+2])
		if err != nil {
			host.t.Fatal(err)
		}
		result, err := move("", call.Argv[at+3:at+3+count])
		if result.ExitCode != 0 || err != nil {
			return result, err
		}
		host.memory(unit, 0, 0)
		host.write(scopeFiles("")+"cpu.weight", "100\n")
		host.write(group+"/memory.max", "max\n")
		host.write(group+"/memory.swap.max", "max\n")
		if value, found := property("Delegate"); found && value == "true" {
			host.write(group+"/delegated", "")
		}
	case "AttachProcessesToUnit":
		if !exists {
			return refused("Unit %s not loaded.", unit)
		}
		if _, err := os.Stat(host.path(group + "/delegated")); err != nil {
			host.calls = append(host.calls, method+" "+unit)
			return refused("Process migration not available on non-delegated units.")
		}
		return move(call.Argv[9], call.Argv[11:])
	case "SetUnitProperties":
		host.calls = append(host.calls, method+" "+strings.Join(call.Argv[8:], " "))
		if !exists && unit != slice {
			return refused("Unit %s not loaded.", unit)
		}
		if unit == slice {
			group = strings.TrimSuffix(scopeFiles(""), "/")
		}
	}
	for name, file := range map[string]string{
		"MemoryMax": "memory.max", "MemorySwapMax": "memory.swap.max", "CPUWeight": "cpu.weight",
	} {
		if value, found := property(name); found {
			if value == strconv.FormatUint(gather.NoLimit, 10) {
				value = "max"
			}
			host.write(group+"/"+file, value+"\n")
		}
	}
	host.list()
	return deps.RunResult{}, nil
}

// pass runs one pass and returns the calls it made.
func (host *fakeHost) pass() ([]string, error) {
	host.calls = nil
	host.list()
	err := host.keeper.Pass(context.Background())
	return host.calls, err
}

func (host *fakeHost) held() ([]Coverage, error) {
	return ChatsHeld(host.keeper.Runtime, host.groups, host.keeper.Env, host.clock, testUID)
}

func (host *fakeHost) mustPass() []string {
	host.t.Helper()
	calls, err := host.pass()
	if err != nil {
		host.t.Fatalf("Pass: %v", err)
	}
	return calls
}

// herdrChat is a chat in a Herdr pane: its seat-host, Claude below it, a shell and what the shell runs.
func herdrChat(host int, id string) []running {
	names := []string{
		ourMark(), "CROSSCHAT_CHAT=" + id, "HERDR_SOCKET_PATH=/run/herdr.sock", "HERDR_PANE_ID=pane-" + id,
	}
	return []running{
		{pid: host, parent: 1, argv: "/opt/pfm internal seat-host seat-" + id, env: names},
		{pid: host + 1, parent: host, argv: "claude --resume " + id, name: "2.1.4", env: names},
		{pid: host + 2, parent: host + 1, argv: "bash -c make"},
		{pid: host + 3, parent: host + 2, argv: "worker --all"},
	}
}

func removeAll(t *testing.T, path string) {
	t.Helper()
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
}
