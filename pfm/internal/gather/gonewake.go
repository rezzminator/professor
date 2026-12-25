package gather

// GoneWake is a clock.Pace's Wake for the end of the process pid names now: it
// answers true once that process is gone, is a zombie (a tmux pane kept with
// remain-on-exit holds its dead process as one), or its pid names another
// process. A pid already ended wakes at once; one that cannot be read has no
// wake (nil), and the caller's own check decides alone: this is a hint of when
// to look, never the proof that a chat ended.
func GoneWake(proc interface {
	Stat(pid int) (ProcStat, error)
}, pid int,
) func() bool {
	if pid <= 0 {
		return nil
	}
	identities, _ := proc.(ProcIdentity)
	read := func() (start uint64, ended bool, err error) {
		stat, err := proc.Stat(pid)
		if err != nil {
			return 0, IsGone(err), err
		}
		if identities != nil {
			identity, err := identities.ProcessIdentity(pid)
			ended = err == nil && identity.Zombie
		}
		return stat.StartTime, ended, nil
	}
	watched, ended, err := read()
	if ended {
		return func() bool { return true }
	}
	if err != nil {
		return nil
	}
	return func() bool {
		start, ended, err := read()
		return ended || err == nil && start != watched
	}
}
