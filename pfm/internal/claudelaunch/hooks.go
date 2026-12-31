package claudelaunch

import (
	"path/filepath"
	"slices"
	"strings"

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
	// HookEventCommand is the `pfm internal` entry that runs every synchronous
	// job of the event it names in one process (hookentry.HookEvent).
	HookEventCommand = "hook-event"
)

type Hook struct {
	Event, Matcher, Command, Name string
	Async                         bool
}

// HookTemplates is what a launch registers: an async job as its own row, and
// the synchronous jobs of one event as one row whose command runs them all in
// one process, so a tool call pays one process start however many guards judge
// it. An event with a single synchronous job keeps that job's own row.
func HookTemplates(home string) []Hook {
	jobs := HookJobs(home)
	synchronous := map[string][]Hook{}
	for _, job := range jobs {
		if !job.Async {
			synchronous[job.Event] = append(synchronous[job.Event], job)
		}
	}
	var rows []Hook
	merged := map[string]bool{}
	for _, job := range jobs {
		group := synchronous[job.Event]
		if job.Async || len(group) == 1 {
			rows = append(rows, job)
			continue
		}
		if merged[job.Event] {
			continue
		}
		merged[job.Event] = true
		rows = append(rows, Hook{
			Event: job.Event, Matcher: unionMatcher(group),
			Command: installedPfm(home) + " internal " + HookEventCommand + " " + job.Event,
			Name:    job.Event,
		})
	}
	return rows
}

// unionMatcher selects whatever any of the jobs selects; a job without a
// matcher selects everything.
func unionMatcher(jobs []Hook) string {
	var words []string
	for _, job := range jobs {
		if job.Matcher == "" {
			return ""
		}
		for word := range strings.SplitSeq(job.Matcher, "|") {
			if !slices.Contains(words, word) {
				words = append(words, word)
			}
		}
	}
	return strings.Join(words, "|")
}

// Selects reports whether the hook's matcher, a list of exact words, takes the
// value Claude Code matches its event on.
func (hook Hook) Selects(value string) bool {
	return hook.Matcher == "" || slices.Contains(strings.Split(hook.Matcher, "|"), value)
}

func installedPfm(home string) string { return filepath.Join(home, ".local", "bin", "pfm") }

// HookJobs is every pfm hook, one row per job with the command that runs it
// alone. A chat opened before the merged rows still calls those commands, and
// Codex's hooks.json carries resume-unkill's.
func HookJobs(home string) []Hook {
	binary := installedPfm(home)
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
		// Async, as the turn's state flips are: a stalled Herdr server holds the report up to
		// herdr.ReportDeadline (3 s), and a turn's end never waits on it.
		{Event: "Stop", Command: herdrCommand(binary, herdr.EventIdle), Name: "herdr-idle", Async: true},
		{Event: "SubagentStart", Command: herdrCommand(binary, herdr.EventAgentStart), Name: "herdr-agent-start"},
		{
			// The agent's start stays synchronous: it is counted before its stop can be.
			Event:   "SubagentStop",
			Command: herdrCommand(binary, herdr.EventAgentStop),
			Name:    "herdr-agent-stop",
			Async:   true,
		},
		{Event: "SessionEnd", Command: herdrCommand(binary, herdr.EventEnd), Name: "herdr-end"},
	}
}

// herdrCommand is the Claude row of the Herdr reporter hook; every account
// gets it from the launch-time settings, with no hand edit of settings.json.
func herdrCommand(binary string, event herdr.Event) string {
	return herdr.HookCommand(binary, pfmengine.Claude, event)
}

// StatusLineCommand is pfm's own status line, the one an unset claude.statusLine runs. It names pfm
// itself: every chat runs it every few seconds, and a script between costs a second shell each time.
func StatusLineCommand(home string) string {
	return filepath.Join(home, ".local", "bin", "pfm") + " internal statusline"
}

// OwnStatusLine reports whether command is pfm's own status line, as launches name it now or named it
// before, through the pfm-statusline script.
func OwnStatusLine(command, home string) bool {
	if command == StatusLineCommand(home) {
		return true
	}
	root, script := strings.CutSuffix(command, "/.local/bin/pfm-statusline")
	variable := strings.HasPrefix(root, "$") && !strings.ContainsAny(root, " /") // the home as a shell variable
	return script && (root == home || root == "~" || variable)
}

// statusLineFor is the command a launch's statusLine runs: claude.statusLine verbatim when it names a
// command of the user's, as claude.binary is, else pfm's own.
func statusLineFor(prefs pfmconfig.ClaudePrefs, home string) string {
	if prefs.StatusLine == "" || OwnStatusLine(prefs.StatusLine, home) {
		return StatusLineCommand(home)
	}
	return prefs.StatusLine
}
