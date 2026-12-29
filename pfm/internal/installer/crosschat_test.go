package installer

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// An install leaves crosschat's settings naming the accounts and launchers it wrote, a second one and a plan change
// neither, and an uninstall leaves the launchers alone, which living chats still start by.
func TestInstallNamesTheAccountsInCrosschatsSettings(t *testing.T) {
	host := newInstallHost(t)
	runtime := pfmconfig.Runtime{
		Paths: paths.Values{Home: host.Home, StateDB: host.path("state", "pfm.db")},
		Config: pfmconfig.Config{Accounts: []pfmconfig.Account{
			{ID: 1, ConfigDir: host.path(".cc", "1")}, {ID: 2, ConfigDir: host.path(".cc", "2")},
		}},
	}
	settings, launcher := host.path("xdg", "crosschat", "settings.json"), host.path("state", "seat-engine-claude")
	wired := func(options *Options) {
		options.Crosschat = CrosschatWiringOf(
			&paths.MapEnv{Values: map[string]string{"XDG_CONFIG_HOME": host.path("xdg")}}, runtime, 2,
		)
	}
	lines := func(output string) []string {
		var about []string
		for line := range strings.Lines(output) {
			if strings.Contains(line, settings) || strings.Contains(line, launcher) {
				about = append(about, strings.TrimSpace(strings.ReplaceAll(line, host.Home, "~")))
			}
		}
		return about
	}
	const (
		write = "change  write ~/state/seat-engine-claude"
		name  = "change  write pfm's accounts and launchers in ~/xdg/crosschat/settings.json"
	)
	for _, step := range []struct {
		name    string
		mode    Mode
		want    []string
		written bool
		gaps    int
	}{
		{name: "a plan", mode: ModeDryRun, want: []string{write, name}, gaps: 2},
		{name: "an install", mode: ModeApply, want: []string{write, name}, written: true},
		{
			name: "a second", mode: ModeApply, written: true,
			want: []string{"ok      ~/state/seat-engine-claude", "ok      ~/xdg/crosschat/settings.json"},
		},
		{name: "an uninstall", mode: ModeUninstall, want: []string{"change  remove ~/xdg/crosschat/settings.json"}, gaps: 1},
	} {
		if got := lines(host.mustRun(step.mode, wired)); !slices.Equal(got, step.want) {
			t.Errorf("%s says %q, want %q", step.name, got, step.want)
		}
		if _, err := os.Stat(settings); (err == nil) != step.written {
			t.Errorf("after %s the settings are there: %v, want %v", step.name, err == nil, step.written)
		}
		var options Options
		wired(&options)
		if gaps, err := options.Crosschat.Gaps(); err != nil || len(gaps) != step.gaps {
			t.Errorf("after %s the wiring has gaps %q, %v; want %d", step.name, gaps, err, step.gaps)
		}
	}
	if info, err := os.Stat(launcher); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("the launcher a living chat starts by is %v, %v; want it left, 0700", info, err)
	}
	if err := os.WriteFile(
		filepath.Join(host.Home, "xdg", "crosschat", "settings.json"),
		[]byte("{"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	if _, output, err := host.run(ModeApply, wired); err == nil ||
		!strings.Contains(output, "FAIL    crosschat's settings "+settings+" are not JSON pfm can add to: "+
			"unexpected end of JSON input — repair it, then run pfm install --yes\n") {
		t.Errorf("an install over settings that are no JSON = %v\n%s", err, output)
	}
}
