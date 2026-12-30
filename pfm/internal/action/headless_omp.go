package action

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/cmdparse"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
)

// ErrOMPOwnContext refuses a role, a persona, a prompt channel or an ompContextFlags flag for an omp chat: pfm puts
// nothing of Professor's into an omp chat's context, and a request that needs it is never dropped silently.
var ErrOMPOwnContext = errors.New(
	"omp keeps its own context: it takes no role, workbench persona or system prompt from Professor",
)

// The omp flags pfm's launches carry.
const (
	OMPResumeFlag    = "--resume"
	OMPSessionIDFlag = "--session-id"
	OMPThinkingFlag  = "--thinking"
	ompModelFlag     = "--model"
	// ompAllowHomeFlag keeps a chat started in $HOME there: omp moves to a temporary directory without it.
	ompAllowHomeFlag = "--allow-home"
)

// ompEfforts are the thinking levels `omp --help` states.
var ompEfforts = strings.Fields("off minimal low medium high xhigh max persistent auto")

// ompContextFlags are the omp flags a launch through pfm refuses: the ones that take a system prompt, a skill, a
// list of skills or tools, or an output schema. pfm adds none of them itself. omp has others that change what a chat
// loads (--plugin-dir, -e, --config and more): one a person types is that person's choice and passes.
var ompContextFlags = []string{
	"--system-prompt", "--system-prompt-template", "--append-system-prompt", "--skill", "--skills", "--tools",
	"--output-schema",
}

// OMPEffort is ClaudeEffort's omp twin: the level omp's --thinking takes.
func OMPEffort(effort string) (string, error) {
	lower := strings.ToLower(effort)
	if effort != "" && !slices.Contains(ompEfforts, lower) {
		return "", fmt.Errorf("unknown omp effort %q (want %s)", effort, strings.Join(ompEfforts, ", "))
	}
	return lower, nil
}

// CheckOMPArgs refuses an ompContextFlags flag among args; the words after "--" are the prompt.
func CheckOMPArgs(args []string) error {
	for _, arg := range args {
		if arg == "--" {
			return nil
		}
		if name, _, _ := strings.Cut(arg, "="); slices.Contains(ompContextFlags, name) {
			return fmt.Errorf("%w; drop %s", ErrOMPOwnContext, name)
		}
	}
	return nil
}

// PlanOMP is the launch of one omp chat, new or resumed: omp on its own context, with the model, the thinking
// level, the folder and the account asked for, and the prompt as the user's first message.
func PlanOMP(request HeadlessRequest) (HeadlessPlan, error) {
	if request.PromptChannel != "" {
		return HeadlessPlan{}, ErrOMPOwnContext
	}
	if err := validateHeadlessRequest(request); err != nil {
		return HeadlessPlan{}, err
	}
	if hasNUL(request.ResumeSessionID, request.SessionID, request.Model) {
		return HeadlessPlan{}, errActionNUL
	}
	machine := normalizedMachineConfig(request.Config, request.Home)
	account, found := machine.OMPAccountByID(request.PrimaryAccount)
	if !found {
		return HeadlessPlan{}, fmt.Errorf(
			"requested omp account %d is not in the configured roster", request.PrimaryAccount,
		)
	}
	effort, err := OMPEffort(request.Effort)
	if err != nil {
		return HeadlessPlan{}, err
	}
	args := []string{}
	switch {
	case request.ResumeSessionID != "":
		args = append(args, OMPResumeFlag, request.ResumeSessionID)
	case request.SessionID != "":
		args = append(args, OMPSessionIDFlag, request.SessionID)
	}
	if request.Model != "" {
		args = append(args, ompModelFlag, request.Model)
	}
	if effort != "" {
		args = append(args, OMPThinkingFlag, effort)
	}
	if request.Home != "" && filepath.Clean(request.CWD) == filepath.Clean(request.Home) {
		args = append(args, ompAllowHomeFlag)
	}
	args = append(args, request.KeptArgs...)
	if err := CheckOMPArgs(args); err != nil {
		return HeadlessPlan{}, err
	}
	if request.Prompt != "" {
		args = append(args, "--", request.Prompt) // a prompt spelled like a flag, a file or a subcommand stays one
	}
	own := append(
		LaunchPluginLogEnv(machine, request.Envs), pfmengine.MustLookup(pfmengine.OMP).HomeEnv+"="+account.Home,
	)
	if request.Cache1H != nil {
		own = append(own, OMPCacheEnv(*request.Cache1H))
	}
	assignments := claudelaunch.WithEnvs(request.Envs, own)
	strip := ompLaunchStrip(machine)
	fallback := pfmengine.MustLookup(pfmengine.OMP).Binary
	binary := binaryWord(machine.OMP.Binary, fallback, false)
	var command strings.Builder
	command.WriteString(envStripWords(strip))
	writeAssignments(&command, assignments)
	command.WriteByte(' ')
	command.WriteString(binaryWord(binary, fallback, machine.Source("omp.binary") == pfmconfig.SourceFile))
	for _, arg := range args {
		command.WriteString(" " + cmdparse.Quote(arg))
	}
	recipe := claudelaunch.Launch{Env: assignments, Unset: strip}
	return HeadlessPlan{
		Engine: pfmengine.OMP,
		SeatRun: new(fleetdb.SeatRun{Binary: binary, Args: args, CWD: request.CWD}.
			WithEnvDelta(recipe.Recipe(os.Environ()))),
		Run:                 command.String(),
		Binary:              binary,
		PromptOnCommandLine: true,
	}, nil
}

