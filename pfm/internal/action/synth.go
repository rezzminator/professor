package action

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/cmdparse"
	"github.com/rezzminator/professor/pfm/internal/compose"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/workbench"
)

// hygiene prints the registry's environment strip for non-Claude launchers.
// ClaudeSpawn reads the same registry rows directly when it renders a launch.
var hygieneNames = claudelaunch.Hygiene()

// HygieneNames returns a copy of the fleet strip list, so a strip outside this
// package (the doctor's harness capture) follows every name added here.
func HygieneNames() []string { return append([]string(nil), hygieneNames...) }

var hygiene = envStripWords(hygieneNames)

// opencodeHygieneNames widens the fleet strip for OpenCode alone. An OpenCode
// born in a VS Code terminal inherits CLAUDE_CODE_SSE_PORT from the Claude
// Code extension; OpenCode then dials that port without the lock-file token,
// the extension closes the socket with 1008, and OpenCode's backoff resets on
// every open — one rejected handshake per second for the life of the chat.
// Claude keeps the variable: the CLI reads the token and the IDE link is wanted.
var opencodeHygieneNames = append(append([]string{}, hygieneNames...),
	"CLAUDE_CODE_SSE_PORT", "PFM_OPENCODE_MODEL", "PFM_OPENCODE_VARIANT", "PFM_OPENCODE_POLICY",
	"PFM_OPENCODE_SYSTEM_FILE", "PFM_OPENCODE_FLEET_FILE",
)

var opencodeHygiene = envStripWords(opencodeHygieneNames)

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

// LauncherRun is the one argv-preserving Claude spawn command used by the
// managed launcher. It shares the fleet hygiene list with picker/headless
// launches, but intentionally adds no autonomy or resume flags of its own.
// home and claude carry the systemPrompt choice; the launcher re-decides it
// every spawn (hygiene strips any inherited CLAUDE_CODE_SIMPLE_SYSTEM_PROMPT).
// machine supplies only its MCP servers and mcp.thirdParty, never its roster.
// name is the chat's pfm label, carried as --name; "" carries nothing, and
// neither does a resume in place (claudelaunch.Render).
func LauncherRun(
	realBinary string,
	args []string,
	configDir, home string,
	machine pfmconfig.Config,
	claude pfmconfig.ClaudePrefs,
	name string,
	sessionID ...string,
) (string, error) {
	return LauncherRunAs(workbench.Persona{}, realBinary, args, configDir, home, machine, claude, name, sessionID...)
}

// LauncherRunAs carries the owning workbench's persona through the launcher.
func LauncherRunAs(
	persona workbench.Persona,
	realBinary string,
	args []string,
	configDir, home string,
	machine pfmconfig.Config,
	claude pfmconfig.ClaudePrefs,
	name string,
	sessionID ...string,
) (string, error) {
	run, _, err := LauncherLaunchAs(persona, realBinary, args, configDir, home, machine, claude, name, sessionID...)
	return run, err
}

