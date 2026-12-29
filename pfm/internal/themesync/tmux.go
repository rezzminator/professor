package themesync

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// tmuxOption is one global tmux option and the value the theme gives it.
type tmuxOption struct{ Name, Value string }

const (
	tmuxPriorPrefix   = "@pfm-theme-prior-"
	tmuxLivenessProbe = "status-style"
	tmuxPriorSentinel = "v:"
	// tmuxPriorUnset is the prior of a chip option the user never set: restoring it unsets the option.
	tmuxPriorUnset = "u:"
)

// The four user options the follower keeps for itself, not for the theme: the theme's name, the generation and
// chip markers, and the state-colour format the style options read. A pin never names one.
const (
	tmuxThemeKey       = "@pfm-theme"
	tmuxGenerationKey  = "@pfm-theme-generation"
	tmuxChipsKey       = "@pfm-theme-chips"
	tmuxStateColourKey = "@pfm-state-colour"
)

// tmuxStyleNames are the built-in options the theme styles; each one's prior
// value is kept on the same server before the first set.
var tmuxStyleNames = []string{
	"status-style", "window-status-style", "window-status-current-style", "pane-border-style",
	"pane-active-border-style", "message-style", "message-command-style", "mode-style",
}

// tmuxChipNames are the user options the user's status formats read at draw
// time (the host chip and its palette); the theme paints them like styles and
// keeps each one's prior the same way, except that an option the user never
// set has an unset prior.
var tmuxChipNames = []string{
	"@host_accent", "@p_g0", "@p_g3", "@p_fg", "@p_fg1", "@p_fg2", "@p_red", "@p_amber",
}

func isTmuxChip(name string) bool { return slices.Contains(tmuxChipNames, name) }

// tmuxPriorName is the user option that keeps an option's value from before the theme.
func tmuxPriorName(option string) string { return tmuxPriorPrefix + option }

// tmuxPriorValue stores a prior with a sentinel so an empty prior still reads as captured.
func tmuxPriorValue(value string) string { return tmuxPriorSentinel + value }

// tmuxPriorParse is the captured prior, or false when none was captured.
func tmuxPriorParse(raw string) (string, bool) {
	value, ok := strings.CutPrefix(raw, tmuxPriorSentinel)
	return value, ok
}

// tmuxPriorIsUnset reports a prior captured while the option was unset.
func tmuxPriorIsUnset(raw string) bool { return raw == tmuxPriorUnset }

// tmuxStateFormat is a tmux conditional format that picks the state colour
// from the @pfm-state option the agent-state hook sets on its own server.
func tmuxStateFormat(state StateColors) string {
	return "#{?#{==:#{@pfm-state},blocked}," + state.Blocked +
		",#{?#{==:#{@pfm-state},working}," + state.Working +
		",#{?#{==:#{@pfm-state},done}," + state.Done + "," + state.Idle + "}}}"
}

