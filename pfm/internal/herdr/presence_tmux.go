package herdr

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// tmuxRead is what a seat's tmux server answered: its registered clients, those that could not be read
// (unplaced), and its live ones.
type tmuxRead struct {
	target   string // the session or pane asked about
	stored   Stored
	unplaced []error
	live     map[string]bool
	err      error
}

func (probe Probe) readTmux(ctx context.Context, seat Seat) (read tmuxRead) {
	if seat.Err != nil {
		read.err = seat.Err
		return read
	}
	if seat.SocketPath == "" {
		return read
	}
	target := seat.Session
	if target == "" {
		target = seat.Pane
	}
	if target == "" {
		read.err = fmt.Errorf(
			"tmux server %s: the row names no session or pane to read %s from",
			seat.SocketPath,
			StoredOption,
		)
		return read
	}
	read.target = target
	if probe.Tmux == nil {
		read.err = fmt.Errorf("no tmux runner to read %s of %s", StoredOption, target)
		return read
	}
	output, err := probe.Tmux(ctx, seat.SocketPath, "show-options", "-qv", "-t", target, StoredOption)
	if err != nil {
		read.err = fmt.Errorf("read %s of %s: %w", StoredOption, target, err)
		return read
	}
	// Registered clients that cannot be read are unplaced, never absent: the
	// live tmux clients are still resolved, and the seat names what it lost.
	if raw := strings.TrimSpace(output); raw != "" {
		if err := json.Unmarshal([]byte(raw), &read.stored); err != nil {
			read.stored = Stored{}
			read.unplaced = append(
				read.unplaced,
				fmt.Errorf("decode %s of %s (%q): %w", StoredOption, target, raw, err),
			)
		}
	}
	read.live, read.err = probe.liveClients(ctx, seat, target)
	return read
}

// liveClients is the pids of the tmux clients attached to target now.
func (probe Probe) liveClients(ctx context.Context, seat Seat, target string) (map[string]bool, error) {
	output, err := probe.Tmux(ctx, seat.SocketPath, "list-clients", "-t", target, "-F", "#{client_pid}")
	if err != nil {
		return nil, fmt.Errorf("list tmux clients of %s: %w", target, err)
	}
	live := map[string]bool{}
	for _, word := range strings.Fields(output) {
		if _, err := strconv.Atoi(word); err != nil {
			return nil, fmt.Errorf("list tmux clients of %s: client pid %q is not a number: %w", target, word, err)
		}
		live[word] = true
	}
	return live, nil
}
