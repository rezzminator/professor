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