// tmuxOptions renders the 8 styles, the 8 chip options, then the 14 @pfm-*
// user options (30 in all) for one appearance at one generation, the theme's
// tmux pins laid over what derive filled: a pin replaces the value of the
// option it names, and nothing derived from that value follows it.
func tmuxOptions(applied Applied, appearance Appearance, generation int) []tmuxOption {
	variant := applied.variant(appearance)
	format := tmuxStateFormat(variant.State)
	options := []tmuxOption{
		{"status-style", "bg=" + variant.Surface + ",fg=" + variant.Foreground},
		{"window-status-style", "fg=" + variant.Muted},
		{"window-status-current-style", "fg=" + format + ",bold"},
		{"pane-border-style", "fg=" + variant.Muted},
		{"pane-active-border-style", "fg=" + format},
		{"message-style", "bg=" + variant.Overlay + ",fg=" + variant.Foreground},
		{"message-command-style", "bg=" + variant.Surface + ",fg=" + variant.Accent},
		{"mode-style", "bg=" + variant.SelectionBackground + ",fg=" + variant.SelectionForeground},
		{"@host_accent", variant.Accent},
		{"@p_g0", variant.Surface},
		{"@p_g3", variant.Background},
		{"@p_fg", variant.Foreground},
		{"@p_fg1", variant.Muted},
		{"@p_fg2", variant.Muted},
		{"@p_red", variant.ANSI[1]},
		{"@p_amber", variant.ANSI[3]},
		{tmuxThemeKey, applied.Value},
		{tmuxGenerationKey, strconv.Itoa(generation)},
		{tmuxChipsKey, "1"},
		{"@pfm-c-bg", variant.Background},
		{"@pfm-c-fg", variant.Foreground},
		{"@pfm-c-surface", variant.Surface},
		{"@pfm-c-overlay", variant.Overlay},
		{"@pfm-c-muted", variant.Muted},
		{"@pfm-c-accent", variant.Accent},
		{"@pfm-state-blocked", variant.State.Blocked},
		{"@pfm-state-working", variant.State.Working},
		{"@pfm-state-done", variant.State.Done},
		{"@pfm-state-idle", variant.State.Idle},
		{tmuxStateColourKey, format},
	}
	pins := tmuxPins(applied.Pins)
	for index, option := range options {
		if pin, pinned := pins[option.Name]; pinned {
			options[index].Value = pin
		}
	}
	return options
}

// tmuxApplySocket themes one chat server: liveness first (a dead socket is an
// error naming it), each style's prior captured once — on a server not yet
// themed, so a failed read of a captured prior never overwrites it with a
// themed value — each chip option's prior captured once, on a server not yet
// carrying the chip marker (an unset chip is captured as unset, so a server
// themed before the chips existed still gets them), then every option set in
// one apply.
func (s *session) tmuxApplySocket(ctx context.Context, socket string) error {
	marks, err := s.servers.ShowAll(ctx, socket, []string{tmuxLivenessProbe, tmuxGenerationKey, tmuxChipsKey})
	if err != nil {
		return fmt.Errorf("tmux %s: %w", socket, err)
	}
	if _, answered := marks[tmuxLivenessProbe]; !answered {
		return fmt.Errorf("tmux %s: read %s: %w", socket, tmuxLivenessProbe, ErrTmuxOptionUnset)
	}
	options := tmuxOptions(s.theme(), s.state.Appearance, s.state.Generation)
	var captured, names []string
	for _, option := range options {
		chip := isTmuxChip(option.Name)
		if chip && marks[tmuxChipsKey] == "" ||
			!chip && marks[tmuxGenerationKey] == "" && !strings.HasPrefix(option.Name, "@") {
			captured = append(captured, option.Name)
			names = append(names, option.Name, tmuxPriorName(option.Name))
		}
	}
	var held map[string]string
	if len(names) > 0 {
		if held, err = s.servers.ShowAll(ctx, socket, names); err != nil {
			return fmt.Errorf("tmux %s: %w", socket, err)
		}
	}
	var commands [][]string
	for _, name := range captured {
		if held[tmuxPriorName(name)] != "" {
			continue
		}
		current, set := held[name]
		prior := tmuxPriorValue(current)
		if !set {
			if !isTmuxChip(name) {
				return fmt.Errorf("tmux %s: read %s: %w", socket, name, ErrTmuxOptionUnset)
			}
			prior = tmuxPriorUnset
		}
		commands = append(commands, []string{tmuxSetOption, tmuxGlobal, tmuxPriorName(name), prior})
	}
	for _, option := range options {
		commands = append(commands, []string{tmuxSetOption, tmuxGlobal, option.Name, option.Value})
	}
	if err := s.servers.Apply(ctx, socket, commands); err != nil {
		return fmt.Errorf("tmux %s: apply: %w", socket, err)
	}
	return nil
}

const (
	tmuxSetOption = "set-option"
	tmuxGlobal    = "-g"
	tmuxUnset     = "-gu"
)

