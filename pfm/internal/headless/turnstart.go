package headless

// WithTurnStart is status with TurnStartedAt as its final State has it: every
// door that changes the State of an inspected status ends in it.
func (status Status) WithTurnStart() Status {
	status.TurnStartedAt = ""
	if status.State == StateWorking {
		status.TurnStartedAt = status.turnStart
	}
	return status
}

// turnStartSuffix ends a SEEN or WORKING row, after every older member, with
// when the working seat's turn began.
func turnStartSuffix(status Status) string {
	if status.TurnStartedAt == "" {
		return ""
	}
	return " turn_started_at=" + status.TurnStartedAt
}