// LauncherLaunchAs is LauncherRunAs with the same spawn's verdict on the system
// prompt file: warning is empty when the launched Claude carries the file it
// should, else why not. The launcher prints it, since the chat starts anyway.
func LauncherLaunchAs(
	persona workbench.Persona,
	realBinary string,
	args []string,
	configDir, home string,
	machine pfmconfig.Config,
	claude pfmconfig.ClaudePrefs,
	name string,
	sessionID ...string,
) (run, warning string, err error) {
	values := append([]string{realBinary, configDir}, args...)
	if hasNUL(values...) {
		return "", "", errors.New("launcher values cannot contain NUL")
	}
	if realBinary == "" {
		return "", "", errors.New("real Claude binary is empty")
	}
	// The launcher states its own binary and config dir — it has already
	// resolved the real Claude behind the shim, and its config dir came from
	// the environment rather than from an account row — so it hands the door a
	// machine config whose roster only names whose overlay the dir takes, carrying the prompt policy and the
	// machine's MCP servers (no account's .claude.json carries them; they ride
	// --mcp-config). The CLAUDE_CONFIG_DIR assignment below is the launcher's
	// own dir.
	id := ""
	explicit, _, continuing := LauncherIdentity(args)
	if len(sessionID) != 0 {
		id = sessionID[0]
	} else if explicit == "" && !continuing {
		var err error
		id, err = newSessionID()
		if err != nil {
			return "", "", err
		}
	}
	spawn := ClaudeSpawn{
		Purpose:        PurposeLauncher,
		Home:           home,
		Args:           args,
		SessionID:      id,
		Name:           name,
		PromptFile:     persona.Prompt,
		Envs:           persona.Envs,
		ClaudeSettings: persona.ClaudeSettings,
		Effort:         persona.Effort,
		Model:          persona.Model,
		Machine: pfmconfig.Config{
			Claude: claude, Accounts: machine.Accounts, MCPServers: machine.MCPServers, MCP: machine.MCP,
		},
		explicitConfigDir: configDir,
		binary:            realBinary,
	}
	if run, err = spawn.ShellCommand(); err != nil {
		return "", "", err
	}
	return run, spawn.PromptWarning(), nil
}

var newSessionID = claudelaunch.NewSessionID

const (
	claudeResumeFlag  = "--resume"
	claudeResumeShort = "-r"
)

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

