package fleetdb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/lazyregexp"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/sqlitedb"
)

// SeatRun is the private launch recipe read by seat-host, not inherited shell state.
// With EnvDelta, Env and Unset are pfm's part of the engine's environment, which
// the seat host applies over its own (Environ); without it, a recipe an older pfm
// wrote, Env is the engine's whole environment.
type SeatRun struct {
	CostLedger bool     `json:"cost_ledger"`
	Binary     string   `json:"binary"`
	Args       []string `json:"args"`
	Env        []string `json:"env"`
	Unset      []string `json:"unset,omitempty"`
	EnvDelta   bool     `json:"env_delta,omitempty"`
	CWD        string   `json:"cwd"`
}

// WithEnvDelta is run with env and unset as its environment in the delta form,
// the one form every recipe pfm writes takes (claudelaunch.Launch.Recipe).
func (run SeatRun) WithEnvDelta(env, unset []string) SeatRun {
	run.Env, run.Unset, run.EnvDelta = env, unset, true
	return run
}

// Environ is the engine's environment over host, the seat host's own: host
// without Unset and every name Env assigns, then Env (paths.ApplyEnv); a recipe
// with no EnvDelta is its stored Env, host unread.
func (run SeatRun) Environ(host []string) []string {
	if !run.EnvDelta {
		return run.Env
	}
	return paths.ApplyEnv(host, run.Unset, run.Env)
}

var seatIDPattern = lazyregexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

func (s *Store) seatRunPath(id string) (string, error) {
	if !seatIDPattern.MatchString(id) {
		return "", fmt.Errorf("seat run: invalid seat id %q", id)
	}
	if sqlitedb.InMemory(s.path) {
		return "", fmt.Errorf("seat run %q: the in-memory shared state has no directory for its recipe", id)
	}
	return filepath.Join(filepath.Dir(s.path), "seats", id+".json"), nil
}

// WriteSeatRun atomically stores a launch recipe with private permissions.
func (s *Store) WriteSeatRun(id string, run SeatRun) error {
	path, err := s.seatRunPath(id)
	if err != nil {
		return err
	}
	if run.Binary == "" {
		return fmt.Errorf("write seat run %q: empty binary", id)
	}
	body, err := json.Marshal(run)
	if err != nil {
		return fmt.Errorf("encode seat run %q: %w", id, err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create seat run directory: %w", err)
	}
	if err := atomicfile.Write(path, body, 0o600); err != nil {
		return fmt.Errorf("write seat run %q: %w", id, err)
	}
	return nil
}

// ReadSeatRun returns a launch recipe; missing and malformed recipes are errors.
func (s *Store) ReadSeatRun(id string) (SeatRun, error) {
	path, err := s.seatRunPath(id)
	if err != nil {
		return SeatRun{}, err
	}
	body, err := readSeatRecipe(path)
	if err != nil {
		return SeatRun{}, fmt.Errorf("read seat run %q: %w", id, err)
	}
	var run SeatRun
	if err := json.Unmarshal(body, &run); err != nil {
		return run, fmt.Errorf("decode seat run %q: %w", id, err)
	}
	if run.Binary == "" {
		return run, fmt.Errorf("seat run %q: empty binary", id)
	}
	return run, nil
}

// DeleteSeatRun removes an ended seat's private launch recipe.
func (s *Store) DeleteSeatRun(id string) error {
	path, err := s.seatRunPath(id)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("delete seat run %q: %w", id, err)
	}
	return nil
}

// DeleteSeat removes a seat's address, the branch lineage keyed by its id
// (a Herdr fork's, RecordBranchSeat) and its private run file, in that order: a
// process that dies or errs between them leaves a recipe with no row, which a
// later delete sweeps (sweepSeatRuns), never a row with no recipe.
func (s *Store) DeleteSeat(ctx context.Context, id string) error {
	if s.db == nil {
		return fmt.Errorf("delete seat %q: %w", id, s.degraded)
	}
	if _, err := s.exec(ctx, "DELETE FROM seat WHERE seat_id=?", id); err != nil {
		return fmt.Errorf("delete seat %q: %w", id, err)
	}
	var lineage error
	if _, err := s.exec(ctx, "DELETE FROM meta WHERE key=?", branchSeatPrefix+id); err != nil {
		lineage = fmt.Errorf("delete seat %q: its branch lineage stays: %w", id, err)
	}
	// An in-memory state has no recipe directory, and an id unsafe as a file name never had a recipe.
	if sqlitedb.InMemory(s.path) || !seatIDPattern.MatchString(id) {
		return lineage
	}
	return errors.Join(lineage, s.DeleteSeatRun(id), s.sweepSeatRuns(ctx))
}

// seatRunOrphanGrace is how old a recipe with no row must be to be swept: a
// reservation writes its recipe just before its row (spawn.ReserveHerdrSeat).
const seatRunOrphanGrace = 10 * time.Minute

// sweepSeatRuns removes the recipes a delete or a reservation that died halfway
// left with no row.
func (s *Store) sweepSeatRuns(ctx context.Context) error {
	entries, err := os.ReadDir(filepath.Join(filepath.Dir(s.path), "seats"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("sweep seat runs: %w", err)
	}
	for _, entry := range entries {
		id, recipe := strings.CutSuffix(entry.Name(), ".json")
		if !recipe || !seatIDPattern.MatchString(id) {
			continue
		}
		info, err := entry.Info()
		if errors.Is(err, os.ErrNotExist) {
			continue // Removed since the directory was read.
		}
		if err != nil {
			return fmt.Errorf("sweep seat run %q: %w", id, err)
		}
		if clock.Real.Now().Sub(info.ModTime()) < seatRunOrphanGrace {
			continue
		}
		_, found, err := s.Seat(ctx, id)
		if err != nil {
			return fmt.Errorf("sweep seat run %q: %w", id, err)
		}
		if found {
			continue
		}
		if err := s.DeleteSeatRun(id); err != nil {
			return fmt.Errorf("sweep orphaned recipe: %w", err)
		}
	}
	return nil
}

func readSeatRecipe(path string) (body []byte, returnErr error) {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("open regular seat recipe: %w", err)
	}
	defer func() { returnErr = errors.Join(returnErr, file.Close()) }()
	info, err := file.Stat()
	if err != nil {
		return nil, fmt.Errorf("stat seat recipe: %w", err)
	}
	const maxRecipeBytes = 1 << 20
	if !info.Mode().IsRegular() || info.Size() > maxRecipeBytes {
		return nil, fmt.Errorf("seat recipe is not a regular file within %d bytes", maxRecipeBytes)
	}
	body, err = io.ReadAll(io.LimitReader(file, maxRecipeBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read bounded seat recipe: %w", err)
	}
	if len(body) > maxRecipeBytes {
		return nil, fmt.Errorf("seat recipe exceeds %d bytes", maxRecipeBytes)
	}
	return body, nil
}