func (s *session) tmuxSockets(ctx context.Context) ([]string, error) {
	if s.servers == nil {
		return nil, nil
	}
	sockets, err := s.servers.Sockets(ctx)
	if err != nil {
		return nil, fmt.Errorf("themesync: list tmux servers: %w", err)
	}
	sort.Strings(sockets)
	return sockets, nil
}

// tmuxEach runs do on every listed server and returns how many stayed live, with the failures. A server that is no
// longer listed once do failed ended during the run: it has nothing left to theme, read or restore, so it is
// neither a failure nor counted. A listing that fails proves no end, so do's error stands.
func (s *session) tmuxEach(ctx context.Context, sockets []string, do func(string) error) (live int, failures []string) {
	live = len(sockets)
	for _, socket := range sockets {
		err := do(socket)
		if err == nil {
			continue
		}
		if now, listErr := s.tmuxSockets(ctx); listErr == nil && !slices.Contains(now, socket) {
			live--
			continue
		}
		failures = append(failures, err.Error())
	}
	return live, failures
}

// noTmuxServers is the tmux row of a run that found no server, or saw every listed one end.
const noTmuxServers = "no live pfm chat servers"

func tmuxServerCount(count int) string {
	if count == 1 {
		return "1 server"
	}
	return fmt.Sprintf("%d servers", count)
}

func (s *session) applyTmux(ctx context.Context) SurfaceResult {
	sockets, err := s.tmuxSockets(ctx)
	if err != nil {
		return s.failed(surfaceTmux, "", err)
	}
	if len(sockets) == 0 {
		return s.absent(surfaceTmux, "", noTmuxServers)
	}
	s.tmuxListed = sockets
	live, failures := s.tmuxEach(ctx, sockets, func(socket string) error {
		return s.tmuxApplySocket(ctx, socket)
	})
	s.serverCount = live
	if len(failures) > 0 {
		return s.failed(surfaceTmux, "", fmt.Errorf("%d of %s failed: %s",
			len(failures), tmuxServerCount(live), strings.Join(failures, "; ")))
	}
	if live == 0 {
		return s.absent(surfaceTmux, "", noTmuxServers)
	}
	return s.result(surfaceTmux, VerdictApplied, "", "")
}

// readTmux reads every option back from every server. A server that started after this run's apply listed them had
// no theme to keep: it gets the theme here, before it is read, since the chat's own birth (ApplyTmuxServer) waits
// for the state lock this run holds.
func (s *session) readTmux(ctx context.Context) SurfaceResult {
	sockets, err := s.tmuxSockets(ctx)
	if err != nil {
		return s.failed(surfaceTmux, "", err)
	}
	if len(sockets) == 0 {
		return s.absent(surfaceTmux, "", noTmuxServers)
	}
	options := tmuxOptions(s.theme(), s.state.Appearance, s.state.Generation)
	var drift []string
	generation := 0
	live, errs := s.tmuxEach(ctx, sockets, func(socket string) error {
		if s.tmuxListed != nil && !slices.Contains(s.tmuxListed, socket) {
			if err := s.tmuxApplySocket(ctx, socket); err != nil {
				return err
			}
		}
		for _, option := range options {
			got, err := s.servers.Show(ctx, socket, option.Name)
			if err != nil {
				return fmt.Errorf("tmux %s: read %s: %w", socket, option.Name, err)
			}
			if option.Name == tmuxGenerationKey && generation == 0 {
				generation, _ = strconv.Atoi(got)
			}
			if got != option.Value {
				drift = append(drift, fmt.Sprintf("tmux %s: %s = %q, want %q", socket, option.Name, got, option.Value))
				break
			}
		}
		return nil
	})
	s.serverCount = live
	switch {
	case len(errs) > 0:
		return s.in(surfaceTmux, VerdictError, "", strings.Join(append(errs, drift...), "; "), 0)
	case len(drift) > 0:
		return s.in(surfaceTmux, VerdictDrift, "", strings.Join(drift, "; "), generation)
	case live == 0:
		return s.absent(surfaceTmux, "", noTmuxServers)
	default:
		return s.in(surfaceTmux, VerdictInSync, "", tmuxServerCount(live), generation)
	}
}