// Synthesize produces a deterministic action plan without touching tmux,
// processes, the filesystem, stdin, stdout, or /dev/tty.
func Synthesize(request Request) (Plan, error) {
	machine := normalizedMachineConfig(request.Config, request.Home)
	route, err := routeForKind(request.Row.Kind)
	if err != nil {
		return Plan{}, err
	}
	if request.Prompt != "" && route != NewClaude && route != NewCodex && route != NewOpenCode {
		return Plan{}, fmt.Errorf("initial prompt is not valid for %s route", request.Row.Kind)
	}
	switch route {
	case ResumeOpenCode:
		// One fleet-wide OpenCode seat: no per-account roster to satisfy, the
		// binary comes from the machine config's opencode section.
	case NewOpenCode:
		if _, found := machine.OpenCodeAccountByID(request.PrimaryAccount); !found {
			return Plan{}, fmt.Errorf(
				"requested OpenCode account %d is not in the configured roster",
				request.PrimaryAccount,
			)
		}
	case NewClaude, Agent, ResumeClaude:
		if _, found := machine.Account(request.PrimaryAccount); !found {
			return Plan{}, fmt.Errorf(
				"requested Claude account %d is not in the configured roster",
				request.PrimaryAccount,
			)
		}
	case NewCodex, ResumeCodex:
		_, found := machine.CodexAccountByID(request.PrimaryAccount)
		if !found {
			return Plan{}, fmt.Errorf(
				"requested Codex account %d is not in the configured roster",
				request.PrimaryAccount,
			)
		}
	}
	if hasNUL(
		request.Row.ID,
		request.Row.CWD,
		request.Row.Socket,
		request.Row.SessionName,
		request.Row.WindowName,
		request.Row.Name,
		request.Row.ConfigDir,
		request.Prompt,
		request.Home,
		request.FreshSocket,
	) {
		return Plan{}, errors.New("action values cannot contain NUL")
	}

	plan := Plan{Route: route}
	switch route {
	case NewClaude:
		if request.Row.CWD == "" || request.FreshSocket == "" {
			return Plan{}, errors.New("new Claude action requires cwd and fresh socket")
		}
		var arguments []string
		if request.Prompt != "" {
			arguments = append(arguments, request.Prompt)
		}
		id, err := newSessionID()
		if err != nil {
			return Plan{}, fmt.Errorf("new Claude session id: %w", err)
		}
		spawn := ClaudeSpawn{
			Purpose: PurposeInteractive, Home: request.Home,
			Account: request.PrimaryAccount, Cache1H: &request.Cache1H,
			SessionID: id, Args: arguments, Machine: machine,
			PromptFile: request.Persona.Prompt, Effort: request.Persona.Effort, Envs: request.Persona.Envs,
			ClaudeSettings: request.Persona.ClaudeSettings, Model: request.Persona.Model, Name: request.LaunchName,
		}
		run, err := spawn.ShellCommand()
		if err != nil {
			return Plan{}, err
		}
		recipe, err := spawn.SeatRun(request.Row.CWD)
		if err != nil {
			return Plan{}, err
		}
		plan.SeatRun = &recipe
		plan.Run = run
		plan.Warnings = spawn.warnings()
		plan.Record = &fleetdb.Launch{
			SessionID: id,
			Engine:    pfmengine.Claude,
			Account:   request.PrimaryAccount,
			Cache1H:   request.Cache1H,
		}
		plan = onChatServer(plan, request, machine, pfmengine.Claude)
	case NewCodex:
		if request.Row.CWD == "" {
			return Plan{}, errors.New("new Codex action requires a project directory")
		}
		account, _ := machine.CodexAccountByID(request.PrimaryAccount)
		var instructions *string
		if request.Persona.Applies() {
			instructions = &request.Persona.Body
		}
		args, err := CodexArgs(request.Persona.Model, request.Home, request.Persona.Effort, instructions, "", "")
		if err != nil {
			return Plan{}, err
		}
		if request.Prompt != "" {
			args = append(args, request.Prompt)
		}
		plan.SeatRun = codexSeatRun(machine, request.PrimaryAccount, request.Persona.Envs, request.Row.CWD, args...)
		plan.Line = "(cd -- " + cmdparse.Quote(request.Row.CWD) + " && CODEX_HOME=" +
			cmdparse.Quote(account.Home) + " cx"
		if request.Prompt != "" {
			plan.Line += " " + cmdparse.Quote(request.Prompt)
		}
		plan.Line += ")"
	case NewOpenCode:
		if request.Row.CWD == "" || request.FreshSocket == "" {
			return Plan{}, errors.New("new OpenCode action requires cwd and fresh socket")
		}
		var command strings.Builder
		command.WriteString(opencodeHygiene)
		personaEnv, err := openCodePersonaEnv(request)
		if err != nil {
			return Plan{}, err
		}
		command.WriteString(personaEnv)
		command.WriteByte(' ')
		command.WriteString(binaryWord(
			machine.OpenCode.Binary,
			pfmengine.MustLookup(pfmengine.OpenCode).Binary,
			machine.Source("opencode.binary") == pfmconfig.SourceFile,
		))
		command.WriteByte(' ')
		command.WriteString(cmdparse.Quote(request.Row.CWD))
		if request.Prompt != "" {
			command.WriteString(" --prompt ")
			command.WriteString(cmdparse.Quote(request.Prompt))
		}
		plan.Run = command.String()
		plan.SeatRun, err = openCodeSeatRun(request, machine, false)
		if err != nil {
			return Plan{}, err
		}
		plan = onChatServer(plan, request, machine, pfmengine.OpenCode)
	case ResumeOpenCode:
		if request.Row.ID == "" || request.Row.CWD == "" ||
			request.FreshSocket == "" {
			return Plan{}, errors.New(
				"OpenCode resume requires id, cwd, and fresh socket",
			)
		}
		var command strings.Builder
		command.WriteString(opencodeHygiene)
		personaEnv, err := openCodePersonaEnv(request)
		if err != nil {
			return Plan{}, err
		}
		command.WriteString(personaEnv)
		command.WriteByte(' ')
		command.WriteString(binaryWord(
			machine.OpenCode.Binary,
			pfmengine.MustLookup(pfmengine.OpenCode).Binary,
			machine.Source("opencode.binary") == pfmconfig.SourceFile,
		))
		command.WriteString(" --session ")
		command.WriteString(cmdparse.Quote(request.Row.ID))
		command.WriteByte(' ')
		command.WriteString(cmdparse.Quote(request.Row.CWD))
		plan.Run = opencodeContinuityBanner(request.Row) + command.String()
		plan.SeatRun, err = openCodeSeatRun(request, machine, true)
		if err != nil {
			return Plan{}, err
		}
		plan = onChatServer(plan, request, machine, pfmengine.OpenCode)
	case Live:
		if request.Row.Socket == "" {
			return Plan{}, errors.New("live action requires a socket")
		}
		plan.Line = AttachLine(request.Row.Socket, liveTarget(request.Row))
	case Agent:
		if request.Row.ID == "" || request.Row.CWD == "" ||
			request.FreshSocket == "" {
			return Plan{}, errors.New(
				"agent action requires id, cwd, and fresh socket",
			)
		}
		owningConfig := request.Row.ConfigDir
		if filepath.Clean(owningConfig) == filepath.Join(request.Home, ".claude") {
			owningConfig = ""
		}
		agentRun := agentCommand(
			request.Cache1H,
			request.Row.ID,
			request.Row.CWD,
			machine.Path,
			owningConfig,
		)
		account := deadClaudeAccount(request, machine)
		resumeSpawn := claudePersonaSpawn(
			PurposeResume,
			request.Home,
			account,
			request.Cache1H,
			machine,
			request.Persona,
			"", // a resume restores its own name (claudelaunch.Render)
			claudeResumeFlag,
			request.Row.ID,
		)
		resumeSpawn.RemoteControlName = request.Row.Name
		resume, err := resumeSpawn.ShellCommand()
		if err != nil {
			return Plan{}, err
		}
		plan.Warnings = resumeSpawn.warnings()
		plan.Run = agentRun +
			" || { echo; echo " +
			cmdparse.Quote("agent router failed — resuming fresh:") +
			"; exec " + resume + "; }"
		plan = onChatServer(plan, request, machine, pfmengine.Claude)
		plan.Record = &fleetdb.Launch{
			SessionID: request.Row.ID,
			Engine:    pfmengine.Claude,
			Account:   account,
			Cache1H:   request.Cache1H,
		}
	case ResumeClaude:
		if request.Row.ID == "" || request.Row.CWD == "" ||
			request.FreshSocket == "" {
			return Plan{}, errors.New(
				"resuming Claude requires id, cwd, and fresh socket",
			)
		}
		account := deadClaudeAccount(request, machine)
		fresh, resumed := "", request.Row.ID
		if request.FreshStart {
			fresh, resumed = resumed, ""
		}
		resumeSpawn := claudePersonaSpawn(
			PurposeResume,
			request.Home,
			account,
			request.Cache1H,
			machine,
			request.Persona,
			"", // a resume restores its own name (claudelaunch.Render)
			claudelaunch.SessionArgs(fresh, resumed, false)...,
		)
		resumeSpawn.RemoteControlName = request.Row.Name
		resume, err := resumeSpawn.ShellCommand()
		if err != nil {
			return Plan{}, err
		}
		recipe, err := resumeSpawn.SeatRun(request.Row.CWD)
		if err != nil {
			return Plan{}, err
		}
		plan.SeatRun = &recipe
		plan.Warnings = resumeSpawn.warnings()
		agent := agentCommand(
			request.Cache1H,
			request.Row.ID,
			request.Row.CWD,
			machine.Path,
		)
		plan.Run = resume +
			" || { echo; echo " +
			cmdparse.Quote("resume refused — session is live elsewhere:") +
			"; " + agent + "; }"
		if request.FreshStart { // no transcript to resume, so no live session elsewhere to point at
			plan.Run = resume
		}
		plan = onChatServer(plan, request, machine, pfmengine.Claude)
		plan.Record = &fleetdb.Launch{
			SessionID: request.Row.ID,
			Engine:    pfmengine.Claude,
			Account:   account,
			Cache1H:   request.Cache1H,
		}
	case ResumeCodex:
		if request.Row.ID == "" || request.Row.CWD == "" ||
			request.FreshSocket == "" {
			return Plan{}, errors.New(
				"resuming Codex requires id, cwd, and fresh socket",
			)
		}
		arguments, err := CodexArgs(request.Persona.Model, request.Home,
			request.Persona.Effort, CodexInstructions(request.Persona.Body), CodexResume, request.Row.ID)
		if err != nil {
			return Plan{}, err
		}
		plan.SeatRun = codexSeatRun(
			machine, request.PrimaryAccount, request.Persona.Envs, request.Row.CWD, arguments...,
		)
		plan.Run = continuityBanner(request.Row) +
			codexCommandWithAccount(hygiene, machine, request.PrimaryAccount, request.Persona.Envs, arguments...)
		plan = onChatServer(plan, request, machine, pfmengine.Codex)
	}
	return plan, nil
}

