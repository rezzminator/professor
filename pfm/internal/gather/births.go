package gather

// Births tells which processes began since a look before, at the cost of those alone: a listing of the whole
// process table costs as much as reading hundreds of processes.
type Births struct {
	Proc string // the process table, "" for the kernel's own; a jail's tells no births
	// before and last are the newest pid there was at the two looks before, 0 for a look not made.
	before, last int
	entries      pidEntries
}

// Look is the living pids given out since the look before the last one, which is far enough back for a process that
// had its pid but was not listed yet. known is false where the host cannot tell them, as at the first two looks and
// once the pids began again from the lowest: only a listing of all processes tells then.
func (births *Births) Look() (pids []int, known bool, err error) {
	last, err := newestPID(births.Proc)
	from, known := births.window(last)
	if err != nil || !known {
		return nil, false, err
	}
	return births.entries.between(from, last)
}

// window moves on to last, the newest pid now or 0 for unknown, and is the first pid to look at.
func (births *Births) window(last int) (from int, known bool) {
	before, between := births.before, births.last
	births.before, births.last = between, last
	return before + 1, 0 < before && before <= between && between <= last
}
