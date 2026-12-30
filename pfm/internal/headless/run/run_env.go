package run

import (
	"errors"
	"slices"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/action"
	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// inherited is environ as a run of engine on account inherits it: without the variables other
// accounts' claude.settings overlays set; no Claude account is a Codex or OpenCode run's own.
func inherited(environ []string, config pfmconfig.Config, engine pfmengine.ID, account int) []string {
	if engine != pfmengine.Claude {
		account = 0
	}
	return paths.ApplyEnv(environ, config.ForeignAccountEnv(account), nil)
}

// EnvWith is the complete environment of a run of request that names its own KEY=VALUE entries:
// environ with them, less the Claude overlays' variables for a Codex or OpenCode run. A Claude
// run's explicit environment stays whole.
func EnvWith(environ []string, request Request, entries []string) ([]string, error) {
	env := slices.Clone(environ)
	if request.Engine != pfmengine.Claude {
		env = inherited(env, request.Config, request.Engine, 0)
	}
	for _, entry := range entries {
		name, _, ok := strings.Cut(entry, "=")
		if !ok || name == "" || strings.ContainsRune(entry, '\x00') {
			return nil, errors.New("--env requires KEY=VALUE")
		}
		env = paths.ApplyEnv(env, nil, []string{entry})
	}
	return env, nil
}

func setEnvironment(
	environment []string,
	id pfmengine.ID,
	configDir string,
	explicit bool,
	target *[]string,
) {
	dropped := map[string]struct{}{"TMUX": {}, "TMUX_PANE": {}}
	names := append(herdr.Env(), claudelaunch.Hygiene()...) // only the interactive chat reports to its pane
	if explicit {
		names = append(herdr.Env(), claudelaunch.IdentityHygiene()...)
	}
	for _, name := range names {
		// Preserve the non-Claude doors' existing environment contract.
		if id != pfmengine.Claude && name == "CLAUDE_PROJECT_DIR" {
			continue
		}
		dropped[name] = struct{}{}
	}
	if !explicit {
		for _, name := range []string{"OPENAI_API_KEY", "OPENAI_BASE_URL"} {
			dropped[name] = struct{}{}
		}
		if id == pfmengine.Claude {
			for _, knob := range claudelaunch.Knobs() {
				if knob.Wire != claudelaunch.WireSettings {
					continue
				}
				for _, target := range strings.Split(knob.Target, "|") {
					if name, ok := strings.CutPrefix(target, "env."); ok {
						dropped[name] = struct{}{}
					}
				}
			}
		}
	}
	if id == pfmengine.OMP {
		for _, omp := range action.OMPStripNames() {
			dropped[omp] = struct{}{}
		}
	}
	name := pfmengine.MustLookup(id).HomeEnv
	if name != "" {
		dropped[name] = struct{}{}
	}
	filtered := make([]string, 0, len(environment)+1)
	for _, value := range environment {
		key, _, _ := strings.Cut(value, "=")
		if _, remove := dropped[key]; remove {
			continue
		}
		filtered = append(filtered, value)
	}
	if id == pfmengine.Claude {
		filtered = withLaunchShell(filtered)
	}
	if configDir != "" && name != "" {
		filtered = append(filtered, name+"="+configDir)
	}
	*target = filtered
}
