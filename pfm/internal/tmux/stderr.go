package tmux

import (
	"fmt"
	"strings"
)

// stderrTailLimit bounds what Run keeps of a client's stderr: tmux's reason
// is its last line, so a longer stream costs only its oldest bytes.
const stderrTailLimit = 4 << 10

// stderrTail is the last stderrTailLimit bytes a client wrote to stderr.
type stderrTail struct{ data []byte }

func (tail *stderrTail) Write(value []byte) (int, error) {
	tail.data = append(tail.data, value...)
	if over := len(tail.data) - stderrTailLimit; over > 0 {
		tail.data = append(tail.data[:0], tail.data[over:]...)
	}
	return len(value), nil
}

// captureStderr points a caller-less Stderr at a tail Run joins into its
// error; nil, and the caller's writer untouched, when the caller set one.
func (command *Cmd) captureStderr() *stderrTail {
	if command.Stderr != nil {
		return nil
	}
	tail := &stderrTail{}
	command.Stderr = tail
	return tail
}

// join is err naming tmux's own reason ("exit status 1: can't find pane: %3"),
// still wrapping err for errors.As; nil, or err alone when stderr was blank.
func (tail *stderrTail) join(err error) error {
	if tail == nil || err == nil {
		return err
	}
	reason := strings.TrimSpace(string(tail.data))
	if reason == "" {
		return err
	}
	return fmt.Errorf("%w: %s", err, reason)
}
