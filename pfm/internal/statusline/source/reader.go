package source

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/deps"
)

// askWait bounds one ask: the daemon answers from memory, so only a dead or
// stuck one takes this long.
const askWait = time.Second

// Reader asks the daemon for a render. One Reader lives as long as its
// process, so an outage is told once, not on every render.
type Reader struct {
	Socket string
	// Start brings up a daemon where no service does (Starter.Start).
	Start func() error
	Warn  io.Writer

	mu      sync.Mutex
	down    bool
	failed  bool  // a failed Start of this outage was told
	stuck   error // the last ask's timeout, at stuckAt
	stuckAt time.Time
}

// Ask returns what the daemon holds for a source's key, leasing it. An error
// is the daemon not answering, never the source failing: that is
// Answer.Error. A daemon that took a whole askWait is not asked again for
// another, so a render of many sources waits on a stuck one once.
func (reader *Reader) Ask(source, key string) (Answer, error) {
	reader.mu.Lock()
	stuck := reader.stuck
	if clock.Wall().Sub(reader.stuckAt) >= askWait {
		stuck = nil
	}
	reader.mu.Unlock()
	if stuck != nil {
		return Answer{}, stuck
	}
	answer, err := reader.exchange(Request{Source: source, Key: key})
	reader.mu.Lock()
	defer reader.mu.Unlock()
	if err == nil {
		reader.down, reader.failed, reader.stuck = false, false, nil
		return answer, nil
	}
	if errors.Is(err, os.ErrDeadlineExceeded) {
		reader.stuck, reader.stuckAt = err, clock.Wall()
	}
	if !reader.down {
		reader.down = true
		fmt.Fprintf(reader.Warn, "statusline: source daemon down: %v\n", err)
	}
	if startErr := reader.Start(); startErr != nil && !reader.failed {
		reader.failed = true
		fmt.Fprintf(reader.Warn, "statusline: start source daemon: %v\n", startErr)
	}
	return Answer{}, err
}

func (reader *Reader) exchange(request Request) (answer Answer, err error) {
	connection, err := deps.DialUnix(context.Background(), reader.Socket, askWait)
	if err != nil {
		return Answer{}, err // names the socket itself
	}
	defer connection.Close() //nolint:errcheck // the answer is read; nothing is left to lose
	if err := connection.SetDeadline(clock.Wall().Add(clock.Bound(askWait))); err != nil {
		return Answer{}, fmt.Errorf("bound the ask: %w", err)
	}
	if err := json.NewEncoder(connection).Encode(request); err != nil {
		return Answer{}, fmt.Errorf("send the request: %w", err)
	}
	if err := json.NewDecoder(connection).Decode(&answer); err != nil {
		return Answer{}, fmt.Errorf("read the answer: %w", err)
	}
	return answer, nil
}
