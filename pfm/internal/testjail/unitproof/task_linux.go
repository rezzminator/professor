package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
)

// taskReader reads a stopped task: its memory, the directories it holds, its program image. Its buffers are
// reused, so one supervisor owns it.
type taskReader struct {
	proc   string
	buffer [unix.PathMax]byte
	link   [unix.PathMax]byte
	page   uint64
	local  unix.Iovec
	remote unix.RemoteIovec
}

func newTaskReader() *taskReader {
	return &taskReader{proc: processRoot, page: uint64(os.Getpagesize())}
}

// read copies up to size bytes at address into the buffer from offset on, and answers how many.
func (t *taskReader) read(tid uint32, address uint64, offset, size int) (int, error) {
	t.local.Base = &t.buffer[offset]
	t.local.SetLen(size)
	t.remote.Base, t.remote.Len = uintptr(address), size
	got, _, errno := unix.RawSyscall6(unix.SYS_PROCESS_VM_READV, uintptr(tid),
		uintptr(unsafe.Pointer(&t.local)), 1, uintptr(unsafe.Pointer(&t.remote)), 1, 0)
	if errno != 0 {
		return 0, fmt.Errorf("read %d bytes at %#x: %w", size, address, errno)
	}
	return int(got), nil
}

// text is the string at address, at most PATH_MAX of it: the kernel refuses a longer path before it looks
// anything up. It never reads past a page the string does not reach.
func (t *taskReader) text(tid uint32, address uint64) (string, error) {
	for length := 0; ; {
		from := address + uint64(length)
		size := min(int(t.page-from%t.page), len(t.buffer)-length)
		if length == 0 {
			size = min(size, 256) // most paths end here
		}
		got, err := t.read(tid, from, length, size)
		if err != nil {
			return "", err
		}
		if end := bytes.IndexByte(t.buffer[length:length+got], 0); end >= 0 {
			return string(t.buffer[:length+end]), nil
		}
		if length += got; got == 0 || length == len(t.buffer) {
			return string(t.buffer[:length]), nil
		}
	}
}

// bytes is the size bytes at address, size at most PATH_MAX; the answer lives until the next read.
func (t *taskReader) bytes(tid uint32, address uint64, size int) ([]byte, error) {
	if size == 0 {
		return nil, nil
	}
	got, err := t.read(tid, address, 0, size)
	if err == nil && got < size {
		err = fmt.Errorf("read %d bytes at %#x: %d came", size, address, got)
	}
	return t.buffer[:got], err
}

// words is an exec's argument vector, as many words as a row shows.
func (t *taskReader) words(tid uint32, address uint64) ([]string, error) {
	const shown = 64
	var words []string
	for ; address != 0 && len(words) < shown; address += 8 {
		pointer, err := t.bytes(tid, address, 8)
		if err != nil {
			return nil, err
		}
		at := *(*uint64)(unsafe.Pointer(&pointer[0]))
		if at == 0 {
			break
		}
		word, err := t.text(tid, at)
		if err != nil {
			return nil, err
		}
		words = append(words, word)
	}
	return words, nil
}

// directory names the directory a relative path starts from: the task's working directory for AT_FDCWD, else
// what its descriptor fd holds. A removed directory keeps the name it had; one whose path passes PATH_MAX is
// spelled under the nearest directory above it that has a name.
func (t *taskReader) directory(tid uint32, fd int32) (string, error) {
	link := t.proc + "/" + strconv.FormatUint(uint64(tid), 10)
	if fd == unix.AT_FDCWD {
		link += "/cwd"
	} else {
		link += "/fd/" + strconv.Itoa(int(fd))
	}
	name, err := t.readLink(link)
	if errors.Is(err, unix.ENAMETOOLONG) {
		return t.deepDirectory(link)
	}
	if err != nil {
		return "", fmt.Errorf("name the directory %s: %w", link, err)
	}
	return name, nil
}

func (t *taskReader) readLink(link string) (string, error) {
	const removed = " (deleted)"
	size, err := unix.Readlink(link, t.link[:])
	if err != nil {
		return "", err
	}
	name := string(t.link[:size])
	if was, gone := strings.CutSuffix(name, removed); gone && nothingAt(name) {
		return was, nil
	}
	return name, nil
}

func (t *taskReader) deepDirectory(link string) (string, error) {
	at, err := unix.Open(link, unix.O_PATH|unix.O_CLOEXEC, 0)
	if err != nil {
		return "", fmt.Errorf("open the directory %s: %w", link, err)
	}
	for depth := 1; ; depth++ {
		above, err := unix.Openat(at, "..", unix.O_PATH|unix.O_CLOEXEC, 0)
		if closeErr := unix.Close(at); err == nil && closeErr != nil {
			err = errors.Join(closeErr, unix.Close(above))
		}
		if err != nil {
			return "", fmt.Errorf("climb from the directory %s: %w", link, err)
		}
		at = above
		name, err := t.readLink(t.proc + "/self/fd/" + strconv.Itoa(at))
		if errors.Is(err, unix.ENAMETOOLONG) {
			continue
		}
		if err = errors.Join(err, unix.Close(at)); err != nil {
			return "", fmt.Errorf("name a directory above %s: %w", link, err)
		}
		return name + strings.Repeat("/"+unnamedStep, depth), nil
	}
}

// image tells one program image from the next: where its code, stack and heap begin, fresh at every exec and
// copied by a fork. Zero addresses are a task the kernel will not show. parent is its parent process.
type image struct{ code, stack, heap string }

func (i image) hidden() bool { return i.stack == "0" }

func (t *taskReader) image(tid uint32) (found image, parent int, err error) {
	path := t.proc + "/" + strconv.FormatUint(uint64(tid), 10) + "/stat"
	body, err := os.ReadFile(path)
	if err != nil {
		return image{}, 0, err
	}
	// the program's name, in parentheses, may hold anything: the numbers start after its last one
	fields := strings.Fields(string(body[bytes.LastIndexByte(body, ')')+1:]))
	const first = 3 // proc(5) numbers the fields from 1, the state the third
	if len(fields) <= 47-first {
		return image{}, 0, fmt.Errorf("%s has %d fields", path, len(fields))
	}
	if parent, err = strconv.Atoi(fields[4-first]); err != nil {
		return image{}, 0, fmt.Errorf("%s: %w", path, err)
	}
	return image{code: fields[26-first], stack: fields[28-first], heap: fields[47-first]}, parent, nil
}
