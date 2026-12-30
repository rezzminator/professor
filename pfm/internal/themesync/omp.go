package themesync

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/engine"
)

// surfaceOmp is the omp row, under the engine's own name.
var surfaceOmp = engine.MustLookup(engine.OMP).LongName

// ompSnapshot is what Off needs to give one omp home back: the value each
// slot held (one that was unset is absent) and the copy of a professor.json
// the user already had.
type ompSnapshot struct {
	Slots  map[string]string `json:"slots"`
	Backup string            `json:"backup,omitempty"`
}

func ompThemePath(home string) string { return filepath.Join(home, "themes", ompThemeName+".json") }

// ompHomes are the omp homes to theme: every one pfm knows, a home never
// themed only while omp is on PATH to point it at the theme. absent says what
// was looked for when there is none.
func (s *session) ompHomes() (homes []string, absent string, err error) {
	descriptor := engine.MustLookup(engine.OMP)
	known, err := config.OMPHomes(s.env.Home)
	if err != nil {
		return nil, "", fmt.Errorf("themesync: %w", err)
	}
	if len(known) == 0 {
		return nil, "no omp home in use at " + descriptor.DefaultRoots(s.env.Home)[0], nil
	}
	_, lookErr := s.env.Runner.LookPath(descriptor.Binary)
	for _, home := range known {
		if _, themed := s.state.Omp[home]; themed || lookErr == nil {
			homes = append(homes, home)
		}
	}
	if len(homes) == 0 {
		return nil, "omp not on PATH to theme " + strings.Join(known, ", "), nil
	}
	return homes, "", nil
}

// applyOmpHome writes the theme file, then points both slots at it. What the
// home held is kept in the state before the first change.
func (s *session) applyOmpHome(ctx context.Context, home string, content []byte) error {
	values, _, err := ompSlotValues(home)
	if err != nil {
		return err
	}
	path := ompThemePath(home)
	current, err := os.ReadFile(path)
	missing := errors.Is(err, os.ErrNotExist)
	if err != nil && !missing {
		return fmt.Errorf("themesync: read %s: %w", path, err)
	}
	if _, themed := s.state.Omp[home]; !themed {
		snapshot := ompSnapshot{Slots: values}
		if !missing {
			if snapshot.Backup, err = s.backupBeside(path, current); err != nil {
				return err
			}
		}
		if s.state.Omp == nil {
			s.state.Omp = map[string]ompSnapshot{}
		}
		s.state.Omp[home] = snapshot
		if err := s.persist(); err != nil {
			return err
		}
	}
	if missing || !bytes.Equal(current, content) {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return fmt.Errorf("themesync: create %s: %w", filepath.Dir(path), err)
		}
		if err := s.replaceFile(path, content); err != nil {
			return err
		}
	}
	for _, slot := range ompSlots {
		if values[slot] == ompThemeName {
			continue
		}
		if err := s.ompConfig(ctx, home, "set", slot, ompThemeName); err != nil {
			return err
		}
	}
	return nil
}

func (s *session) applyOmp(ctx context.Context) SurfaceResult {
	homes, absent, err := s.ompHomes()
	if err != nil {
		return s.failed(surfaceOmp, "", err)
	}
	if absent != "" {
		return s.absent(surfaceOmp, "", absent)
	}
	path := ompThemePath(homes[0])
	content, err := ompThemeRender(s.theme(), s.state.Appearance, s.state.Generation)
	if err != nil {
		return s.failed(surfaceOmp, path, err)
	}
	for _, home := range homes {
		err = errors.Join(err, s.applyOmpHome(ctx, home, content))
	}
	if err != nil {
		return s.failed(surfaceOmp, path, err)
	}
	return s.result(surfaceOmp, VerdictApplied, path, "")
}

// readOmpHome says how home differs from the render, "" when it does not, and
// the generation its theme file carries.
func (s *session) readOmpHome(home string, want []byte) (drift string, generation int, err error) {
	path := ompThemePath(home)
	content, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "no theme file at " + path, 0, nil
	}
	if err != nil {
		return "", 0, fmt.Errorf("themesync: read %s: %w", path, err)
	}
	generation = ompThemeGeneration(content)
	if !bytes.Equal(content, want) {
		return fmt.Sprintf("theme file at generation %d differs from the render at generation %d",
			generation, s.state.Generation), generation, nil
	}
	values, settings, err := ompSlotValues(home)
	if err != nil {
		return "", generation, err
	}
	for _, slot := range ompSlots {
		if value, set := values[slot]; !set {
			return fmt.Sprintf("%s: %s is unset, want %q", settings, slot, ompThemeName), generation, nil
		} else if value != ompThemeName {
			return fmt.Sprintf("%s: %s = %q, want %q", settings, slot, value, ompThemeName), generation, nil
		}
	}
	return "", generation, nil
}

func (s *session) readOmp(context.Context) SurfaceResult {
	homes, absent, err := s.ompHomes()
	if err != nil {
		return s.failed(surfaceOmp, "", err)
	}
	if absent != "" {
		return s.absent(surfaceOmp, "", absent)
	}
	path := ompThemePath(homes[0])
	want, err := ompThemeRender(s.theme(), s.state.Appearance, s.state.Generation)
	if err != nil {
		return s.failed(surfaceOmp, path, err)
	}
	var drifts []string
	reported := s.state.Generation
	for _, home := range homes {
		drift, generation, readErr := s.readOmpHome(home, want)
		err = errors.Join(err, readErr)
		if drift != "" {
			drifts, reported = append(drifts, drift), generation
		}
	}
	switch {
	case err != nil:
		return s.failed(surfaceOmp, path, err)
	case len(drifts) > 0:
		return s.in(surfaceOmp, VerdictDrift, path, strings.Join(drifts, "; "), reported)
	}
	return s.in(surfaceOmp, VerdictInSync, path, "", reported)
}
