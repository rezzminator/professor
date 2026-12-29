package main

import (
	"maps"
	"os"
	"runtime"
	"slices"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	childVerb   = "child"
	childSocket = 3 // the first inherited file: where the supervisor waits for the filter's listener
)

// filterProgram stops each traced call for the supervisor, and every call of another architecture or
// numbering, which the supervisor reports as one it cannot judge.
func filterProgram() []unix.SockFilter {
	const (
		load    = unix.BPF_LD | unix.BPF_W | unix.BPF_ABS
		equal   = unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K
		atLeast = unix.BPF_JMP | unix.BPF_JGE | unix.BPF_K
		answer  = unix.BPF_RET | unix.BPF_K
		number  = 0 // offsets in struct seccomp_data
		arch    = 4
	)
	calls := slices.Sorted(maps.Keys(tracedCalls))
	program := []unix.SockFilter{
		{Code: load, K: arch},
		{Code: equal, Jt: 1, K: nativeArch},
		{Code: answer, K: unix.SECCOMP_RET_USER_NOTIF},
		{Code: load, K: number},
	}
	if foreignCalls != 0 {
		program = append(program, unix.SockFilter{Code: atLeast, Jt: uint8(len(calls) + 1), K: foreignCalls})
	}
	for i, call := range calls {
		program = append(program, unix.SockFilter{Code: equal, Jt: uint8(len(calls) - i), K: uint32(call)})
	}
	return append(
		program,
		unix.SockFilter{
			Code: answer,
			K:    unix.SECCOMP_RET_ALLOW,
		},
		unix.SockFilter{Code: answer, K: unix.SECCOMP_RET_USER_NOTIF},
	)
}

// execFiltered is the traced process before its exec: it puts this one thread behind the filter, hands the
// filter's listener to the supervisor and becomes the test binary. Between the filter and the exec it makes
// no traced call. It returns only when it could not.
func execFiltered(argv []string) int {
	runtime.LockOSThread()
	path, err := unix.BytePtrFromString(argv[0])
	if err != nil {
		return childFailed("name the binary", err)
	}
	words, err := pointers(argv)
	if err != nil {
		return childFailed("pass the arguments", err)
	}
	env, err := pointers(os.Environ())
	if err != nil {
		return childFailed("pass the environment", err)
	}
	// an unprivileged process may filter itself only once no exec can raise its privileges
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return childFailed("give up new privileges", err)
	}
	instructions := filterProgram()
	program := unix.SockFprog{Len: uint16(len(instructions)), Filter: &instructions[0]}
	install := func(flags uintptr) (uintptr, unix.Errno) {
		fd, _, errno := unix.Syscall(
			unix.SYS_SECCOMP,
			unix.SECCOMP_SET_MODE_FILTER,
			flags,
			uintptr(unsafe.Pointer(&program)),
		)
		return fd, errno
	}
	// WAIT_KILLABLE_RECV: a signal, the Go runtime's own preemption too, never restarts a call already read
	listener, errno := install(unix.SECCOMP_FILTER_FLAG_NEW_LISTENER | unix.SECCOMP_FILTER_FLAG_WAIT_KILLABLE_RECV)
	if errno == unix.EINVAL { // a kernel before 5.19
		listener, errno = install(unix.SECCOMP_FILTER_FLAG_NEW_LISTENER)
	}
	if errno != 0 {
		return childFailed("install the filter", errno)
	}
	if err := unix.Sendmsg(childSocket, []byte{0}, unix.UnixRights(int(listener)), nil, 0); err != nil {
		return childFailed("hand over the filter's listener", err)
	}
	for _, fd := range []int{int(listener), childSocket} {
		if err := unix.Close(fd); err != nil {
			return childFailed("close an own descriptor", err)
		}
	}
	_, _, errno = unix.RawSyscall(unix.SYS_EXECVE, uintptr(unsafe.Pointer(path)),
		uintptr(unsafe.Pointer(&words[0])), uintptr(unsafe.Pointer(&env[0])))
	return childFailed("start "+argv[0], errno)
}

func pointers(words []string) ([]*byte, error) {
	list := make([]*byte, 0, len(words)+1)
	for _, word := range words {
		pointer, err := unix.BytePtrFromString(word)
		if err != nil {
			return nil, err
		}
		list = append(list, pointer)
	}
	return append(list, nil), nil
}

func childFailed(step string, err error) int {
	return blind(step+":", err)
}