func deadClaudeAccount(request Request, machine pfmconfig.Config) int {
	if request.Row.Account != 0 {
		if _, found := machine.Account(request.Row.Account); found {
			return request.Row.Account
		}
	}
	return request.PrimaryAccount
}

func routeForKind(kind compose.Kind) (Route, error) {
	switch kind {
	case compose.NewClaude:
		return NewClaude, nil
	case compose.NewCodex:
		return NewCodex, nil
	case compose.NewOpenCode:
		return NewOpenCode, nil
	case compose.LiveClaude, compose.LiveCodex, compose.LiveOpenCode, compose.LiveSplit:
		return Live, nil
	// A booting row carries no other identity than its socket, so Enter can
	// only ever attach it — the same Live route an ordinary live row takes,
	// which is exactly the "no other operations" the fix promises: it is
	// never resumable (no transcript exists yet to resume) and Open's own
	// mismatched-account gate and dead-socket resume fallback stay unreached
	// because this Kind is deliberately absent from the Kind list Open()
	// special-cases (executor.go).
	case compose.Booting:
		return Live, nil
	case compose.Agent:
		return Agent, nil
	case compose.ResumeClaude:
		return ResumeClaude, nil
	case compose.ResumeCodex:
		return ResumeCodex, nil
	case compose.ResumeOpenCode:
		return ResumeOpenCode, nil
	default:
		return 0, fmt.Errorf("unsupported row kind %s", kind)
	}
}

