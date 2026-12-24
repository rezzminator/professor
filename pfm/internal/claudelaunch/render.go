package claudelaunch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"uuid"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/naming"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

type Purpose int

const (
	PurposeInteractive Purpose = iota
	PurposeResume
	PurposeLauncher
	PurposeQuery
)

type Request struct {
	Purpose                              Purpose
	Home                                 string
	Account                              int
	ConfigDir, Binary, SessionID, Resume string
	Fork                                 bool
	Name                                 string
	RemoteControlName                    string
	Cache1H                              *bool
	Model, Effort, PromptFile            string
	Args                                 []string
	// Envs are the layered envs, machine then project (workbench.Persona.Envs).
	Envs     map[string]string
	Settings map[string]any // the layered claude.settings, machine then project (workbench.Persona.ClaudeSettings)
	// Runner resolves bash for CLAUDE_CODE_SHELL and runs the login shell; nil is the real runner
	// behind the process's login PATH cache, a non-nil one (a test's) bypasses that cache.
	Runner deps.Runner
}

type Launch struct {
	Unset, Env []string
	// Wrapper is the argv words that run in front of Binary: the cost launcher that arms the
	// per-launch cost sink and then execs Binary, keeping the pid. Empty when the launch carries
	// no cost ledger.
	Wrapper   []string
	Binary    string
	Argv      []string
	Cache1H   bool
	SessionID string
	// LoginPATH is the login-shell folders Env's PATH adds to pfm's own PATH (none under a persona
	// PATH): a pane shell's command adds them to that shell's own PATH (PaneEnv).
	LoginPATH []string
}

// CheckConfigDir refuses an account dir Claude would create itself or one
// InspectConfigDir does not accept; a link resolving outside the store passes.
func CheckConfigDir(account int, dir string) error {
	prefix := ""
	if account > 0 {
		prefix = fmt.Sprintf("account %d: ", account)
	}
	home, err := paths.Home()
	if err != nil {
		return fmt.Errorf("%sinspect %s: %w", prefix, dir, err)
	}
	inspected := InspectConfigDir(ClaudeStore(home), dir)
	switch inspected.State {
	case ConfigDirMissing:
		return fmt.Errorf("%s%s does not exist — run pfm install", prefix, dir)
	case ConfigDirUnreadable:
		return fmt.Errorf("%sinspect %s: %w", prefix, dir, inspected.Err)
	case ConfigDirNotDir:
		return fmt.Errorf("%s%s is not a real directory — run pfm doctor", prefix, dir)
	case ConfigDirStore:
		return fmt.Errorf("%s%s resolves to the Claude store — run pfm doctor", prefix, dir)
	}
	return nil
}

// SessionArgs is the one spelling of Claude's session words: `--session-id S`,
// `--resume R`, `--fork-session`, each only when set, in that order. Render and
// the restored-seat recipe both call it.
func SessionArgs(sessionID, resume string, fork bool) []string {
	var words []string
	if sessionID != "" {
		words = append(words, flagSessionID, sessionID)
	}
	if resume != "" {
		words = append(words, flagResume, resume)
	}
	if fork {
		words = append(words, flagForkSession)
	}
	return words
}

