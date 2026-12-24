package tmux

import "strings"

// sequenceBytes keeps one sequence well inside the 16 KiB tmux carries in a
// client message (launch.go).
const sequenceBytes = 8 << 10

// Sequences joins commands into as few tmux invocations as carry them: a tmux
// client runs them in order and stops at the first that fails, for one process
// start instead of one each. An argument ending in a semicolon, which tmux
// would read as the separator, is escaped.
func Sequences(commands [][]string) [][]string {
	var sequences [][]string
	size := 0
	for _, command := range commands {
		length := 0
		escaped := make([]string, len(command))
		for index, argument := range command {
			if strings.HasSuffix(argument, ";") {
				argument = strings.TrimSuffix(argument, ";") + `\;`
			}
			escaped[index] = argument
			length += len(argument) + 1
		}
		if last := len(sequences) - 1; last >= 0 && size+2+length <= sequenceBytes {
			sequences[last] = append(append(sequences[last], ";"), escaped...)
			size += length + 2
			continue
		}
		sequences, size = append(sequences, escaped), length
	}
	return sequences
}
