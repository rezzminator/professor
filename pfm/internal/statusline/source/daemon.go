package source

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
)

const (
	// leaseFor is how long one request keeps its key refreshed: the paced
	// worker's own idle exit, so a key outlives no chat that shows it.
	leaseFor = 30 * time.Second
	// forgetAfter is how long a key's value outlives its lease.
	forgetAfter = 10 * time.Minute
	// fetchCap is how many fetches run at once, over every source and key.
	fetchCap = 4
	// commandCap is how many of them are configured commands: slow ones never
	// keep a built-in source waiting.
	commandCap = 2
	// A failing key is fetched again after backoffFirst, doubling to backoffMost.
	backoffFirst = 30 * time.Second
	backoffMost  = 5 * time.Minute
)

// Daemon holds every asked key's value in memory. Answer never waits on a
// fetch; Tick, once a second, refetches the leased keys that are due.
type Daemon struct {
	sources map[string]Source
	clock   clock.Clock
	log     io.Writer
	ctx     context.Context
	cancel  context.CancelFunc
	slots   chan struct{}
	// commandSlots is taken before a slot, by a configured command alone.
	commandSlots chan struct{}
	fetches      sync.WaitGroup

	mu      sync.Mutex
	closed  bool
	entries map[Request]*entry
	unknown map[string]bool // the unknown sources told
}

type entry struct {
	answer     Answer
	leaseUntil time.Time
	dueAt      time.Time // answer.RetryAt, on the clock no wall step moves
	inFlight   bool
	logged     string // the last error text told
}

// NewDaemon is a daemon over sources; log takes one line per new error text.
func NewDaemon(sources []Source, clk clock.Clock, log io.Writer) *Daemon {
	ctx, cancel := context.WithCancel(context.Background())
	daemon := &Daemon{
		sources: make(map[string]Source, len(sources)), clock: clk, log: log, ctx: ctx, cancel: cancel,
		slots: make(chan struct{}, fetchCap), commandSlots: make(chan struct{}, commandCap),
		entries: map[Request]*entry{}, unknown: map[string]bool{},
	}
	for _, source := range sources {
		daemon.sources[source.Name] = source
	}
	return daemon
}

// Answer leases the request's key, starts a fetch when one is due and none is
// in flight, and returns what is held now.
func (daemon *Daemon) Answer(request Request) Answer {
	answer := Answer{Source: request.Source, Key: request.Key}
	source, known := daemon.sources[request.Source]
	switch {
	case !known:
		answer.Error = fmt.Sprintf("unknown source %q", request.Source)
		daemon.tellUnknown(request.Source)
		return answer
	case request.Key == "":
		answer.Error = request.Source + ": empty key"
		return answer
	}
	daemon.mu.Lock()
	defer daemon.mu.Unlock()
	held := daemon.entries[request]
	if held == nil {
		held = &entry{answer: answer}
		daemon.entries[request] = held
	}
	now := daemon.clock.Now()
	held.leaseUntil = now.Add(leaseFor)
	daemon.refreshLocked(source, held, now)
	return held.answer
}

// tellUnknown logs a source this daemon has not, once: a chat on another
// config file than the daemon's names one.
func (daemon *Daemon) tellUnknown(name string) {
	daemon.mu.Lock()
	defer daemon.mu.Unlock()
	if !daemon.unknown[name] {
		daemon.unknown[name] = true
		fmt.Fprintf(daemon.log, "pfm internal %s: unknown source %q: the daemon's config names none\n", Verb, name)
	}
}

// Tick refetches every leased key that is due and forgets the ones whose
// lease ended forgetAfter ago.
func (daemon *Daemon) Tick() {
	daemon.mu.Lock()
	defer daemon.mu.Unlock()
	now := daemon.clock.Now()
	for request, held := range daemon.entries {
		if now.Before(held.leaseUntil) {
			daemon.refreshLocked(daemon.sources[request.Source], held, now)
		} else if !held.inFlight && !now.Before(held.leaseUntil.Add(forgetAfter)) {
			delete(daemon.entries, request)
		}
	}
}

// Idle reports that no key is held: none was asked for in leaseFor+forgetAfter.
func (daemon *Daemon) Idle() bool {
	daemon.mu.Lock()
	defer daemon.mu.Unlock()
	return len(daemon.entries) == 0
}

// Close ends every fetch and waits for them.
func (daemon *Daemon) Close() {
	daemon.mu.Lock()
	daemon.closed = true
	daemon.mu.Unlock()
	daemon.cancel()
	daemon.fetches.Wait()
}

func (daemon *Daemon) refreshLocked(source Source, held *entry, now time.Time) {
	if daemon.closed || held.inFlight || now.Before(held.dueAt) {
		return
	}
	held.inFlight = true
	daemon.fetches.Go(func() { daemon.fetch(source, held) })
}

// takeSlot waits for one of slots; false when the daemon closed first.
func (daemon *Daemon) takeSlot(slots chan struct{}) bool {
	select {
	case slots <- struct{}{}:
		return true
	case <-daemon.ctx.Done():
		return false
	}
}

// fetch runs the entry's one fetch in a free slot and records its end.
func (daemon *Daemon) fetch(source Source, held *entry) {
	if source.Command {
		if !daemon.takeSlot(daemon.commandSlots) {
			return
		}
		defer func() { <-daemon.commandSlots }()
	}
	if !daemon.takeSlot(daemon.slots) {
		return
	}
	defer func() { <-daemon.slots }()
	started := daemon.clock.Now()
	ctx, cancel := clock.WithTimeout(daemon.ctx, daemon.clock, source.Timeout)
	defer cancel()
	var body json.RawMessage
	value, err := source.Fetch(ctx, held.answer.Key)
	if err == nil {
		body, err = json.Marshal(value)
	}
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		err = fmt.Errorf("timed out after %s", source.Timeout)
	}
	if daemon.ctx.Err() != nil {
		return
	}

	daemon.mu.Lock()
	defer daemon.mu.Unlock()
	held.inFlight = false
	now := daemon.clock.Now() // the wire times are UTC, which drops the monotonic reading
	held.answer.FetchedAt = now.UTC()
	held.answer.TookMs = now.Sub(started).Milliseconds()
	if err == nil {
		held.answer.Value, held.answer.Error, held.answer.Fails = body, "", 0
		held.answer.GoodAt, held.dueAt = now.UTC(), now.Add(source.TTL)
		held.answer.RetryAt = held.dueAt.UTC()
		return
	}
	held.answer.Error = source.Name + ": " + err.Error()
	held.answer.Fails++
	held.dueAt = now.Add(retryDelay(held.answer.Fails))
	held.answer.RetryAt = held.dueAt.UTC()
	if held.logged != held.answer.Error {
		held.logged = held.answer.Error
		fmt.Fprintf(daemon.log, "pfm internal %s: %s (key %s)\n", Verb, held.answer.Error, held.answer.Key)
	}
}

// retryDelay is the wait after the fails-th failure in a row.
func retryDelay(fails int) time.Duration {
	delay := backoffFirst
	for ; fails > 1 && delay < backoffMost; fails-- {
		delay *= 2
	}
	return min(delay, backoffMost)
}