func Render(request Request, machine pfmconfig.Config) (Launch, error) {
	prefs := machine.EffectiveClaude(request.Account)
	result := Launch{Unset: Hygiene(), Binary: prefs.Binary, Cache1H: prefs.Cache1H, SessionID: request.SessionID}
	if request.Purpose == PurposeQuery {
		// A query child is never the chat bound to the parent's Herdr pane.
		result.Unset = append(result.Unset, herdr.Env()...)
	}
	if request.Binary != "" {
		result.Binary = request.Binary
	}
	if result.Binary == "" {
		result.Binary = pfmengine.MustLookup(pfmengine.Claude).Binary
	}
	if request.Cache1H != nil {
		result.Cache1H = *request.Cache1H
	}
	if result.SessionID == "" {
		result.SessionID = request.Resume
	}
	// settingsDir is the store whose settings.json the launched Claude reads.
	settingsDir := ""
	if account, found := machine.AccountByID(request.Account); found {
		dir := account.ConfigDir
		if request.ConfigDir != "" {
			dir = request.ConfigDir
		}
		if err := CheckConfigDir(request.Account, dir); err != nil {
			return Launch{}, err
		}
		result.Env = []string{configDirEnv + "=" + dir}
		settingsDir = dir
	} else if request.Account == 0 && request.ConfigDir != "" {
		if err := CheckConfigDir(request.Account, request.ConfigDir); err != nil {
			return Launch{}, err
		}
		result.Env = []string{configDirEnv + "=" + request.ConfigDir}
		settingsDir = request.ConfigDir
	} else if request.Account != 0 && len(machine.Accounts) > 0 {
		return Launch{}, fmt.Errorf("account %d is not in the configured roster", request.Account)
	}
	result.Env = append(result.Env, envCacheLiveControlMainTTL+"="+promptCacheTTL(result.Cache1H))
	shellEnv, loginPATH := requestShellEnv(request)
	result.Env, result.LoginPATH = append(result.Env, shellEnv...), loginPATH
	costLedgerPlan(request, prefs.CostLedger, &result)
	result.Argv = append(result.Argv, SessionArgs(request.SessionID, request.Resume, request.Fork)...)
	if name := naming.LaunchName(request.Name); name != "" && !argsName(request.Args) && !resumesInPlace(request) {
		result.Argv = append(result.Argv, flagName, name)
	}
	// request.Settings is the persona's machine-then-project layer, the account's overlay laid last; a
	// launch no persona read carries the machine's claude.settings under the account's (EffectiveClaude).
	layered := request.Settings
	if layered == nil {
		layered = prefs.Settings
	} else if overlay := machine.AccountClaudeSettings(request.Account); overlay != nil {
		var err error
		if layered, err = pfmconfig.LayerClaudeSettings(layered, overlay); err != nil {
			return Launch{}, fmt.Errorf("account %d claude.settings: %w", request.Account, err)
		}
	}
	settings := settingsFor(request, prefs, noFlicker(request, settingsDir, withCallerTUI(request.Args, layered)))
	args, payload, err := settingsArgv(request.Args, layered, settings)
	if err != nil {
		return Launch{}, err
	}
	result.Argv = append(append(result.Argv, args...), flagSettings, payload)
	if request.Purpose != PurposeQuery {
		encoded, err := renderMCPPayload(request.Home, machine)
		if err != nil {
			return Launch{}, err
		}
		if encoded != nil {
			// The payload rides a private file, never argv: a third-party
			// entry's env and headers would show in ps and /proc/{pid}/cmdline.
			path, err := writeMCPFile(request.Home, encoded)
			if err != nil {
				return Launch{}, fmt.Errorf("render --mcp-config: %w", err)
			}
			result.Argv = append(result.Argv, flagMCPConfig, path)
		}
		if request.Model != "" && !argsPersonaFlag(request.Args, flagModel) {
			result.Argv = append(result.Argv, flagModel, request.Model)
		}
		if request.Effort != "" && !argsPersonaFlag(request.Args, flagEffort) {
			result.Argv = append(result.Argv, flagEffort, request.Effort)
		}
		// A role seat's file is its constitution whatever the mode; the
		// composed prompt stands in for it only under professor.
		// A file it cannot carry omits the flag; PromptWarning says why.
		if prompt, _ := wantedPromptFile(request, prefs); prompt != "" {
			result.Argv = append(result.Argv, flagPromptFile, prompt)
		}
		if request.Purpose != PurposeLauncher {
			switch prefs.PermissionMode {
			case pfmconfig.PermissionBypass:
				result.Argv = append(result.Argv, flagAllowBypass, flagBypass)
			case pfmconfig.PermissionAuto:
				// Auto mode first; the allow flag keeps bypass one shift+tab away.
				result.Argv = append(result.Argv, flagAllowBypass, flagPermissionMode, permissionModeAuto)
			}
		}
	}
	result.Argv = RefreshRemoteControl(
		result.Argv,
		prefs.RemoteControl && request.Purpose != PurposeQuery,
		cmp.Or(request.RemoteControlName, request.Name),
	)
	result.Env = WithEnvs(request.Envs, result.Env)
	return result, nil
}

