package spawn

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
)

// tracer prints the choreography's own view of the screen.
type tracer struct {
	writer io.Writer
	start  time.Time
}

// Trace is the launcher's choreography trace value.
type Trace = tracer

func (trace tracer) step(format string, arguments ...any) {
	if trace.writer == nil {
		return
	}
	fmt.Fprintf(
		trace.writer,
		"spawn %6dms  %s\n",
		time.Since(trace.start).Milliseconds(),
		fmt.Sprintf(format, arguments...),
	)
}

// screen renders a capture as one greppable line: blank lines dropped, the
// last few rows kept, truncated. Enough to tell a composer from a modal.
func screen(capture string) string {
	lines := make([]string, 0, 8)
	for _, line := range strings.Split(capture, "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			lines = append(lines, trimmed)
		}
	}
	if len(lines) > 3 {
		lines = lines[len(lines)-3:]
	}
	joined := strings.Join(lines, " ⏎ ")
	if len(joined) > 160 {
		joined = joined[:160] + "…"
	}
	return joined
}

// Timings bound every wait. Tests set them to microseconds; the CLI leaves
// them zero and takes Defaults.
type Timings struct {
	Poll  time.Duration
	Boot  time.Duration
	Step  time.Duration
	Typed time.Duration
	// Clock runs every wait and its deadline; nil is clock.Real, read at the
	// call.
	Clock clock.Clock
}

// clock is the Clock the waits run on: Timings.Clock, else clock.Real as it
// reads now.
func (timings Timings) clock() clock.Clock {
	if timings.Clock != nil {
		return timings.Clock
	}
	return clock.Real
}

// sleep is one wait of duration on the timings' clock; it ends early only when
// ctx does.
func (timings Timings) sleep(ctx context.Context, duration time.Duration) error {
	return timings.clock().Sleep(ctx, duration)
}

// Defaults are the live timings. Boot is generous because a cold Codex or
// Claude TUI on a loaded box takes several seconds before it draws anything,
// and a spawn that gives up early would report a healthy chat as dead.
func Defaults() Timings {
	return Timings{
		Poll:  250 * time.Millisecond,
		Boot:  30 * time.Second,
		Step:  15 * time.Second,
		Typed: 250 * time.Millisecond,
	}
}
