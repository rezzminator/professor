package main

import (
	"encoding/binary"
	"fmt"
	"net/netip"
	"strings"

	"golang.org/x/sys/unix"
)

const (
	cwd             = -1  // a slot whose relative path starts from the working directory
	opens    access = 'o' // read or written, as the open flags beside the path say
	starts   access = 'x' // a program start
	connects access = 's' // a socket address, not a path
)

// slot is where a call passes one path: the argument of the directory it starts from, its own, what the call
// does with it.
type slot struct {
	dir, path int
	mode      access
}

type traced struct {
	name  string
	slots []slot
}

var (
	at0      = []slot{{cwd, 0, reads}}
	write0   = []slot{{cwd, 0, writes}}
	readAt   = []slot{{0, 1, reads}}
	writeAt  = []slot{{0, 1, writes}}
	writeTwo = []slot{{0, 1, writes}, {2, 3, writes}}
)

// tracedCalls is every call that names a path or a peer: strace's own %file set without getcwd, whose string
// is its answer, plus connect and bind.
var tracedCalls = func() map[int32]traced {
	calls := map[int32]traced{
		unix.SYS_OPENAT: {"openat", []slot{{0, 1, opens}}}, unix.SYS_OPENAT2: {"openat2", []slot{{0, 1, opens}}},
		unix.SYS_CHDIR: {"chdir", at0}, unix.SYS_CHROOT: {"chroot", at0}, unix.SYS_STATFS: {"statfs", at0},
		unix.SYS_GETXATTR: {"getxattr", at0}, unix.SYS_LGETXATTR: {"lgetxattr", at0},
		unix.SYS_LISTXATTR: {"listxattr", at0}, unix.SYS_LLISTXATTR: {"llistxattr", at0},
		unix.SYS_SWAPON: {"swapon", at0}, unix.SYS_SWAPOFF: {"swapoff", at0},
		unix.SYS_UMOUNT2: {"umount2", at0}, unix.SYS_ACCT: {"acct", at0},
		unix.SYS_QUOTACTL:   {"quotactl", []slot{{cwd, 1, reads}}},
		unix.SYS_NEWFSTATAT: {"newfstatat", readAt}, unix.SYS_STATX: {"statx", readAt},
		unix.SYS_FACCESSAT: {"faccessat", readAt}, unix.SYS_FACCESSAT2: {"faccessat2", readAt},
		unix.SYS_READLINKAT: {"readlinkat", readAt}, unix.SYS_NAME_TO_HANDLE_AT: {"name_to_handle_at", readAt},
		unix.SYS_OPEN_TREE: {"open_tree", readAt}, unix.SYS_OPEN_TREE_ATTR: {"open_tree_attr", readAt},
		unix.SYS_FSPICK: {"fspick", readAt}, unix.SYS_GETXATTRAT: {"getxattrat", readAt},
		unix.SYS_LISTXATTRAT: {"listxattrat", readAt}, unix.SYS_FILE_GETATTR: {"file_getattr", readAt},
		unix.SYS_INOTIFY_ADD_WATCH: {"inotify_add_watch", []slot{{cwd, 1, reads}}},
		unix.SYS_FANOTIFY_MARK:     {"fanotify_mark", []slot{{3, 4, reads}}},
		unix.SYS_TRUNCATE:          {"truncate", write0},
		unix.SYS_SETXATTR:          {"setxattr", write0}, unix.SYS_LSETXATTR: {"lsetxattr", write0},
		unix.SYS_REMOVEXATTR: {"removexattr", write0}, unix.SYS_LREMOVEXATTR: {"lremovexattr", write0},
		unix.SYS_MKDIRAT: {"mkdirat", writeAt}, unix.SYS_UNLINKAT: {"unlinkat", writeAt},
		unix.SYS_FCHMODAT: {"fchmodat", writeAt}, unix.SYS_FCHMODAT2: {"fchmodat2", writeAt},
		unix.SYS_FCHOWNAT: {"fchownat", writeAt}, unix.SYS_MKNODAT: {"mknodat", writeAt},
		unix.SYS_UTIMENSAT: {"utimensat", writeAt}, unix.SYS_MOUNT_SETATTR: {"mount_setattr", writeAt},
		unix.SYS_SETXATTRAT: {"setxattrat", writeAt}, unix.SYS_REMOVEXATTRAT: {"removexattrat", writeAt},
		unix.SYS_FILE_SETATTR: {"file_setattr", writeAt},
		unix.SYS_RENAMEAT:     {"renameat", writeTwo}, unix.SYS_RENAMEAT2: {"renameat2", writeTwo},
		unix.SYS_LINKAT: {"linkat", writeTwo}, unix.SYS_MOVE_MOUNT: {"move_mount", writeTwo},
		unix.SYS_SYMLINKAT:  {"symlinkat", []slot{{1, 2, writes}}},
		unix.SYS_MOUNT:      {"mount", []slot{{cwd, 1, writes}}},
		unix.SYS_PIVOT_ROOT: {"pivot_root", []slot{{cwd, 0, writes}, {cwd, 1, writes}}},
		unix.SYS_EXECVE:     {"execve", []slot{{cwd, 0, starts}}},
		unix.SYS_EXECVEAT:   {"execveat", []slot{{0, 1, starts}}},
		unix.SYS_CONNECT:    {"connect", []slot{{cwd, 1, connects}}},
		unix.SYS_BIND:       {"bind", []slot{{cwd, 1, connects}}},
	}
	for number, call := range platformCalls {
		calls[number] = call
	}
	return calls
}()

