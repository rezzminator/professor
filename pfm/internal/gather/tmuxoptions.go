package gather

import (
	"context"
	"fmt"
	"strings"

	pfmtmux "github.com/rezzminator/professor/pfm/internal/tmux"
)

// optionEnd is the line tmux prints after each option ShowGlobalOptions reads.
const optionEnd = "==pfm-option-end=="

// ShowGlobalOptions is ShowGlobalOption over many names at the cost of one
// read. An option the server holds no value for is absent from the answer; a
// read that failed is the whole answer's error.
func (tmux TmuxProbe) ShowGlobalOptions(
	ctx context.Context, socket string, names []string,
) (map[string]string, error) {
	if pfmtmux.NothingListens(ctx, tmux.socketPath(socket)) {
		return nil, fmt.Errorf("read tmux options of %s: %w", socket, ErrServerGone)
	}
	commands := make([][]string, 0, 2*len(names))
	for _, name := range names {
		// -q prints nothing for an unset option, and an empty line for an empty one.
		commands = append(
			commands,
			[]string{"show-options", "-gqv", name},
			[]string{"display-message", "-p", optionEnd},
		)
	}
	var printed strings.Builder
	for _, sequence := range pfmtmux.Sequences(commands) {
		command := tmux.probeCommand(ctx, socket, sequence...)
		output, err := command.Output()
		switch {
		case err != nil && command.TimedOut():
			return nil, fmt.Errorf("read tmux options of %s: %w: %w", socket, ErrServerUnresponsive, err)
		case TmuxServerGone(err):
			return nil, fmt.Errorf("read tmux options of %s: %w", socket, ErrServerGone)
		case err != nil:
			return nil, fmt.Errorf("read tmux options of %s: %w", socket, withStderr(err))
		}
		printed.Write(output)
	}
	answers := strings.Split(printed.String(), optionEnd+"\n")
	if len(answers) != len(names)+1 || answers[len(names)] != "" {
		return nil, fmt.Errorf("read tmux options of %s: %d answers to %d names", socket, len(answers)-1, len(names))
	}
	values := make(map[string]string, len(names))
	for index, name := range names {
		if answers[index] != "" {
			values[name] = strings.TrimRight(answers[index], "\n")
		}
	}
	return values, nil
}