// noFlicker reports whether a seat's launch carries envNoFlicker: an
// interactive seat that runs fullscreen (WantsFullscreen) under claude, its
// layered claude.settings. A
// settings file that cannot be judged never blocks the launch: the failure is
// logged with its path and the seat launches without the knob.
func noFlicker(request Request, settingsDir string, claude map[string]any) bool {
	if request.Purpose == PurposeQuery {
		return false
	}
	wants, err := WantsFullscreen(settingsDir, claude)
	if err != nil {
		obs.Logger(context.Background()).Warn(
			"claudelaunch: fullscreen settings unreadable; launching without "+envNoFlicker,
			obs.FieldErr, err.Error(),
		)
		return false
	}
	return wants
}

const (
	cacheTTL1H = "1h"
	cacheTTL5M = "5m"
)

// promptCacheTTL is the main chat's starting prompt-cache TTL word, handed to
// the cache-live-control plugin as CACHE_LIVE_CONTROL_MAIN_TTL. The plugin sets
// Claude Code's own TTL variables and owns every TTL, main chat and sub-agents,
// from then on; pfm writes no Claude Code TTL variable itself. Render carries
// the handoff in the process environment, never the settings env block: Claude
// Code re-applies that block on every settings-file reload, which would re-hand
// the plugin a handoff it already consumed. RenderHeadless keeps it in its
// settings, since a -p run takes no /cache.
func promptCacheTTL(cache1h bool) string {
	if cache1h {
		return cacheTTL1H
	}
	return cacheTTL5M
}

func settingsFor(request Request, prefs pfmconfig.ClaudePrefs, fullscreen bool) map[string]any {
	settings, env := defaultSettings()
	if fullscreen {
		env[envNoFlicker] = "1"
	}
	if request.Purpose != PurposeQuery && prefs.SystemPrompt == pfmconfig.SystemPromptLean {
		env[envSimplePrompt] = "1"
	}
	settings["env"] = env
	if theme, _ := themeForLaunch(prefs.Theme); theme != "" {
		settings[knobTheme] = theme
	}
	if request.Purpose != PurposeQuery {
		settings[knobHooks] = hookSettings(HookTemplates(request.Home))
		settings[knobStatusLine] = map[string]any{
			typeWord: commandWord, commandWord: statusLineFor(prefs, request.Home), "padding": 0,
			"refreshInterval": 5, "hideVimModeIndicator": true,
		}
	}
	return settings
}

func hookSettings(templates []Hook) map[string]any {
	events := map[string]any{}
	groups := map[string]map[string]map[string]any{}
	for _, hook := range templates {
		if groups[hook.Event] == nil {
			groups[hook.Event] = map[string]map[string]any{}
		}
		group := groups[hook.Event][hook.Matcher]
		if group == nil {
			group = map[string]any{knobHooks: []any{}}
			if hook.Matcher != "" {
				group["matcher"] = hook.Matcher
			}
			groups[hook.Event][hook.Matcher] = group
		}
		command := map[string]any{typeWord: commandWord, commandWord: hook.Command}
		if hook.Async {
			command["async"] = true
		}
		group[knobHooks] = append(group[knobHooks].([]any), command)
	}
	for event, byMatcher := range groups {
		// Keep registration order within each event, including distinct matchers.
		seen := map[string]bool{}
		var ordered []any
		for _, hook := range templates {
			if hook.Event == event && !seen[hook.Matcher] {
				ordered = append(ordered, byMatcher[hook.Matcher])
				seen[hook.Matcher] = true
			}
		}
		events[event] = ordered
	}
	return events
}