const writeFlags = unix.O_WRONLY | unix.O_RDWR | unix.O_CREAT | unix.O_TRUNC | unix.O_APPEND

// request reads what the stopped call names into s.asking. An error is a call that could not be read.
func (s *supervisor) request(n *notification, call traced) error {
	r := &s.asking
	r.name, r.paths, r.argv, r.peer, r.unix = call.name, r.paths[:0], nil, "", false
	for _, at := range call.slots {
		if at.mode == connects {
			return s.address(n)
		}
		a := asked{mode: at.mode, void: n.args[at.path] == 0}
		if !a.void {
			text, err := s.task.text(n.pid, n.args[at.path])
			if err != nil {
				return err
			}
			a.path = text
		}
		var err error
		switch at.mode {
		case opens:
			a.mode, err = s.openMode(n, at.path+1)
		case starts:
			argv := n.args[at.path+1]
			r.argv, err = s.task.words(n.pid, argv)
		}
		if err != nil {
			return err
		}
		if a.void && at.dir == cwd {
			continue // no path and no directory: the kernel refuses it before it looks anything up
		}
		if a.path == "" || a.path[0] != '/' {
			from := int32(unix.AT_FDCWD)
			if at.dir != cwd {
				from = int32(n.args[at.dir])
			}
			if a.dir, err = s.task.directory(n.pid, from); err != nil {
				return err
			}
		}
		r.paths = append(r.paths, a)
	}
	return nil
}

func (s *supervisor) openMode(n *notification, at int) (access, error) {
	flags := n.args[at]
	if n.nr == unix.SYS_OPENAT2 { // a pointer to struct open_how, its flags first
		how, err := s.task.bytes(n.pid, flags, 8)
		if err != nil {
			return reads, err
		}
		flags = binary.NativeEndian.Uint64(how)
	}
	if flags&writeFlags != 0 {
		return writes, nil
	}
	return reads, nil
}

// address reads a connect's or bind's peer: empty for one the rules allow whatever it reaches (a loopback
// address, a socket unbound again), a unix path as the request's path, anything else as text.
func (s *supervisor) address(n *notification) error {
	r := &s.asking
	if n.args[1] == 0 {
		r.peer = "NULL"
		return nil
	}
	body, err := s.task.bytes(n.pid, n.args[1], int(min(n.args[2], unix.SizeofSockaddrAny)))
	if err != nil {
		return err
	}
	if len(body) < 2 {
		r.peer = fmt.Sprintf("{address of %d bytes}", len(body))
		return nil
	}
	path := ""
	if r.peer, path = peerOf(body); path == "" {
		return nil
	}
	r.unix = true
	a := asked{path: path, mode: writes}
	if path[0] != '/' {
		if a.dir, err = s.task.directory(n.pid, unix.AT_FDCWD); err != nil {
			return err
		}
	}
	r.paths = append(r.paths, a)
	return nil
}

// peerOf spells a socket address as the reach rows do; path is a unix socket's, which the rules judge.
func peerOf(body []byte) (peer, path string) {
	family, rest := binary.NativeEndian.Uint16(body), body[2:]
	switch {
	case family == unix.AF_UNSPEC:
		return "", ""
	case family == unix.AF_INET && len(rest) >= 6:
		address, port := netip.AddrFrom4([4]byte(rest[2:6])), binary.BigEndian.Uint16(rest)
		if address.IsLoopback() {
			return "", ""
		}
		return fmt.Sprintf(
			`{sa_family=AF_INET, sin_port=htons(%d), sin_addr=inet_addr(%q)}`,
			port,
			address.String(),
		), ""
	case family == unix.AF_INET6 && len(rest) >= 22:
		address, port := netip.AddrFrom16([16]byte(rest[6:22])), binary.BigEndian.Uint16(rest)
		if address == netip.IPv6Loopback() || (address.Is4In6() && address.Unmap().IsLoopback()) {
			return "", ""
		}
		return fmt.Sprintf(
			`{sa_family=AF_INET6, sin6_port=htons(%d), inet_pton(AF_INET6, %q)}`,
			port,
			address.String(),
		), ""
	case family == unix.AF_UNIX && len(rest) > 1 && rest[0] == 0:
		return "@" + strings.TrimRight(string(rest[1:]), "\x00"), ""
	case family == unix.AF_UNIX && len(rest) > 0 && rest[0] != 0:
		path, _, _ = strings.Cut(string(rest), "\x00")
		return path, path
	default:
		return fmt.Sprintf("{sa_family=%d, %d bytes}", family, len(body)), ""
	}
}
