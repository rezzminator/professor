package main

import "golang.org/x/sys/unix"

const (
	nativeArch = unix.AUDIT_ARCH_X86_64
	// foreignCalls is where the x32 calls start: the same architecture word, other numbers.
	foreignCalls = 0x40000000
)

// platformCalls are the calls only this architecture still has.
var platformCalls = map[int32]traced{
	unix.SYS_OPEN: {"open", []slot{{cwd, 0, opens}}}, unix.SYS_CREAT: {"creat", []slot{{cwd, 0, writes}}},
	unix.SYS_STAT: {"stat", at0}, unix.SYS_LSTAT: {"lstat", at0}, unix.SYS_ACCESS: {"access", at0},
	unix.SYS_READLINK: {"readlink", at0}, unix.SYS_USELIB: {"uselib", at0},
	unix.SYS_MKDIR: {"mkdir", write0}, unix.SYS_RMDIR: {"rmdir", write0}, unix.SYS_UNLINK: {"unlink", write0},
	unix.SYS_CHMOD: {"chmod", write0}, unix.SYS_CHOWN: {"chown", write0}, unix.SYS_LCHOWN: {"lchown", write0},
	unix.SYS_UTIME: {"utime", write0}, unix.SYS_UTIMES: {"utimes", write0}, unix.SYS_MKNOD: {"mknod", write0},
	unix.SYS_FUTIMESAT: {"futimesat", []slot{{0, 1, writes}}},
	unix.SYS_RENAME:    {"rename", []slot{{cwd, 0, writes}, {cwd, 1, writes}}},
	unix.SYS_LINK:      {"link", []slot{{cwd, 0, writes}, {cwd, 1, writes}}},
	unix.SYS_SYMLINK:   {"symlink", []slot{{cwd, 1, writes}}},
}
