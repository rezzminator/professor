package restart

import (
	"github.com/rezzminator/professor/pfm/internal/engineaccount"
	"github.com/rezzminator/professor/pfm/internal/gather"
)

// ownerUID is the uid a target is expected to run as: the door's, or, with an engine account set
// and the process the account's, that uid, so the door's re-read finds it unchanged.
func (stopper processStopper) ownerUID(pid int) uint32 {
	if identities, ok := stopper.door.Procs.(gather.ProcIdentity); ok {
		if identity, err := identities.ProcessIdentity(pid); err == nil &&
			engineaccount.Owns(int(stopper.door.UID), int(identity.EffectiveUID)) {
			return identity.EffectiveUID
		}
	}
	return stopper.door.UID
}
