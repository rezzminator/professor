package engineaccount

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"syscall"
)

// Owns reports whether a file or process of uid belongs to owner: owner's own, or, with a pair
// active and owner one of it, the pair's other uid. It is the one ownership rule every private
// directory, cache, log and signal check applies.
func Owns(owner, uid int) bool {
	if uid == owner {
		return true
	}
	pair := sharing()
	if pair == nil {
		return false
	}
	of := func(id int) bool { return id == pair.LaunchUID || id == pair.Account.UID }
	return of(owner) && of(uid)
}

// Trusted is Owns for this process's own uid.
func Trusted(uid int) bool { return Owns(os.Getuid(), uid) }

// LaunchUID is the launching user's uid, the one every per-user rendezvous path is named for
// (pfm-{uid}, tmux-{uid}): this process's own, unless it runs as the active pair's account.
func LaunchUID() int {
	if pair := sharing(); pair != nil && os.Getuid() == pair.Account.UID {
		return pair.LaunchUID
	}
	return os.Getuid()
}

// pairMember is the active pair when this process is one of it, nil otherwise: a third uid shares
// nothing, so its private files and directories stay its own.
func pairMember() *Pair {
	pair := sharing()
	if pair == nil || os.Getuid() != pair.LaunchUID && os.Getuid() != pair.Account.UID {
		return nil
	}
	return pair
}

// Exposed reports whether info, a file or directory a trusted owner holds, is writable by anyone
// outside that owner: group or other write, or, in a process of the pair, other write or group
// write of any group but the account's, the group the pair shares through.
func Exposed(info fs.FileInfo) bool {
	return beyondPair(info, 0o022)
}

// Leaks reports whether info, a file or directory meant private, grants any access outside its
// owner: any group or other bit, or, in a process of the pair, any other bit or a group bit of
// any group but the account's.
func Leaks(info fs.FileInfo) bool {
	return beyondPair(info, 0o077)
}

// beyondPair reports whether info's mode carries a bit of mask (group and other bits) that reaches
// past its owner and, for a process of the pair, the account's group.
func beyondPair(info fs.FileInfo, mask fs.FileMode) bool {
	bits := info.Mode().Perm() & mask
	pair := pairMember()
	if pair == nil || bits&0o007 != 0 {
		return bits != 0
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	return bits != 0 && (!ok || int(stat.Gid) != pair.Account.GID)
}

// PrivateDir is a private directory's mode and group: 0700 and no group (-1), or, in a process of
// the pair, 0770 under the account's group, so both of the pair reach it.
func PrivateDir() (fs.FileMode, int) {
	if pair := pairMember(); pair != nil {
		return 0o770, pair.Account.GID
	}
	return 0o700, -1
}

// PrivateFile is a private file's create mode: 0600, or, in a process of the pair, 0660, so the
// pair's group reaches a file either of it creates.
func PrivateFile() fs.FileMode {
	if pairMember() != nil {
		return 0o660
	}
	return 0o600
}

// SharePrivateFile gives file, one this process just created or opened with PrivateFile's mode,
// that mode whatever the umask cut: with no pair it changes nothing, so a file keeps the mode
// it was created with.
func SharePrivateFile(file *os.File) error {
	want := PrivateFile()
	if want == 0o600 {
		return nil
	}
	info, err := file.Stat()
	if err != nil {
		return fmt.Errorf("stat %s: %w", file.Name(), err)
	}
	if !ownFile(info) || info.Mode().Perm() == want {
		return nil
	}
	if err := file.Chmod(want); err != nil {
		return fmt.Errorf("share %s with the engine account: %w", file.Name(), err)
	}
	return nil
}

// OpenPrivateFile opens path with flag at PrivateFile's mode and gives it that mode whatever the
// umask cut (SharePrivateFile), so the other of the pair can open a lock or file either created.
func OpenPrivateFile(path string, flag int) (*os.File, error) {
	file, err := os.OpenFile(path, flag, PrivateFile())
	if err != nil {
		return nil, err
	}
	if err := SharePrivateFile(file); err != nil {
		return nil, errors.Join(err, file.Close())
	}
	return file, nil
}

// TmuxGrantee is the user a tmux server this process starts must let in (tmux's server-access):
// none with no pair; the account in the launching user's process; the launching user in the
// account's, so each of the pair reaches every chat server either starts. A third uid grants none.
func TmuxGrantee() (string, error) {
	pair := sharing()
	switch {
	case pair == nil:
		return "", nil
	case os.Getuid() == pair.LaunchUID:
		return pair.Account.Name, nil
	case os.Getuid() != pair.Account.UID:
		return "", nil
	}
	activeMu.RLock()
	lookup := lookupUserID
	activeMu.RUnlock()
	launching, err := lookup(strconv.Itoa(pair.LaunchUID))
	if err != nil {
		return "", fmt.Errorf("launching user uid %d: %w", pair.LaunchUID, err)
	}
	return launching.Username, nil
}

// ShareSocket opens path, a socket of the launching user's (Herdr's), to the account: its group
// becomes the account's and its mode 0660. It changes nothing with no pair or outside the launching user's
// process, and refuses a symlink or a file of another uid. The launching user must be a member of
// the account's group for the group change.
func ShareSocket(path string) error {
	pair := sharing()
	if pair == nil || os.Getuid() != pair.LaunchUID {
		return nil
	}
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("share %s with %s: %w", path, pair.Account.Name, err)
	}
	if !info.Mode().IsRegular() && info.Mode().Type() != fs.ModeSocket || !ownFile(info) {
		return fmt.Errorf("share %s with %s: not a socket or file of its own", path, pair.Account.Name)
	}
	if err := os.Lchown(path, -1, pair.Account.GID); err != nil {
		return fmt.Errorf("share %s with %s: group %d: %w", path, pair.Account.Name, pair.Account.GID, err)
	}
	if err := os.Chmod(path, 0o660); err != nil {
		return fmt.Errorf("share %s with %s: mode 0660: %w", path, pair.Account.Name, err)
	}
	return nil
}

// ownFile reports whether info is a file of this process's uid.
func ownFile(info fs.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(stat.Uid) == os.Getuid()
}
