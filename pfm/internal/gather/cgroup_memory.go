package gather

import (
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// NoLimit is a control group's memory limit that limits nothing ("max").
const NoLimit uint64 = math.MaxUint64

// ErrGroupInUse is the kernel's refusal to count the memory below a group that holds processes itself.
var ErrGroupInUse error = syscall.EBUSY

// CountMemoryBelow gives each group right under group a memory count and limits of its own.
func (groups Cgroups) CountMemoryBelow(group string) error {
	return groups.write(group, "cgroup.subtree_control", "+memory")
}

// LimitMemory sets group's limits, NoLimit for none. A limit below what the group holds makes the kernel kill in
// it at once.
func (groups Cgroups) LimitMemory(group string, memory, swap uint64) error {
	for _, limit := range []struct {
		name  string
		bytes uint64
	}{{"memory.swap.max", swap}, {"memory.max", memory}} {
		text := "max"
		if limit.bytes != NoLimit {
			text = strconv.FormatUint(limit.bytes, 10)
		}
		if err := groups.write(group, limit.name, text); err != nil {
			return err
		}
	}
	return nil
}

// Unreclaimable is what of group's memory the kernel cannot take back without a kill where there is no swap:
// all but the file cache and the kernel's own reclaimable caches.
func (groups Cgroups) Unreclaimable(group string) (uint64, error) {
	held, err := groups.Held(group)
	if err != nil {
		return 0, err
	}
	path := groups.file(group, "memory.stat")
	content, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	caches, found := uint64(0), 0
	for _, line := range strings.Split(string(content), "\n") {
		name, value, _ := strings.Cut(line, " ")
		if name != "active_file" && name != "inactive_file" && name != "slab_reclaimable" {
			continue
		}
		bytes, err := strconv.ParseUint(value, 10, 64)
		if err != nil {
			return 0, fmt.Errorf("read %s of %s: %w", name, path, err)
		}
		caches, found = caches+bytes, found+1
	}
	if found != 3 {
		return 0, fmt.Errorf("read %s: %d of its 3 cache lines are there", path, found)
	}
	return held - min(held, caches), nil
}

// GroupMemory is a control group's memory, in bytes: its limits (NoLimit for none), what it holds, and how
// many of its processes the kernel killed for memory since the group began.
type GroupMemory struct {
	Max, SwapMax, Held uint64
	Kills              uint64
}

// Memory reads group's memory.
func (groups Cgroups) Memory(group string) (GroupMemory, error) {
	var memory GroupMemory
	for _, file := range []struct {
		name string
		into *uint64
	}{{"memory.max", &memory.Max}, {"memory.swap.max", &memory.SwapMax}} {
		var err error
		if *file.into, err = groups.number(group, file.name); err != nil {
			return GroupMemory{}, err
		}
	}
	return groups.MemoryUnder(group, memory)
}

// MemoryUnder is Memory of a group whose limits are known, those of limits: it reads what it holds and its kills.
func (groups Cgroups) MemoryUnder(group string, limits GroupMemory) (GroupMemory, error) {
	memory := limits
	var err error
	if memory.Held, err = groups.Held(group); err != nil {
		return GroupMemory{}, err
	}
	path := groups.file(group, "memory.events")
	events, err := os.ReadFile(path)
	if err != nil {
		return GroupMemory{}, err
	}
	for _, line := range strings.Split(string(events), "\n") {
		if count, found := strings.CutPrefix(line, "oom_kill "); found {
			if memory.Kills, err = strconv.ParseUint(count, 10, 64); err != nil {
				return GroupMemory{}, fmt.Errorf("read %s: %w", path, err)
			}
			return memory, nil
		}
	}
	return GroupMemory{}, fmt.Errorf("read %s: no oom_kill line", path)
}

// Held is the memory group holds, in bytes.
func (groups Cgroups) Held(group string) (uint64, error) {
	return groups.number(group, "memory.current")
}

// CPUWeight is group's share of the processor against its siblings, 100 the kernel's default.
func (groups Cgroups) CPUWeight(group string) (uint64, error) {
	return groups.number(group, "cpu.weight")
}

func (groups Cgroups) number(group, name string) (uint64, error) {
	path := groups.file(group, name)
	content, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	text := strings.TrimSpace(string(content))
	if text == "max" {
		return NoLimit, nil
	}
	value, err := strconv.ParseUint(text, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("read %s: %w", path, err)
	}
	return value, nil
}