// mcpConfig combines third-party entries with the professor registration
// when the chat family is enabled.
func mcpConfig(home string, machine pfmconfig.Config) map[string]any {
	servers := make(map[string]any, len(machine.MCP.ThirdParty)+1)
	for name, entry := range machine.MCP.ThirdParty {
		servers[name] = entry
	}
	for _, family := range []string{pfmconfig.MCPServerChat} {
		if !machine.MCPServers[family].Enabled {
			continue
		}
		command := installedPfm(home)
		args := []string{knobMCP, "serve", "--stdio", "--family", family}
		servers[pfmconfig.MCPRegistrationName(family)] = map[string]any{
			typeWord:    "stdio",
			commandWord: command,
			"args":      args,
		}
	}
	if len(servers) == 0 {
		return nil
	}
	return servers
}

// wantedPromptFile is the system prompt file a launch should carry and the
// reason it cannot: path is the file when it exists, why is set when a launch
// that should carry a file has none. A caller that states --system-prompt-file
// itself, a query, and a mode that asks for no composed prompt want nothing.
func wantedPromptFile(request Request, prefs pfmconfig.ClaudePrefs) (path, why string) {
	if request.Purpose == PurposeQuery || argsPersonaFlag(request.Args, flagPromptFile) {
		return "", ""
	}
	path = request.PromptFile
	if path == "" {
		if PromptMode(request.Home, prefs) != pfmconfig.SystemPromptProfessor {
			return "", ""
		}
		var err error
		if path, err = PromptFile(request.Home); err != nil {
			return "", fmt.Sprintf("the composed fleet prompt cannot be located: %v", err)
		}
	}
	info, err := os.Stat(path)
	switch {
	case err != nil:
		return "", fmt.Sprintf("the system prompt file %s cannot be read: %v", path, err)
	case info.IsDir():
		return "", fmt.Sprintf("the system prompt file %s is a directory", path)
	}
	return path, ""
}

// lostPromptWarning is the verdict for prefs already resolved to the account.
//
// A caller that states --system-prompt has replaced the prompt on purpose, so
// it is never told it lost the file; the argv still carries whatever Render
// places by wantedPromptFile, since prompt precedence is not decided here.
func lostPromptWarning(request Request, prefs pfmconfig.ClaudePrefs) string {
	_, why := wantedPromptFile(request, prefs)
	if why == "" || argsPersonaFlag(request.Args, flagSystemPrompt) {
		return ""
	}
	return "Claude started WITHOUT its system prompt file: " + why + " — fix the cause, then reload the chat"
}

// PromptWarning is the one verdict on a launch that should carry a system
// prompt file and does not, empty when it carries one or wants none. It judges
// with wantedPromptFile, the rule Render places the flag by, so a surface that
// starts the chat tells the starter exactly when the flag was dropped.
func PromptWarning(request Request, machine pfmconfig.Config) string {
	return lostPromptWarning(request, machine.EffectiveClaude(request.Account))
}

// PromptMode is the claude.systemPrompt mode a launch from home runs under,
// one of the pfmconfig.SystemPrompt* values: an empty mode is production, and
// the shipped default professor applies only where a Professor clone is
// recorded, since the fleet prompt is built in the clone. With none recorded
// a default professor is production, so a binary-only host launches without
// the file and without a warning; an explicit professor stays professor and
// its launches say the file is missing.
func PromptMode(home string, prefs pfmconfig.ClaudePrefs) string {
	switch {
	case prefs.SystemPrompt == "":
		return pfmconfig.SystemPromptProduction
	case prefs.SystemPrompt == pfmconfig.SystemPromptProfessor && prefs.SystemPromptDefault:
		if _, err := paths.ReadSourceRepoMarker(home); errors.Is(err, paths.ErrNoSourceRepoMarker) {
			return pfmconfig.SystemPromptProduction
		}
	}
	return prefs.SystemPrompt
}

func PromptFile(home string) (string, error) {
	return paths.GeneratedHarnessPrompt(home, pfmengine.Claude)
}

func argsPersonaFlag(args []string, flag string) bool {
	for _, arg := range args {
		if arg == flag || strings.HasPrefix(arg, flag+"=") {
			return true
		}
	}
	return false
}

// NewSessionID is a random version-4 UUID for a fresh Claude session.
func NewSessionID() (string, error) {
	return uuid.NewV4().String(), nil
}
