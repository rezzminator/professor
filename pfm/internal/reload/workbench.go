package reload

import (
	"io"

	"github.com/rezzminator/professor/pfm/internal/action"
	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/launchnotice"
	"github.com/rezzminator/professor/pfm/internal/workbench"
)

// codexOwnEnv is the assignments a Codex respawn carries ahead of the
// settings envs (codexRun): PLUGIN_LOG_DIR (action.LaunchPluginLogEnv), then
// CODEX_HOME, none for an empty home.
func codexOwnEnv(request Request) []string {
	env := action.LaunchPluginLogEnv(request.Machine, request.Envs)
	if request.CodexHome == "" {
		return env
	}
	return append(env, "CODEX_HOME="+request.CodexHome)
}

// applyReloadWorkbench reads the persona through the launch doors' effort
// validation. Unlike a new launch it refuses a persona it cannot apply: the
// refusal comes before the pane is touched, so the live chat stays as it is.
// A settings file the respawn goes on without is named on stderr.
func applyReloadWorkbench(request Request, engineSync deps.Runner, stderr io.Writer) (Request, error) {
	persona, err := action.WorkbenchPersona(request.CWD, request.Home, request.Engine, workbench.Resume)
	if err != nil {
		return request, err
	}
	if stderr != nil {
		launchnotice.Print(stderr, "pfm chat reload", persona.Warnings)
	}
	request.Effort = persona.EffortOr(request.Effort)
	request.Model = persona.ModelOr(request.Model)
	request.Envs = persona.Envs
	request.ClaudeSettings = persona.ClaudeSettings
	if request.Engine == pfmengine.Codex && persona.Applies() {
		if err := workbench.EnsureMirror(persona.Bench, pfmengine.Codex, request.Home, engineSync); err != nil {
			return request, err
		}
	}
	return request, nil
}
