package action

import (
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/cmdparse"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// hygiene prints the registry's environment strip for non-Claude launchers.
// ClaudeSpawn reads the same registry rows directly when it renders a launch.
var hygieneNames = claudelaunch.Hygiene()

// HygieneNames returns a copy of the fleet strip list, so a strip outside this
// package (the doctor's harness capture) follows every name added here.
func HygieneNames() []string { return append([]string(nil), hygieneNames...) }

var hygiene = envStripWords(hygieneNames)

// envStripWords renders one strip list as the `env -u NAME …` prefix.
func envStripWords(names []string) string {
	var words strings.Builder
	words.WriteString("env")
	for _, name := range names {
		words.WriteString(" -u ")
		words.WriteString(name)
	}
	return words.String()
}

const (
	claudeResumeFlag  = "--resume"
	claudeResumeShort = "-r"
)

// ResumeArgs is the words that resume Claude conversation id.
func ResumeArgs(id string) []string { return []string{claudeResumeFlag, id} }

// LauncherIdentity reports the session a launcher invocation will run under,
// whether it came from a resume flag, and whether Claude continues a session
// whose id pfm cannot know up front (--continue, the bare --resume picker, a
// fork without its own --session-id). Only a fresh launch — no identity, not
// continuing — may take a pfm-assigned --session-id; a fork never records its
// parent's id as its own.
func LauncherIdentity(args []string) (string, bool, bool) {
	fork := false
	for i, arg := range args {
		if arg == "--fork-session" {
			fork = true
		}
		if arg == "--session-id" && i+1 < len(args) {
			return args[i+1], false, false
		}
		if value, ok := strings.CutPrefix(arg, "--session-id="); ok {
			return value, false, false
		}
	}
	for i, arg := range args {
		switch arg {
		case "--continue", "-c":
			return "", false, true
		case claudeResumeFlag, claudeResumeShort:
			if fork || i+1 >= len(args) || strings.HasPrefix(args[i+1], "-") {
				return "", true, true
			}
			return args[i+1], true, false
		}
		if value, ok := strings.CutPrefix(arg, claudeResumeFlag+"="); ok {
			if fork {
				return "", true, true
			}
			return value, true, false
		}
	}
	return "", false, fork
}

// LauncherResumeTarget is the session a launcher invocation resumes or forks
// FROM: the value of --resume / -r (a separate word that is not a flag) or
// --resume=. A value ending in .jsonl is a transcript path and yields its
// basename without the extension. It returns "" unless the result is a session
// UUID — a bare --resume, --continue and a named resume have no known source.
func LauncherResumeTarget(args []string) string {
	value := ""
	for i, arg := range args {
		if arg == claudeResumeFlag || arg == claudeResumeShort {
			if i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				value = args[i+1]
			}
			break
		}
		if resumed, ok := strings.CutPrefix(arg, claudeResumeFlag+"="); ok {
			value = resumed
			break
		}
	}
	if base, ok := strings.CutSuffix(value, ".jsonl"); ok {
		value = filepath.Base(base)
	}
	if !pfmengine.IsUUID(value) {
		return ""
	}
	return value
}

// planAgent is the line that opens a Claude daemon agent in the terminal that runs it: the agent router, which
// attaches, views or resumes the agent there. It touches no tmux, process, file or terminal.
func planAgent(request Request) (string, error) {
	machine := normalizedMachineConfig(request.Config, request.Home)
	if _, found := machine.Account(request.PrimaryAccount); !found {
		return "", fmt.Errorf(
			"requested Claude account %d is not in the configured roster",
			request.PrimaryAccount,
		)
	}
	row := request.Row
	if hasNUL(row.ID, row.CWD, row.ConfigDir, request.Home) {
		return "", errActionNUL
	}
	if row.ID == "" || row.CWD == "" {
		return "", errors.New("agent action requires id and cwd")
	}
	owningConfig := row.ConfigDir
	if filepath.Clean(owningConfig) == filepath.Join(request.Home, ".claude") {
		owningConfig = ""
	}
	return agentCommand(
		request.Cache1H, deadClaudeAccount(request, machine), row.ID, row.CWD, machine.Path, owningConfig,
	), nil
}

var errActionNUL = errors.New("action values cannot contain NUL")

func deadClaudeAccount(request Request, machine pfmconfig.Config) int {
	if request.Row.Account != 0 {
		if _, found := machine.Account(request.Row.Account); found {
			return request.Row.Account
		}
	}
	return request.PrimaryAccount
}

// ProfessorPromptPath resolves the clone's composed Claude prompt.
func ProfessorPromptPath(home string) (string, error) {
	return claudelaunch.PromptFile(home)
}