// OMPKeptChoices reads a recorded omp argv for what a relaunch keeps: the model, the thinking level, the
// extensions it was started with (crosschat's among them) and the flags that restrict it (ompRestriction, whose
// error is this one's); dropped names every other flag.
func OMPKeptChoices(args []string) (model, effort string, kept, dropped []string, err error) {
	for index := 0; index < len(args) && args[index] != "--"; index++ {
		restriction, next, err := ompRestriction(args, index)
		if err != nil {
			return "", "", nil, nil, err
		}
		if restriction != nil {
			kept, index = append(kept, restriction...), next
			continue
		}
		flag, value, joined := strings.Cut(args[index], "=")
		if !strings.HasPrefix(flag, "-") {
			continue
		}
		takes := slices.Contains([]string{
			ompModelFlag, OMPThinkingFlag, "-e", "--extension",
			OMPResumeFlag, "-r", "--session", OMPSessionIDFlag, "--fork",
		}, flag)
		if takes && !joined {
			if index+1 == len(args) {
				return model, effort, kept, dropped, nil
			}
			index++
			value = args[index]
		}
		switch flag {
		case ompModelFlag:
			model = value
		case OMPThinkingFlag:
			effort = value
		case "-e", "--extension":
			kept = append(kept, flag, value)
		case ompAllowHomeFlag, OMPResumeFlag, "-r", "--session", OMPSessionIDFlag, "--fork": // the relaunch's own
		default:
			dropped = append(dropped, claudelaunch.NotKept(flag))
		}
	}
	return model, effort, kept, dropped, nil
}

// ompShellMarker is set in every shell an omp tool runs.
const ompShellMarker = "OMPCODE"

// ompToolShell is what an omp tool shell holds of its chat. omp kills every process that still carries
// OMP_BASH_SESSION when its session ends, so a chat born from such a shell must not inherit it; nor does it
// take that chat's cache choice for its own.
var ompToolShell = []string{
	ompShellMarker, "OMP_BASH_SESSION", "PI_SESSION_ID", "PI_SESSION_FILE", "PI_TOOL_CALL_ID",
	"CI", "GIT_EDITOR", "GPG_TTY", EnvOMPCache,
}

// WithoutOMPToolShell is environ without ompToolShell when environ is an omp tool shell, else environ unchanged.
func WithoutOMPToolShell(environ []string) []string {
	if !slices.ContainsFunc(environ, func(entry string) bool { return strings.HasPrefix(entry, ompShellMarker+"=") }) {
		return environ
	}
	return slices.DeleteFunc(slices.Clone(environ), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return slices.Contains(ompToolShell, name)
	})
}

// ompOnlyNames are what an omp launch drops beside codexStripNames: the identity of an omp session it was born
// in, and the variables that move omp off the account's directory (a named profile ignores the home variable).
var ompOnlyNames = []string{
	"PI_SESSION_ID", "PI_SESSION_FILE", "PI_TOOL_CALL_ID", ompShellMarker, "OMP_BASH_SESSION",
	"PI_CODING_AGENT_DIR", "PI_CODING_AGENT_SESSION_DIR", "OMP_PROFILE", "PI_PROFILE",
}

// OMPStripNames returns a copy of ompOnlyNames for the run door outside this package.
func OMPStripNames() []string { return slices.Clone(ompOnlyNames) }

// ompLaunchStrip is codexStripNames and omp's own rows.
func ompLaunchStrip(machine pfmconfig.Config) []string {
	return append(codexStripNames(machine), ompOnlyNames...)
}
