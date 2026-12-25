package statusline

import (
	"cmp"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"slices"
	"time"

	"github.com/rezzminator/professor/pfm/internal/cachedline"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/filelock"
	"github.com/rezzminator/professor/pfm/internal/filestamp"
)

const (
	// pacedGap is the wait from one render's end to the next render's start.
	// Claude Code aborts a render still running when its next tick or input
	// change comes, so a render it starts itself never lands once it is slow.
	pacedGap = 5 * time.Second
	// pacedIdle ends a worker whose chat stopped calling the front: closed,
	// unmounted or gone. The chat's next front starts another.
	pacedIdle = 30 * time.Second
	// pacedMaxAge is how long a chat's files outlive its last front call.
	pacedMaxAge = 24 * time.Hour
)

// PacedPending is what a front prints while its chat's first render runs in
// the worker, so a render still on its way never reads as an empty line.
const PacedPending = "pfm statusline: rendering…\n"

// Paced splits a chat's main statusline into a cheap front, run on every
// Claude Code tick, and one detached worker per chat that renders at most once
// per pacedGap after its last render finished. Its files live under
// {CacheDir} (cachedline.Dir), named by Key (cachedline.Files). A tick that needs
// no more than the cached line is answered by cachedline's init, before Front.
type Paced struct {
	CacheDir string
	// Key names the chat (cachedline.Key); empty renders inline and keeps no file.
	Key string
	// Render is one whole render of a stdin payload.
	Render func(raw []byte) (string, error)
	// Spawn starts the detached worker for a key.
	Spawn func(key string) error
	// Watch names files whose replacement or edit ends the worker (the pfm
	// executable, the machine config): the next front starts one that reads
	// them afresh, so a resident worker never renders with an old binary.
	Watch []string
	Now   func() time.Time
	Sleep func(time.Duration) error
	// Warn takes the diagnostic lines; nil is os.Stderr. Every line also
	// reaches the activity log (loggedWarn).
	Warn io.Writer
}

// Front answers one Claude Code tick: it saves raw as the chat's newest input,
// keeps the chat's worker running and prints its cached line. A chat with no
// cached line yet prints PacedPending: its worker renders at once, and the
// front never renders inline while the pacer works, since Claude Code aborts a
// run slower than its tick. A pacer that cannot serve (no key, a refused
// directory, a failed write or spawn) renders inline, so the line never goes
// blank because the pacer broke; every failure is told on Warn.
func (paced Paced) Front(raw []byte, stdout io.Writer) {
	paced = paced.normalized()
	var line cachedline.Line
	if paced.Key == "" {
		line = paced.render(raw)
	} else {
		var err error
		if line, err = paced.serve(raw); err != nil {
			fmt.Fprintf(paced.Warn, "pfm statusline: paced render (rendering inline): %v\n", err)
			line = paced.render(raw)
		}
	}
	if line.Error != "" {
		fmt.Fprintf(paced.Warn, "pfm statusline: render (fail-open): %s\n", line.Error)
	}
	if _, err := io.WriteString(stdout, line.Output); err != nil {
		fmt.Fprintf(paced.Warn, "pfm statusline: write output (fail-open): %v\n", err)
	}
}

// serve is the front's paced path: it starts the chat's worker before it reads
// anything, then answers the cached line, or PacedPending while the chat has
// none. It never renders: a front Claude Code aborts mid-render would leave no
// worker and no line. An error means the pacer cannot serve this tick.
func (paced Paced) serve(raw []byte) (cachedline.Line, error) {
	dir, err := cachedline.Dir(paced.CacheDir)
	if err != nil {
		return cachedline.Line{}, err
	}
	pruneStaleFiles(dir, paced.Now(), pacedMaxAge, math.MaxInt64, paced.Warn)
	files := cachedline.FilesOf(dir, paced.Key)
	if err := files.WriteInput(raw); err != nil {
		return cachedline.Line{}, err
	}
	if err := paced.ensureWorker(files); err != nil {
		return cachedline.Line{}, err // no worker renders or refreshes the line
	}
	line, found, err := files.ReadLine()
	if err != nil {
		fmt.Fprintf(paced.Warn, "pfm statusline: paced render (the worker writes the next): %v\n", err)
	}
	if !found {
		return cachedline.Line{Output: PacedPending}, nil
	}
	return line, nil
}