// opencodeContinuityBanner is the first thing a resumed OpenCode pane prints. A resume opens with an empty
// scrollback, which reads as a cold start; the banner names the id and what is checkable, and asserts
// nothing about memory, since whether OpenCode rehydrated the session is its own decision.
func opencodeContinuityBanner(id string) string {
	lines := []string{
		"═══ RESUME of " + id + " — verify before trusting this pane ═══",
		"    History loaded? Check the session list above the composer before",
		"    treating this seat as continuing its prior work.",
	}
	var banner strings.Builder
	banner.WriteString("printf '%s\\n'")
	for _, line := range lines {
		banner.WriteByte(' ')
		banner.WriteString(cmdparse.Quote(line))
	}
	banner.WriteString("; ")
	return banner.String()
}

func codexCommandWithAccount(
	machine pfmconfig.Config,
	account int,
	envs map[string]string,
	args ...string,
) string {
	var command strings.Builder
	policy := machine.EffectiveCodex(account)
	command.WriteString(envStripWords(codexStripNames(machine)))
	own := LaunchPluginLogEnv(machine, envs)
	if selected, found := machine.CodexAccountByID(account); found {
		own = append(own, "CODEX_HOME="+selected.Home)
	}
	writeAssignments(&command, claudelaunch.WithEnvs(envs, own))
	command.WriteByte(' ')
	command.WriteString(binaryWord(
		policy.Binary,
		pfmengine.MustLookup(pfmengine.Codex).Binary,
		policy.Binary != "" && policy.Binary != pfmengine.MustLookup(pfmengine.Codex).Binary,
	))
	// The typed recipe and shell door share the engine's fixed autonomy prefix.
	command.WriteByte(' ')
	command.WriteString(strings.Join(codexAutonomyArgs(policy.Yolo), " "))
	for _, argument := range args {
		command.WriteByte(' ')
		command.WriteString(cmdparse.Quote(argument))
	}
	return command.String()
}

func normalizedMachineConfig(machine pfmconfig.Config, home string) pfmconfig.Config {
	if machine.Version == pfmconfig.Version &&
		(len(machine.Accounts) != 0 || len(machine.CodexAccounts) != 0 || len(machine.OpenCodeAccounts) != 0 ||
			len(machine.OMPAccounts) != 0) {
		return machine
	}
	return pfmconfig.Defaults(home, nil)
}

func binaryWord(value, fallback string, quote bool) string {
	if value == "" {
		value = fallback
	}
	if quote {
		return cmdparse.Quote(value)
	}
	return value
}

// claudeBinaryWord is the raw executable word a Claude launch embeds —
// stated separately so a plan can carry it for the spawn preflight without a
// second copy of the binary decision drifting from the command itself.
func claudeBinaryWord(machine pfmconfig.Config) string {
	return binaryWord(machine.Claude.Binary, pfmengine.MustLookup(pfmengine.Claude).Binary, false)
}

// codexBinaryWord is the raw executable word codexCommandWithAccount embeds.
func codexBinaryWord(machine pfmconfig.Config, account int) string {
	return binaryWord(machine.EffectiveCodex(account).Binary, pfmengine.MustLookup(pfmengine.Codex).Binary, false)
}

func agentCommand(cache1H bool, account int, id, cwd, machineConfigPath, configDir string) string {
	var command strings.Builder
	command.WriteString(hygiene)
	command.WriteString(" pfm")
	if machineConfigPath != "" {
		command.WriteString(" --config ")
		command.WriteString(cmdparse.Quote(machineConfigPath))
	}
	command.WriteString(" internal agent-open --id ")
	command.WriteString(cmdparse.Quote(id))
	command.WriteString(" --cwd ")
	command.WriteString(cmdparse.Quote(cwd))
	cache := "5m"
	if cache1H {
		cache = "1h"
	}
	command.WriteString(" --cache ")
	command.WriteString(cache)
	command.WriteString(" --account ")
	command.WriteString(strconv.Itoa(account))
	if configDir != "" {
		command.WriteString(" --config ")
		command.WriteString(cmdparse.Quote(configDir))
	}
	return command.String()
}

// AttachLine is the one shell line that attaches a terminal to a tmux session:
// a child of the shell that evals it, so the chat ending or detached hands that
// shell its prompt back, and a full close (exitclose.CloseStatus) ends it.
func AttachLine(socket, target string) string {
	line := "TMUX= tmux -L " + cmdparse.Quote(socket) + " attach"
	if target != "" {
		line += " -t " + cmdparse.Quote(target)
	}
	return line
}
