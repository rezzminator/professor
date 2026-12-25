package main

import (
	"testing"

	"golang.org/x/sys/unix"
)

// decide runs the filter over one call as the kernel does: the only instructions it is built of are a load of
// a word, two jumps and an answer.
func decide(t *testing.T, program []unix.SockFilter, number, architecture uint32) uint32 {
	t.Helper()
	var word uint32
	for at := 0; at < len(program); at++ {
		instruction := program[at]
		taken := false
		switch instruction.Code {
		case unix.BPF_LD | unix.BPF_W | unix.BPF_ABS:
			word = map[uint32]uint32{0: number, 4: architecture}[instruction.K]
			continue
		case unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K:
			taken = word == instruction.K
		case unix.BPF_JMP | unix.BPF_JGE | unix.BPF_K:
			taken = word >= instruction.K
		case unix.BPF_RET | unix.BPF_K:
			return instruction.K
		default:
			t.Fatalf("instruction %d has code %#x", at, instruction.Code)
		}
		if taken {
			at += int(instruction.Jt)
		} else {
			at += int(instruction.Jf)
		}
	}
	t.Fatal("the filter ends without an answer")
	return 0
}

// The filter stops exactly the traced calls, every call of another architecture and every one of another numbering.
func TestTheFilterStopsWhatIsJudged(t *testing.T) {
	const stop, run = unix.SECCOMP_RET_USER_NOTIF, unix.SECCOMP_RET_ALLOW
	program, stopped := filterProgram(), 0
	for number := range int32(1024) {
		want := uint32(run)
		if _, traced := tracedCalls[number]; traced {
			want = stop
			stopped++
		}
		if got := decide(t, program, uint32(number), nativeArch); got != want {
			t.Errorf("call %d: %#x, want %#x", number, got, want)
		}
		if got := decide(t, program, uint32(number), nativeArch+1); got != stop {
			t.Errorf("call %d of another architecture: %#x, want %#x", number, got, uint32(stop))
		}
		if foreignCalls != 0 {
			if got := decide(t, program, uint32(foreignCalls)+uint32(number), nativeArch); got != stop {
				t.Errorf("call %d of another numbering: %#x, want %#x", number, got, uint32(stop))
			}
		}
	}
	if stopped != len(tracedCalls) {
		t.Errorf("%d traced calls below 1024, want all %d", stopped, len(tracedCalls))
	}
}

// The calls that name a path, by what the rules make of it.
func TestWhatACallDoesWithItsPaths(t *testing.T) {
	for number, want := range map[int32]traced{
		unix.SYS_OPENAT:            {"openat", []slot{{0, 1, opens}}},
		unix.SYS_NEWFSTATAT:        {"newfstatat", []slot{{0, 1, reads}}},
		unix.SYS_CHDIR:             {"chdir", []slot{{cwd, 0, reads}}},
		unix.SYS_INOTIFY_ADD_WATCH: {"inotify_add_watch", []slot{{cwd, 1, reads}}},
		unix.SYS_MKDIRAT:           {"mkdirat", []slot{{0, 1, writes}}},
		unix.SYS_SETXATTR:          {"setxattr", []slot{{cwd, 0, writes}}},
		unix.SYS_RENAMEAT2:         {"renameat2", []slot{{0, 1, writes}, {2, 3, writes}}},
		unix.SYS_SYMLINKAT:         {"symlinkat", []slot{{1, 2, writes}}},
		unix.SYS_EXECVE:            {"execve", []slot{{cwd, 0, starts}}},
		unix.SYS_EXECVEAT:          {"execveat", []slot{{0, 1, starts}}},
		unix.SYS_CONNECT:           {"connect", []slot{{cwd, 1, connects}}},
		unix.SYS_BIND:              {"bind", []slot{{cwd, 1, connects}}},
	} {
		got := tracedCalls[number]
		if got.name != want.name || len(got.slots) != len(want.slots) {
			t.Errorf("call %d: %v, want %v", number, got, want)
			continue
		}
		for i := range want.slots {
			if got.slots[i] != want.slots[i] {
				t.Errorf("%s: path %d is %v, want %v", want.name, i, got.slots[i], want.slots[i])
			}
		}
	}
}
