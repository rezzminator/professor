package themesync

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// tmuxRestoreSocket puts each style's prior back (or, on a server the theme
// reached, unsets it when none was captured), does the same for each chip
// option (an unset prior, or none on a server carrying the chip marker, unsets
// it; no prior on any other server leaves the user's value alone) and removes
// every @pfm-* theme option from one server. A server the theme never reached — one born after an
// earlier off — keeps its own styles.
func (s *session) tmuxRestoreSocket(ctx context.Context, socket string) error {
	if _, err := s.servers.Show(ctx, socket, tmuxLivenessProbe); err != nil {
		return fmt.Errorf("tmux %s: %w", socket, err)
	}
	mark, markErr := s.servers.Show(ctx, socket, tmuxGenerationKey)
	if markErr != nil && !errors.Is(markErr, ErrTmuxOptionUnset) {
		return fmt.Errorf("tmux %s: read %s: %w", socket, tmuxGenerationKey, markErr)
	}
	themed := markErr == nil && mark != ""
	chipMark, chipMarkErr := s.servers.Show(ctx, socket, tmuxChipsKey)
	if chipMarkErr != nil && !errors.Is(chipMarkErr, ErrTmuxOptionUnset) {
		return fmt.Errorf("tmux %s: read %s: %w", socket, tmuxChipsKey, chipMarkErr)
	}
	chipped := chipMarkErr == nil && chipMark != ""
	var commands [][]string
	for _, name := range tmuxStyleNames {
		raw, err := s.servers.Show(ctx, socket, tmuxPriorName(name))
		if err != nil && !errors.Is(err, ErrTmuxOptionUnset) {
			return fmt.Errorf("tmux %s: read %s: %w", socket, tmuxPriorName(name), err)
		}
		if value, ok := tmuxPriorParse(raw); err == nil && ok {
			commands = append(commands, []string{tmuxSetOption, tmuxGlobal, name, value})
		} else if themed {
			commands = append(commands, []string{tmuxSetOption, tmuxUnset, name})
		}
	}
	for _, name := range tmuxChipNames {
		raw, err := s.servers.Show(ctx, socket, tmuxPriorName(name))
		if err != nil && !errors.Is(err, ErrTmuxOptionUnset) {
			return fmt.Errorf("tmux %s: read %s: %w", socket, tmuxPriorName(name), err)
		}
		if value, ok := tmuxPriorParse(raw); err == nil && ok {
			commands = append(commands, []string{tmuxSetOption, tmuxGlobal, name, value})
		} else if (err == nil && tmuxPriorIsUnset(raw)) || chipped {
			commands = append(commands, []string{tmuxSetOption, tmuxUnset, name})
		}
	}
	for _, option := range tmuxOptions(s.theme(), s.state.Appearance, s.state.Generation) {
		if strings.HasPrefix(option.Name, "@") && !isTmuxChip(option.Name) {
			commands = append(commands, []string{tmuxSetOption, tmuxUnset, option.Name})
		}
	}
	commands = append(commands, []string{tmuxSetOption, tmuxUnset, tmuxStateName})
	// Apply is sequential, not atomic. Keep every prior until all values are
	// restored and both ownership markers are gone. A failed prefix can then
	// replay restoration; a failed cleanup cannot mistake restored values for
	// theme-owned values whose missing prior means they should be unset.
	if err := s.servers.Apply(ctx, socket, commands); err != nil {
		return fmt.Errorf("tmux %s: restore: %w", socket, err)
	}
	var cleanup [][]string
	for _, name := range append(slices.Clone(tmuxStyleNames), tmuxChipNames...) {
		cleanup = append(cleanup, []string{tmuxSetOption, tmuxUnset, tmuxPriorName(name)})
	}
	if err := s.servers.Apply(ctx, socket, cleanup); err != nil {
		return fmt.Errorf("tmux %s: clean restored priors: %w", socket, err)
	}
	return nil
}

func (s *session) restoreTmux(ctx context.Context) SurfaceResult {
	sockets, err := s.tmuxSockets(ctx)
	if err != nil {
		return s.failed(surfaceTmux, "", err)
	}
	if len(sockets) == 0 {
		return s.absent(surfaceTmux, "", noTmuxServers)
	}
	live, failures := s.tmuxEach(ctx, sockets, func(socket string) error {
		return s.tmuxRestoreSocket(ctx, socket)
	})
	if len(failures) > 0 {
		return s.failed(surfaceTmux, "", errors.New(strings.Join(failures, "; ")))
	}
	if live == 0 {
		return s.absent(surfaceTmux, "", noTmuxServers)
	}
	return s.result(surfaceTmux, VerdictRestored, "", tmuxServerCount(live))
}