// ensureWorker spawns the chat's worker unless one holds its lock. Two fronts
// racing both spawn; the worker that loses the lock exits.
func (paced Paced) ensureWorker(files cachedline.Files) error {
	if runs, err := files.WorkerRuns(); err != nil || runs {
		return err
	}
	if err := paced.Spawn(paced.Key); err != nil {
		return fmt.Errorf("spawn paced worker %s: %w", paced.Key, err)
	}
	return nil
}

// Work is the chat's worker: it holds the chat's lock for its whole life and,
// each turn, waits until pacedGap after the last render finished, then renders
// the newest input and caches the line. It returns nil when another worker
// holds the lock, when the chat's input went quiet for pacedIdle, and when a
// Watch file changed. A failed render keeps the previous output, PacedPending
// where there is none, and records the error, so the front never shows an error
// as an empty line.
func (paced Paced) Work() (returnErr error) {
	paced = paced.normalized()
	if digest, err := hex.DecodeString(paced.Key); err != nil || len(digest) != 16 {
		return fmt.Errorf("paced key %q is not 32 hex digits", paced.Key)
	}
	dir, err := cachedline.Dir(paced.CacheDir)
	if err != nil {
		return err
	}
	files := cachedline.FilesOf(dir, paced.Key)
	lock, held, err := filelock.Take("paced lock", files.Lock)
	if err != nil || !held {
		return err
	}
	defer func() {
		if err := lock.Close(); err != nil {
			returnErr = errors.Join(returnErr, fmt.Errorf("release paced lock %s: %w", files.Lock, err))
		}
	}()
	watched, err := stampFiles(paced.Watch)
	if err != nil {
		return err
	}
	var last time.Time
	for {
		previous, _, err := files.ReadLine()
		if err != nil {
			fmt.Fprintf(paced.Warn, "pfm statusline: paced worker: %v\n", err)
		}
		if finished := time.Unix(0, previous.FinishedAt); finished.After(last) {
			last = finished
		}
		// A finished_at ahead of the clock never parks the worker past one gap.
		if wait := min(last.Add(pacedGap).Sub(paced.Now()), pacedGap); wait > 0 {
			if err := paced.Sleep(wait); err != nil {
				return fmt.Errorf("wait for the next paced render: %w", err)
			}
		}
		now := paced.Now()
		// The lock is the one file no front rewrites: keep it fresh for the pruner.
		if err := os.Chtimes(files.Lock, now, now); err != nil {
			return fmt.Errorf("stamp paced lock %s: %w", files.Lock, err)
		}
		input, err := os.Stat(files.Input)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("stat paced input %s: %w", files.Input, err)
		}
		if now.Sub(input.ModTime()) > pacedIdle {
			return nil
		}
		current, err := stampFiles(paced.Watch)
		if err != nil {
			return err
		}
		if !slices.Equal(current, watched) {
			return nil
		}
		raw, err := os.ReadFile(files.Input)
		if err != nil {
			return fmt.Errorf("read paced input %s: %w", files.Input, err)
		}
		line := paced.render(raw)
		last = time.Unix(0, line.FinishedAt)
		if line.Error != "" {
			line.Output = cmp.Or(previous.Output, PacedPending)
		}
		if err := files.WriteLine(line); err != nil {
			return err
		}
	}
}

func (paced Paced) normalized() Paced {
	if paced.Now == nil {
		paced.Now = clock.Real.Now
	}
	if paced.Sleep == nil {
		paced.Sleep = func(wait time.Duration) error { return clock.Real.Sleep(context.Background(), wait) }
	}
	paced.Warn = loggedWarn(paced.Warn)
	return paced
}

// render runs one render, stamped the moment it returned.
func (paced Paced) render(raw []byte) cachedline.Line {
	output, err := paced.Render(raw)
	line := cachedline.Line{V: cachedline.Version, Output: output, FinishedAt: paced.Now().UnixNano()}
	if err != nil {
		line.Error = err.Error()
	}
	return line
}

func stampFiles(names []string) ([]filestamp.Stamp, error) {
	stamps := make([]filestamp.Stamp, len(names))
	for index, name := range names {
		stamp, err := filestamp.Of(name)
		if err != nil {
			return nil, fmt.Errorf("watched file: %w", err)
		}
		stamps[index] = stamp
	}
	return stamps, nil
}
