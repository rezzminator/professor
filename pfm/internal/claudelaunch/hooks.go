package claudelaunch

import (
	"path/filepath"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/herdr"
)

const (
	HookEventUserPromptSubmit = "UserPromptSubmit"
	HookRRDirMatcher          = "rr|rr-pro|rr-pro-max"
	// HookHerdrNotificationMatcher selects the Notification types the Herdr
	// reporter maps (blocked on a permission or elicitation dialog or a
	// plugin_notification, a plugin's $.ui.notify such as a picker answering
	// AskUserQuestion itself; idle on idle_prompt); every other notification
	// spawns nothing.
	HookHerdrNotificationMatcher = "permission_prompt|elicitation_dialog|idle_prompt|plugin_notification"
	// HookResumeMatcher selects the SessionStart source Claude reports for
	// --resume, --continue and the in-app /resume.
	HookResumeMatcher = "resume"
	// HookPcmGuardMatcher selects every tool that writes a file: the edit
	// tools by their path, Bash by its parsed command.
	HookPcmGuardMatcher = "Edit|Write|MultiEdit|NotebookEdit|Bash"
	hookEventPreToolUse = "PreToolUse"
)

type Hook struct {
	Event, Matcher, Command, Name string
	Async                         bool
}

func HookTemplates(home string) []Hook {
	binary := filepath.Join(home, ".local", "bin", "pfm")
	return []Hook{
		{Event: "SessionStart", Command: binary + " internal launcher-repair", Name: "launcher-repair"},
		{
			Event:   "SessionStart",
			Matcher: HookResumeMatcher,
			Command: binary + " internal resume-unkill",
			Name:    "resume-unkill",
		},
		{Event: HookEventUserPromptSubmit, Command: binary + " usage-hook", Name: "usage"},
		{Event: "SessionEnd", Command: binary + " internal clear-kill", Name: "clear-kill"},
		{Event: "SessionStart", Matcher: "clear", Command: binary + " internal clear-name", Name: "clear-name-start"},
		{Event: HookEventUserPromptSubmit, Command: binary + " internal clear-name", Name: "clear-name-prompt"},
		{Event: hookEventPreToolUse, Matcher: "Bash", Command: binary + " internal git-guard", Name: "git-guard"},
		{Event: hookEventPreToolUse, Matcher: "Bash", Command: binary + " internal store-guard", Name: "store-guard"},
		// orchestrator-wait judges only the agent types its door names
		// (hookentry/orchestrator_wait.go): a plugin agent's frontmatter hooks
		// never load, so the launch carries it for every loop.
		{
			Event:   hookEventPreToolUse,
			Matcher: "Bash",
			Command: binary + " internal orchestrator-wait",
			Name:    "orchestrator-wait",
		},
		{
			Event:   hookEventPreToolUse,
			Matcher: HookPcmGuardMatcher,
			Command: binary + " internal pcm-guard",
			Name:    "pcm-guard",
		},
		{Event: "SubagentStart", Matcher: HookRRDirMatcher, Command: binary + " internal rr-dir", Name: "rr-dir"},
		{Event: HookEventUserPromptSubmit, Command: binary + " internal epic-inject", Name: "epic-inject"},
		{Event: HookEventUserPromptSubmit, Command: binary + " internal command-intercept", Name: "command-intercept"},
		{Event: HookEventUserPromptSubmit, Command: binary + " internal exit-intercept", Name: "exit-intercept"},
		{Event: "SessionStart", Command: herdrCommand(binary, herdr.EventStart), Name: "herdr-start"},
		{
			Event:   HookEventUserPromptSubmit,
			Command: herdrCommand(binary, herdr.EventWorking),
			Name:    "herdr-working-prompt",
			Async:   true,
		},
		{
			Event:   "PostToolUse",
			Command: herdrCommand(binary, herdr.EventWorking),
			Name:    "herdr-working-tool",
			Async:   true,
		},
		{
			// The tool a permission dialog asked about can fail once approved: its
			// failure leaves the block as its success does (hookentry/herdr_hold.go).
			Event:   "PostToolUseFailure",
			Command: herdrCommand(binary, herdr.EventWorking),
			Name:    "herdr-working-tool-failure",
			Async:   true,
		},
		{
			Event:   "PermissionRequest",
			Command: herdrCommand(binary, herdr.EventBlocked),
			Name:    "herdr-blocked",
			Async:   true,
		},
		{
			Event:   "Notification",
			Matcher: HookHerdrNotificationMatcher,
			Command: herdrCommand(binary, herdr.EventNotification),
			Name:    "herdr-notification",
			Async:   true,
		},
		{Event: "Stop", Command: herdrCommand(binary, herdr.EventIdle), Name: "herdr-idle"},
		{Event: "SubagentStart", Command: herdrCommand(binary, herdr.EventAgentStart), Name: "herdr-agent-start"},
		{Event: "SubagentStop", Command: herdrCommand(binary, herdr.EventAgentStop), Name: "herdr-agent-stop"},
		{Event: "SessionEnd", Command: herdrCommand(binary, herdr.EventEnd), Name: "herdr-end"},
	}
}

// herdrCommand is the Claude row of the Herdr reporter hook; every account
// gets it from the launch-time settings, with no hand edit of settings.json.
func herdrCommand(binary string, event herdr.Event) string {
	return herdr.HookCommand(binary, pfmengine.Claude, event)
}

// StatusLineCommand is pfm's own status line, the one an unset claude.statusLine runs.
func StatusLineCommand(home string) string {
	return filepath.Join(home, ".local", "bin", "pfm-statusline")
}

// statusLineFor is the command a launch's statusLine runs: claude.statusLine verbatim when set, as
// claude.binary is, else pfm's own.
func statusLineFor(prefs pfmconfig.ClaudePrefs, home string) string {
	if prefs.StatusLine != "" {
		return prefs.StatusLine
	}
	return StatusLineCommand(home)
}