// claudeCommandWith renders one Claude launch command through ClaudeSpawn —
// the one door; the caller-chosen environment strip is accepted and ignored.
func claudeCommandWith(
	purpose Purpose,
	strip []string,
	home string,
	account int,
	cache1H bool,
	machine pfmconfig.Config,
	name string,
	args ...string,
) (string, error) {
	_ = strip
	spawn := claudePersonaSpawn(purpose, home, account, cache1H, machine, workbench.Persona{}, name, args...)
	if purpose == PurposeResume {
		spawn.Name, spawn.RemoteControlName = "", name
	}
	return spawn.ShellCommand()
}

// ProfessorPromptPath resolves the clone's composed Claude prompt.
func ProfessorPromptPath(home string) (string, error) {
	return claudelaunch.PromptFile(home)
}

// continuityBanner is the first thing a resumed Codex pane prints, above
// Codex's own boot chrome.
//
// A resume lands on a fresh tmux server, so the pane opens with an empty
// scrollback and Codex repaints its first-run screen. That screen is
// indistinguishable from a cold start, and a reader who trusts it concludes
// the seat lost its memory — an orchestrator re-briefed a seat carrying 2.5M
// tokens as if it were a replacement.
//
// The banner therefore says what is CHECKABLE and asserts nothing it cannot
// see. It must never claim the context survived: whether Codex rehydrates a
// thread is its own decision, made after this line is printed, and a
// `history_mode = paginated` thread reloads from Codex's history store rather
// than from its rollout — that store can hold a handful of items for a
// conversation whose rollout is complete, and the resume then comes up empty
// while the transcript on disk is whole. A banner that asserted continuity
// there would be the very failure it exists to prevent: a surface reporting a
// state it never verified. So it names the id, points at the transcript, and
// tells the reader which pixel decides the question.
//
// Codex writes its TUI into the normal buffer rather than the alternate
// screen, so these lines stay the oldest entries in the pane's scrollback for
// the life of the seat — the exact position a reader checks when asking "did
// this start fresh?".
func continuityBanner(row compose.Row) string {
	lines := []string{
		"═══ RESUME of " + row.ID + " — verify before trusting this pane ═══",
		"    Loaded? Read the status line: no context/token counts means Codex" +
			" did NOT rehydrate this thread.",
		"    Scrollback is never restored — the prior tmux server is reaped on" +
			" kill.",
		"    Came up empty? The rollout is whole: pfm chat recover " + row.ID,
	}
	if row.Path != "" {
		lines = append(
			lines,
			"    Transcript, complete whatever this pane shows: "+row.Path,
		)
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

// opencodeContinuityBanner is the OpenCode twin of continuityBanner, minus
// everything Codex-specific. It names the id and states what is checkable;
// whether OpenCode rehydrated the session is its own decision, so the banner
// asserts nothing about memory.
func opencodeContinuityBanner(row compose.Row) string {
	lines := []string{
		"═══ RESUME of " + row.ID + " — verify before trusting this pane ═══",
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
	environmentStrip string,
	machine pfmconfig.Config,
	account int,
	envs map[string]string,
	args ...string,
) string {
	var command strings.Builder
	policy := machine.EffectiveCodex(account)
	command.WriteString(environmentStrip)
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
		(len(machine.Accounts) != 0 || len(machine.CodexAccounts) != 0 || len(machine.OpenCodeAccounts) != 0) {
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

// claudeBinaryWord is the raw executable word claudeCommandWith embeds —
// stated separately so a plan can carry it for the spawn preflight without a
// second copy of the binary decision drifting from the command itself.
func claudeBinaryWord(machine pfmconfig.Config) string {
	return binaryWord(machine.Claude.Binary, pfmengine.MustLookup(pfmengine.Claude).Binary, false)
}

// codexBinaryWord is the raw executable word codexCommandWithAccount embeds.
func codexBinaryWord(machine pfmconfig.Config, account int) string {
	return binaryWord(machine.EffectiveCodex(account).Binary, pfmengine.MustLookup(pfmengine.Codex).Binary, false)
}

func agentCommand(
	cache1H bool,
	id, cwd, machineConfigPath string,
	configDir ...string,
) string {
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
	if len(configDir) != 0 && configDir[0] != "" {
		command.WriteString(" --config ")
		command.WriteString(cmdparse.Quote(configDir[0]))
	}
	return command.String()
}

// onChatServer puts the plan's run on a fresh server the executor creates
// detached through the one chat-server creator (spawn.TmuxSpawner.NewSession),
// born with the engine's short name as its window, and makes the eval line
// the attach to it. The line never creates a server itself: an attached
// `tmux new-session` there was a creator with no title policy and a window
// its pane command renamed.
func onChatServer(plan Plan, request Request, machine pfmconfig.Config, engine pfmengine.ID) Plan {
	titles := machine.Tmux.Titles
	plan.ChatServer = &ChatServer{
		Socket: request.FreshSocket,
		CWD:    request.Row.CWD,
		Window: pfmengine.MustLookup(engine).Short,
		Run:    plan.Run,
		Titles: &titles,
	}
	plan.Line = AttachLine(request.FreshSocket, request.FreshSocket)
	return plan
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

func liveTarget(row compose.Row) string {
	if row.Kind == compose.LiveCodex {
		if row.SessionName != "" && row.WindowName != "" {
			return row.SessionName + ":" + row.WindowName
		}
	}
	if row.SessionName != "" {
		return row.SessionName
	}
	return row.Socket
}
