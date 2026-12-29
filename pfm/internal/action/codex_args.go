package action

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// CodexResume is the thread verb a Codex launch can carry after the override words.
const CodexResume = "resume"

// CodexInstructions is the instructions argument of a door where an empty text
// means no override: nil for "", else a pointer to text.
func CodexInstructions(text string) *string {
	if text == "" {
		return nil
	}
	return &text
}

// CodexArgs builds the post-autonomy Codex words every launch door shares, in
// order: `--model M`, the reasoning-effort override, the developer-instructions
// override, then `verb thread`. Each empty string adds no words; effort arrives
// as the caller resolved it; a non-nil instructions emits the override even for
// an empty body; a thread names CodexResume and carries no line
// break or NUL.
func CodexArgs(model, home, effort string, instructions *string, verb, thread string) ([]string, error) {
	words, err := codexModelArgs(model, home)
	if err != nil {
		return nil, err
	}
	if effort != "" {
		words = append(words, CodexEffortArg(effort)...)
	}
	if instructions != nil {
		words = append(words, CodexDeveloperInstructionsArg(*instructions)...)
	}
	if thread != "" {
		if verb != CodexResume {
			return nil, fmt.Errorf("codex thread verb %q is not %s", verb, CodexResume)
		}
		if hasUnsafeCodexID(thread) {
			return nil, errors.New("codex " + verb + " requires one safe session id")
		}
		words = append(words, verb, thread)
	}
	return words, nil
}

func hasUnsafeCodexID(id string) bool {
	for _, r := range id {
		if r == '\r' || r == '\n' || r == 0 {
			return true
		}
	}
	return false
}

// codexSeatRun retains argv and account environment without a shell or the cx launcher.
func codexSeatRun(
	machine pfmconfig.Config, account int, envs map[string]string, cwd string, args ...string,
) *fleetdb.SeatRun {
	env := LaunchPluginLogEnv(machine, envs)
	if selected, found := machine.CodexAccountByID(account); found {
		env = append(env, "CODEX_HOME="+selected.Home)
	}
	launch := claudelaunch.Launch{
		Env:   claudelaunch.WithEnvs(envs, env),
		Unset: append(codexStripNames(machine), "CODEX_HOME"),
	}
	arguments := append(codexAutonomyArgs(machine.EffectiveCodex(account).Yolo), args...)
	return new(fleetdb.SeatRun{Binary: codexBinaryWord(machine, account), Args: arguments, CWD: cwd}.
		WithEnvDelta(launch.Recipe(os.Environ())))
}

const (
	// CodexBypassFlag is yolo; Codex refuses it beside a sandbox or approval of the caller's.
	// CodexBypassFlag is yolo, which Codex refuses beside a sandbox or an approval policy.
	CodexBypassFlag       = "--dangerously-bypass-approvals-and-sandbox"
	codexModelFlag        = "--model"
	codexSandboxFlag      = "--sandbox"
	codexSandboxWorkspace = "workspace-write"
)

func codexAutonomyArgs(yolo bool) []string {
	args := []string{pfmengine.CodexNoDaemon}
	if yolo {
		return append(args, CodexBypassFlag)
	}
	return append(args, codexSandboxFlag, codexSandboxWorkspace)
}

// LaunchPluginLogEnv is the PLUGIN_LOG_DIR assignment every Codex and OpenCode launch
// adds (claudelaunch.PluginLogEnv) from this process's environment and
// machine's Claude accounts; a settings file it could not read is logged and
// adds none. envs, the launch's adopter settings envs, setting the name adds none,
// so claudelaunch.WithEnvs carries the adopter's own value.
func LaunchPluginLogEnv(machine pfmconfig.Config, envs map[string]string) []string {
	if _, set := envs[claudelaunch.PluginLogDirEnv]; set {
		return nil
	}
	// A value an account's overlay put in this process is not the user's.
	environ := paths.ApplyEnv(os.Environ(), machine.ForeignAccountEnv(0), nil)
	env, err := claudelaunch.PluginLogEnv(environ, machine.ClaudeConfigDirs())
	if err != nil {
		obs.Logger(context.Background()).Warn("plugin log dir of the launch", obs.FieldErr, err)
	}
	return env
}

// opencodeHygieneNames widens the fleet strip for OpenCode alone. An OpenCode
// born in a VS Code terminal inherits CLAUDE_CODE_SSE_PORT from the Claude
// Code extension; OpenCode then dials that port without the lock-file token,
// the extension closes the socket with 1008, and OpenCode's backoff resets on
// every open — one rejected handshake per second for the life of the chat.
// Claude keeps the variable: the CLI reads the token and the IDE link is wanted.
var opencodeHygieneNames = append(append([]string{}, hygieneNames...), opencodeOnlyNames...)

var opencodeOnlyNames = []string{
	"CLAUDE_CODE_SSE_PORT", openCodeModelEnv, openCodeVariantEnv, openCodePolicyEnv,
	"PFM_OPENCODE_SYSTEM_FILE", "PFM_OPENCODE_FLEET_FILE",
}

// codexStripNames is what a Codex launch drops from its inherited environment: no Claude account's
// claude.settings overlay is its own (account 0 of claudelaunch.HygieneFor).
func codexStripNames(machine pfmconfig.Config) []string {
	return claudelaunch.HygieneFor(machine, 0)
}

// openCodeStripNames is codexStripNames and OpenCode's own rows.
func openCodeStripNames(machine pfmconfig.Config) []string {
	return append(codexStripNames(machine), opencodeOnlyNames...)
}
