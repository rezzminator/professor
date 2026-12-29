package themesync

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The real gather probe executes vectors sequentially, not as an atomic batch.
// This fixture persists each option as a file before the next vector can fail.
type prefixFaultTmux struct {
	dir       string
	remaining int
	commands  int
}

func (f *prefixFaultTmux) Sockets(context.Context) ([]string, error) { return []string{"fixture"}, nil }

func (f *prefixFaultTmux) Show(_ context.Context, _, name string) (string, error) {
	body, err := os.ReadFile(filepath.Join(f.dir, name))
	if errors.Is(err, os.ErrNotExist) {
		return "", ErrTmuxOptionUnset
	}
	return string(body), err
}

func (f *prefixFaultTmux) ShowAll(ctx context.Context, socket string, names []string) (map[string]string, error) {
	return showEach(ctx, f.Show, socket, names)
}

func (f *prefixFaultTmux) Apply(_ context.Context, _ string, commands [][]string) error {
	f.commands += len(commands)
	if f.remaining >= 0 {
		if f.remaining < len(commands) {
			prefix := append([][]string{}, commands[:f.remaining]...)
			prefix = append(prefix, []string{"injected-prefix-fault"})
			f.remaining = -1
			return f.play(prefix)
		}
		f.remaining -= len(commands)
	}
	return f.play(commands)
}

// play runs the set-option vectors in order: -g writes the option's file, -u removes it, anything else fails
// like a tmux command the server refuses.
func (f *prefixFaultTmux) play(commands [][]string) error {
	for _, arguments := range commands {
		if len(arguments) < 3 || arguments[0] != "set-option" {
			return fmt.Errorf("tmux fixture refuses %v", arguments)
		}
		path := filepath.Join(f.dir, arguments[2])
		if arguments[1] == "-g" && len(arguments) >= 4 {
			if err := os.WriteFile(path, []byte(arguments[3]), 0o600); err != nil {
				return err
			}
		} else if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func TestTmuxRestoreEveryPrefixIsRetrySafe(t *testing.T) {
	ctx := context.Background()
	// Includes data restoration, ownership-marker removal and prior cleanup.
	restoreVectors := 2*(len(tmuxStyleNames)+len(tmuxChipNames)) + 15
	for prefix := 0; prefix < restoreVectors; prefix++ {
		t.Run(fmt.Sprint(prefix), func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			f := &prefixFaultTmux{dir: dir, remaining: -1}
			want := map[string]string{}
			for _, name := range append(append([]string{}, tmuxStyleNames...), tmuxChipNames...) {
				// Include both a captured empty value and a genuinely unset chip.
				if name == "@p_red" {
					continue
				}
				want[name] = "prior-" + name
				if name == "@p_fg" {
					want[name] = ""
				}
				noErr(t, os.WriteFile(filepath.Join(dir, name), []byte(want[name]), 0o600))
			}
			applied := tokyoNightApplied(t)
			s := &session{servers: f, state: themeState{Applied: &applied, Appearance: Dark, Generation: 1}}
			noErr(t, s.tmuxApplySocket(ctx, "fixture"))
			f.commands, f.remaining = 0, prefix
			if err := s.tmuxRestoreSocket(ctx, "fixture"); err == nil {
				t.Fatalf("prefix %d did not reach injected failure (%d vectors)", prefix, f.commands)
			}
			noErr(t, s.tmuxRestoreSocket(ctx, "fixture"))
			for name, expected := range want {
				got, err := f.Show(ctx, "fixture", name)
				if err != nil || got != expected {
					t.Errorf("retry destroyed original %s: %q, %v; want %q", name, got, err, expected)
				}
			}
			if _, err := f.Show(ctx, "fixture", "@p_red"); !errors.Is(err, ErrTmuxOptionUnset) {
				t.Errorf("unset chip not restored: %v", err)
			}
			entries := try(os.ReadDir(dir))(t)
			for _, entry := range entries {
				if strings.HasPrefix(entry.Name(), "@pfm-") {
					t.Errorf("cleanup left %s", entry.Name())
				}
			}
		})
	}
}

// On a server the theme reached, off unsets what holds no prior: a style, a chip, and the agent-state option
// the hook sets.
func TestTmuxRestoreUnsetsWhatHasNoPrior(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	f := &prefixFaultTmux{dir: dir, remaining: -1}
	for _, name := range tmuxStyleNames {
		noErr(t, os.WriteFile(filepath.Join(dir, name), []byte("prior-"+name), 0o600))
	}
	applied := tokyoNightApplied(t)
	s := &session{servers: f, state: themeState{Applied: &applied, Appearance: Dark, Generation: 1}}
	noErr(t, s.tmuxApplySocket(ctx, "fixture"))
	noErr(t, os.Remove(filepath.Join(dir, tmuxPriorName("mode-style"))))
	noErr(t, os.Remove(filepath.Join(dir, tmuxPriorName("@p_g3"))))
	noErr(t, f.play([][]string{TmuxStateOption("working")}))
	noErr(t, s.tmuxRestoreSocket(ctx, "fixture"))
	for _, name := range []string{"mode-style", "@p_g3", "@pfm-state"} {
		if got, err := f.Show(ctx, "fixture", name); !errors.Is(err, ErrTmuxOptionUnset) {
			t.Errorf("%s after off = %q (%v), want it unset", name, got, err)
		}
	}
	if got, err := f.Show(ctx, "fixture", "status-style"); err != nil || got != "prior-status-style" {
		t.Errorf("status-style after off = %q (%v), want its prior", got, err)
	}
}
