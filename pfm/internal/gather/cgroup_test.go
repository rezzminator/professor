package gather

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

// cgroupTree is a Linux-shaped process table and control group tree holding files, "proc/…" or "groups/…".
func cgroupTree(t *testing.T, files map[string]string) Cgroups {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return Cgroups{Proc: filepath.Join(root, "proc"), Root: filepath.Join(root, "groups")}
}

func TestCgroupsReadAGroupAndAProcess(t *testing.T) {
	groups := cgroupTree(t, map[string]string{
		"groups/cgroup.controllers":              "cpu memory\n",
		"groups/a.slice/cpu.weight":              "1000\n",
		"groups/a.slice/b.scope/memory.max":      "2147483648\n",
		"groups/a.slice/b.scope/memory.swap.max": "max\n",
		"groups/a.slice/b.scope/memory.current":  "4096\n",
		"groups/a.slice/b.scope/memory.events":   "low 0\noom 4\noom_kill 3\noom_group_kill 0\n",
		"groups/a.slice/c.scope/memory.max":      "many\n",
		"groups/a.slice/d.scope/memory.max":      "max\n",
		"groups/a.slice/d.scope/memory.swap.max": "0\n",
		"groups/a.slice/d.scope/memory.current":  "0\n",
		"groups/a.slice/d.scope/memory.events":   "oom 4\n",
		"groups/a.slice/b.scope/cgroup.procs":    "7\n8\n",
		"groups/a.slice/d.scope/cgroup.procs":    "",
		"proc/7/cgroup":                          "0::/a.slice/b.scope\n",
		"proc/8/cgroup":                          "12:memory:/x\n0::/a.slice/b.scope (deleted)\n",
		"proc/9/cgroup":                          "4:memory:/x\n",
		"proc/7/status": "Name:\ttmux: server\nState:\tS (sleeping)\nUid:\t1000\t1001\t1000\t1000\n" +
			"VmRSS:\t     100 kB\nVmPTE:\t       4 kB\nVmSwap:\t      10 kB\nVmHWM:\t 900 kB\nThreads:\t1\n",
		"proc/8/status":        "Name:\tcat\nState:\tZ (zombie)\nUid:\t1000\t1000\t1000\t1000\nThreads:\t1\n",
		"proc/9/status":        "Name:\tcat\nState:\tR (running)\nUid:\t1000\t1000\t1000\t1000\nThreads:\t0\n",
		"proc/7/oom_score_adj": "500\n",
	})
	if err := groups.Mounted(); err != nil {
		t.Fatalf("Mounted = %v, want nil", err)
	}
	if err := (Cgroups{Root: t.TempDir()}).Mounted(); !errors.Is(err, ErrNoCgroups) {
		t.Fatalf("Mounted over an empty tree = %v, want ErrNoCgroups", err)
	}
	for pid, want := range map[int]string{7: "/a.slice/b.scope", 8: "/a.slice/b.scope"} {
		if got, err := groups.GroupOf(pid); err != nil || got != want {
			t.Errorf("GroupOf(%d) = %q, %v, want %q", pid, got, err, want)
		}
	}
	if _, err := groups.GroupOf(9); !errors.Is(err, ErrNoCgroups) {
		t.Errorf("GroupOf on cgroup v1 = %v, want ErrNoCgroups", err)
	}
	if _, err := groups.GroupOf(10); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("GroupOf a gone process = %v, want fs.ErrNotExist", err)
	}
	if got, err := groups.Children(
		"/a.slice",
	); err != nil ||
		!slices.Equal(got, []string{"b.scope", "c.scope", "d.scope"}) {
		t.Errorf("Children = %q, %v", got, err)
	}
	want := GroupMemory{Max: 2 << 30, SwapMax: NoLimit, Held: 4096, Kills: 3}
	if got, err := groups.Memory("/a.slice/b.scope"); err != nil || got != want {
		t.Errorf("Memory = %+v, %v, want %+v", got, err, want)
	}
	for group, want := range map[string]string{
		"/a.slice/c.scope": "invalid syntax", "/a.slice/d.scope": "no oom_kill line", "/a.slice": "no such file",
	} {
		if _, err := groups.Memory(group); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Memory(%s) = %v, want %q", group, err, want)
		}
	}
	for group, want := range map[string][]int{"/a.slice/b.scope": {7, 8}, "/a.slice/d.scope": nil} {
		if got, err := groups.Processes(group); err != nil || !slices.Equal(got, want) {
			t.Errorf("Processes(%s) = %v, %v, want %v", group, got, err, want)
		}
	}
	if _, err := groups.Processes("/gone.scope"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Processes of a group that is gone = %v, want fs.ErrNotExist", err)
	}
	if got, err := groups.CPUWeight("/a.slice"); err != nil || got != 1000 {
		t.Errorf("CPUWeight = %d, %v, want 1000", got, err)
	}
	status := MemoryStatus{
		ProcessIdentity: ProcessIdentity{EffectiveUID: 1001, Command: "tmux: server"},
		Bytes:           114 * 1024,
	}
	if got, err := groups.Status(7); err != nil || got != status {
		t.Errorf("Status(7) = %+v, %v, want %+v", got, err, status)
	}
	if got, err := groups.Status(8); err != nil || !got.Zombie || got.Bytes != 0 {
		t.Errorf("Status of a zombie = %+v, %v, want a zombie of 0 bytes", got, err)
	}
	if _, err := groups.Status(9); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Status of a process just let go = %v, want fs.ErrNotExist", err)
	}
	for _, want := range []int{500, 0} { // 0 over 500: nothing of the longer text stays
		if got, err := groups.OOMScoreAdj(7); err != nil || got != want {
			t.Errorf("OOMScoreAdj = %d, %v, want %d", got, err, want)
		}
		if err := groups.SetOOMScoreAdj(7, 0); err != nil {
			t.Fatal(err)
		}
	}
	if err := groups.SetOOMScoreAdj(8, 0); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("SetOOMScoreAdj on a gone process = %v, want fs.ErrNotExist", err)
	}
}

// A change to a group is one write to one control file; a group already made stays as it is.
func TestCgroupsMoveAProcess(t *testing.T) {
	groups := cgroupTree(t, map[string]string{"groups/a.scope/jobs/cgroup.procs": ""})
	for _, name := range []string{"/a.scope/jobs", "/a.scope/chat", "/a.scope/chat"} {
		if err := groups.MakeGroup(name); err != nil {
			t.Fatalf("MakeGroup(%s) = %v", name, err)
		}
	}
	if got, err := groups.Children("/a.scope"); err != nil || !slices.Equal(got, []string{"chat", "jobs"}) {
		t.Errorf("Children = %q, %v, want both made", got, err)
	}
	if err := groups.MakeGroup("/gone.scope/jobs"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("MakeGroup below nothing = %v, want fs.ErrNotExist", err)
	}
	if err := groups.Enter(7, "/a.scope/jobs"); err != nil {
		t.Fatal(err)
	}
	if got, err := groups.Processes("/a.scope/jobs"); err != nil || !slices.Equal(got, []int{7}) {
		t.Errorf("Processes = %v, %v, want 7 alone", got, err)
	}
	if err := groups.Enter(7, "/gone.scope"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Enter a group that is gone = %v, want fs.ErrNotExist", err)
	}
	groups.Write = func(string, string) error { return syscall.ESRCH }
	if err := groups.Enter(8, "/a.scope"); err != nil {
		t.Errorf("Enter for a process that ended = %v, want nil", err)
	}
}
