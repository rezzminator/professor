package gather

import (
	"errors"
	"syscall"

	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/engineaccount"
)

// WrapEngineStart is engineaccount.WrapStart for a start whose binary may be pfm's own Claude launcher
// shim: the shim is pfm, never the engine, so it starts as it is, and the launcher passes the door
// at its exec of the real Claude. Only a shim read as one skips the door: one that cannot be read
// passes it, so the door, never a guess, decides.
func WrapEngineStart(binary string, argv, env []string) (string, []string, error) {
	if !engineaccount.Wraps() {
		return binary, argv, nil
	}
	if shim, read := readsAsPfmClaudeShim(binary); shim && read {
		return binary, argv, nil
	}
	return engineaccount.WrapStart(binary, argv, env)
}

// signalAsAccount sends a signal as the engine account; a test records it instead.
var signalAsAccount = deps.SignalAsAccount

// send signals the opened target. The launching user may not signal a process of the engine
// account (EPERM): once the door's identity checks held, the signal goes by pid as the account.
// shortcut: the relay names a pid, not the pidfd, so a pid reused between the last re-read and
// sudo's kill takes it; upgrade by a relay that holds the pidfd (pidfd_send_signal as the account).
func (door Door) send(handle Handle, target Identity, sig syscall.Signal) error {
	err := handle.Signal(sig)
	if errors.Is(err, syscall.EPERM) && target.UID != door.UID && engineaccount.Owns(int(door.UID), int(target.UID)) {
		return signalAsAccount(target.PID, sig)
	}
	return err
}
