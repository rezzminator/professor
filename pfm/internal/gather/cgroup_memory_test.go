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

func TestUnreclaimableLeavesTheCachesOut(t *testing.T) {
	const caches = "inactive_file 1000\nactive_file 90\nslab_reclaimable 6\n"
	groups := cgroupTree(t, map[string]string{
		"groups/a.scope/memory.current": "4096\n",
		"groups/a.scope/memory.stat":    "anon 9\n" + caches + "shmem 7\nslab_unreclaimable 5\n",
		"groups/b.scope/memory.current": "1000\n", // read a moment before its caches grew
		"groups/b.scope/memory.stat":    caches,
		"groups/c.scope/memory.current": "4096\n",
		"groups/c.scope/memory.stat":    "inactive_file 0\nactive_file 0\n",
		"groups/d.scope/memory.current": "4096\n",
		"groups/d.scope/memory.stat":    "inactive_file many\n",
	})
	for _, tc := range []struct {
		group string
		want  uint64
		fault string // {file} filled in
	}{
		{"/a.scope", 3000, ""},
		{"/b.scope", 0, ""},
		{"/c.scope", 0, "read {file}: 2 of its 3 cache lines are there"},
		{"/d.scope", 0, `read inactive_file of {file}: strconv.ParseUint: parsing "many": invalid syntax`},
	} {
		fault := ""
		got, err := groups.Unreclaimable(tc.group)
		if err != nil {
			fault = strings.ReplaceAll(err.Error(), filepath.Join(groups.Root, tc.group, "memory.stat"), "{file}")
		}
		if got != tc.want || fault != tc.fault {
			t.Errorf("Unreclaimable(%s) = %d, %q, want %d, %q", tc.group, got, fault, tc.want, tc.fault)
		}
	}
	if _, err := groups.Unreclaimable("/e.scope"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Unreclaimable of a group that is gone = %v, want fs.ErrNotExist", err)
	}
}

// A limit is one write to one control file, swap first, and a group in use is told apart from any other refusal.
func TestCgroupsLimitAGroup(t *testing.T) {
	groups := cgroupTree(t, map[string]string{
		"groups/a.scope/cgroup.subtree_control": "", "groups/a.scope/memory.max": "max\n",
		"groups/a.scope/memory.swap.max": "max\n",
	})
	if err := errors.Join(groups.CountMemoryBelow("/a.scope"), groups.LimitMemory("/a.scope", 4096, 0)); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"cgroup.subtree_control": "+memory", "memory.max": "4096", "memory.swap.max": "0",
	} {
		if got, err := os.ReadFile(filepath.Join(groups.Root, "a.scope", name)); err != nil || string(got) != want {
			t.Errorf("%s = %q, %v, want %q", name, got, err, want)
		}
	}
	var wrote []string
	groups.Write = func(path, text string) error {
		wrote = append(wrote, filepath.Base(path)+" "+text)
		return nil
	}
	if err := groups.LimitMemory("/a.scope", NoLimit, NoLimit); err != nil ||
		!slices.Equal(wrote, []string{"memory.swap.max max", "memory.max max"}) {
		t.Errorf("no limit wrote %q, %v", wrote, err)
	}
	for _, answer := range []error{syscall.EBUSY, syscall.ENOENT} {
		groups.Write = func(string, string) error { return answer }
		if err := groups.CountMemoryBelow("/a.scope"); errors.Is(err, ErrGroupInUse) != (answer == syscall.EBUSY) {
			t.Errorf("CountMemoryBelow answered %v = %v", answer, err)
		}
	}
}

// Known limits are not read again: the group here has no file for them.
func TestMemoryUnderReadsWhatIsHeldAndKilled(t *testing.T) {
	groups := cgroupTree(t, map[string]string{
		"groups/a.scope/memory.current": "4096\n",
		"groups/a.scope/memory.events":  "oom 3\noom_kill 2\n",
	})
	got, err := groups.MemoryUnder("/a.scope", GroupMemory{Max: 9, SwapMax: 8, Held: 7, Kills: 6})
	if want := (GroupMemory{Max: 9, SwapMax: 8, Held: 4096, Kills: 2}); err != nil || got != want {
		t.Fatalf("MemoryUnder = %+v, %v, want %+v", got, err, want)
	}
	if _, err := groups.Memory("/a.scope"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Memory without the limits' files = %v, want fs.ErrNotExist", err)
	}
}
