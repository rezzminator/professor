package mockengine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/cmdparse"
)

// pfm registers hooks through internal/claudelaunch/hooks.go HookTemplates.
// A project may also register Stop, which the mock fires at every turn end.
const (
	hookSessionStart     = "SessionStart"
	hookUserPromptSubmit = "UserPromptSubmit"
	hookPreToolUse       = "PreToolUse"
	hookPostToolUse      = "PostToolUse"
	hookSessionEnd       = "SessionEnd"
	hookStop             = "Stop"
	// hookStopFailure fires in place of Stop for a turn the model server refused.
	hookStopFailure = "StopFailure"
	// hookPermissionRequest fires as Claude Code opens a tool's permission dialog.
	hookPermissionRequest = "PermissionRequest"
)

// hookTimeout bounds a handler that never answers; a real engine's default is
// longer, but a test hook that hangs must fail the test, not stall it.
const hookTimeout = 30 * time.Second

// hookEntry is one `{"matcher": …, "hooks": [{"type":"command","command": …}]}`
// row of settings.json / --settings (internal/claudelaunch/render.go hookSettings).
type hookEntry struct {
	matcher  *regexp.Regexp
	handlers []hookHandler
	timeout  time.Duration
}

type hookHandler struct {
	command string
	async   bool
}

// hookSet is every registered hook keyed by event.
type hookSet map[string][]hookEntry

func (set hookSet) merge(project hookSet) {
	for event, entries := range project {
		set[event] = append(set[event], entries...)
	}
}

// hookPayload carries the session identity and the event's prompt or tool.
type hookPayload struct {
	SessionID      string          `json:"session_id"`
	TranscriptPath string          `json:"transcript_path"`
	CWD            string          `json:"cwd"`
	PermissionMode string          `json:"permission_mode"`
	Event          string          `json:"hook_event_name"`
	Source         string          `json:"source,omitempty"`
	Reason         string          `json:"reason,omitempty"`
	Prompt         string          `json:"prompt,omitempty"`
	ToolName       string          `json:"tool_name,omitempty"`
	ToolInput      json.RawMessage `json:"tool_input,omitempty"`
	ToolUseID      string          `json:"tool_use_id,omitempty"`
	ToolResponse   json.RawMessage `json:"tool_response,omitempty"`
	DurationMS     *int64          `json:"duration_ms,omitempty"`
	LastAnswer     string          `json:"last_assistant_message,omitempty"`
	Error          string          `json:"error,omitempty"`
	StopHookActive *bool           `json:"stop_hook_active,omitempty"` // on Stop alone
}

func (session *claudeSession) payload(event string) hookPayload {
	return hookPayload{
		SessionID: session.sessionID, TranscriptPath: session.transcript, CWD: session.proc.cwd,
		PermissionMode: "bypassPermissions", Event: event,
	}
}

func (session *claudeSession) fire(event, subject string, payload hookPayload) ([]hookAnswer, error) {
	if session.proc.script.Quiet || session.job != nil {
		return nil, nil
	}
	proc, ctx := session.proc, hookContext(session.proc.ctx, event)
	return session.hooks.fire(ctx, proc.clock(), event, subject, payload, proc.cwd, session.environ, proc.stderr)
}

// foldContext writes a meta user record every pfm transcript reader skips.
func (session *claudeSession) foldContext(answer *hookAnswer) error {
	reminder := answer.Specific.AdditionalContext
	if reminder == "" {
		return nil
	}
	return session.write(session.userRecord("<system-reminder>\n"+reminder+"\n</system-reminder>", true))
}

func (session *claudeSession) prompt(text string) (string, error) {
	payload := session.payload(hookUserPromptSubmit)
	payload.Prompt = text
	answers, err := session.fire(hookUserPromptSubmit, "", payload)
	if err != nil {
		return "", err
	}
	for index := range answers {
		if blocked, reason := answers[index].blocks(); blocked {
			return reason, nil
		}
		if err := session.foldContext(&answers[index]); err != nil {
			return "", err
		}
	}
	// Queued only once no handler refused the prompt: a refused prompt's context never reaches the model.
	for index := range answers {
		session.proc.queueMail(answers[index].Specific.AdditionalContext)
	}
	return "", nil
}

// hookAnswer is what a handler said back: its exit code, stderr, and the JSON
// decision on stdout when it printed one.
type hookAnswer struct {
	exitCode int
	stderr   string
	Decision string `json:"decision"`
	Reason   string `json:"reason"`
	Specific struct {
		Event                    string `json:"hookEventName"`
		AdditionalContext        string `json:"additionalContext"`
		PermissionDecision       string `json:"permissionDecision"`
		PermissionDecisionReason string `json:"permissionDecisionReason"`
	} `json:"hookSpecificOutput"`
	SystemMessage string `json:"systemMessage"`
}

// hookDocument is the settings.json / hooks.json subset the mock reads.
type hookDocument struct {
	Hooks map[string][]struct {
		Matcher string `json:"matcher"`
		Hooks   []struct {
			Type    string   `json:"type"`
			Command string   `json:"command"`
			Args    []string `json:"args,omitempty"`
			Timeout float64  `json:"timeout"`
			Async   bool     `json:"async"`
		} `json:"hooks"`
	} `json:"hooks"`
	StatusLine struct {
		Type            string  `json:"type"`
		Command         string  `json:"command"`
		RefreshInterval float64 `json:"refreshInterval"`
	} `json:"statusLine"`
}

// loadHookDocument reads a settings.json. A missing file is an
// empty registration; a present file that does not parse is an error.
func loadHookDocument(path string) (hookSet, statusLineSetting, error) {
	content, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return hookSet{}, statusLineSetting{}, nil
	}
	if err != nil {
		return nil, statusLineSetting{}, fmt.Errorf("read %s: %w", path, err)
	}
	return decodeHookDocument(content, path)
}

func decodeHookDocument(content []byte, source string) (hookSet, statusLineSetting, error) {
	var document hookDocument
	if err := json.Unmarshal(content, &document); err != nil {
		return nil, statusLineSetting{}, fmt.Errorf("decode %s: %w", source, err)
	}
	set := hookSet{}
	for event, entries := range document.Hooks {
		for _, raw := range entries {
			entry := hookEntry{timeout: hookTimeout}
			if raw.Matcher != "" && raw.Matcher != "*" {
				pattern, err := regexp.Compile(raw.Matcher)
				if err != nil {
					return nil, statusLineSetting{}, fmt.Errorf(
						"%s: %s matcher %q: %w", source, event, raw.Matcher, err,
					)
				}
				entry.matcher = pattern
			}
			for _, handler := range raw.Hooks {
				if handler.Type != "command" || handler.Command == "" {
					continue
				}
				command := handler.Command
				if len(handler.Args) > 0 { // with args the command is a program, not a shell line
					command = cmdparse.Quote(command)
					for _, argument := range handler.Args {
						command += " " + cmdparse.Quote(argument)
					}
				}
				entry.handlers = append(entry.handlers, hookHandler{command: command, async: handler.Async})
				if handler.Timeout > 0 {
					entry.timeout = time.Duration(handler.Timeout * float64(time.Second))
				}
			}
			if len(entry.handlers) > 0 {
				set[event] = append(set[event], entry)
			}
		}
	}
	var status statusLineSetting
	if document.StatusLine.Type == "command" && document.StatusLine.Command != "" {
		status = statusLineSetting{
			command: document.StatusLine.Command,
			refresh: time.Duration(document.StatusLine.RefreshInterval * float64(time.Second)),
		}
	}
	return set, status, nil
}

// loadClaudeHooks applies Claude's account, project and launch settings layers.
func loadClaudeHooks(configDir, cwd, settings string) (hookSet, statusLineSetting, error) {
	hooks, status, err := loadHookDocument(filepath.Join(configDir, "settings.json"))
	if err != nil {
		return nil, statusLineSetting{}, err
	}
	project, projectStatus, err := loadHookDocument(filepath.Join(cwd, ".claude", "settings.json"))
	if err != nil {
		return nil, statusLineSetting{}, err
	}
	hooks.merge(project)
	if projectStatus.command != "" {
		status = projectStatus
	}
	if settings == "" {
		return hooks, status, nil
	}
	value := strings.TrimSpace(settings)
	var inline hookSet
	var inlineStatus statusLineSetting
	if strings.HasPrefix(value, "{") {
		inline, inlineStatus, err = decodeHookDocument([]byte(settings), flagSettings)
	} else {
		content, readErr := os.ReadFile(settings)
		if readErr != nil {
			return nil, statusLineSetting{}, fmt.Errorf("read %s %s: %w", flagSettings, settings, readErr)
		}
		inline, inlineStatus, err = decodeHookDocument(content, flagSettings+" "+settings)
	}
	if err != nil {
		return nil, statusLineSetting{}, err
	}
	hooks.merge(inline)
	if inlineStatus.command != "" {
		status = inlineStatus
	}
	return hooks, status, nil
}

// fire runs every handler registered for event whose matcher accepts subject
// (the tool name for PreToolUse, "" elsewhere), feeding each the payload on
// stdin, and returns their answers in registration order. A handler that
// cannot be started is an error; one that exits non-zero is an answer whose
// exit code the caller interprets (2 blocks, the rest are noise).
func (set hookSet) fire(
	ctx context.Context,
	clk clock.Clock,
	event, subject string,
	payload any,
	cwd string,
	environ []string,
	warnings io.Writer,
) ([]hookAnswer, error) {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("encode %s payload: %w", event, err)
	}
	answers := make([]hookAnswer, 0)
	seen := map[string]bool{}
	var failures error
	for _, entry := range set[event] {
		if entry.matcher != nil && !entry.matcher.MatchString(subject) {
			continue
		}
		for _, handler := range entry.handlers {
			if seen[handler.command] {
				continue
			}
			seen[handler.command] = true
			answer, err := runHookCommand(ctx, clk, handler.command, encoded, cwd, environ, entry.timeout)
			if err != nil {
				failure := fmt.Errorf("%s hook %q: %w", event, handler.command, err)
				if handler.async {
					// Real Claude runs an async handler in the background and
					// ignores its outcome: the failure is reported, never fatal.
					warn(warnings, "async %v", failure)
					continue
				}
				if event != hookStop {
					return answers, failure
				}
				failures = errors.Join(failures, failure)
				continue
			}
			if !handler.async {
				answers = append(answers, answer)
			}
		}
	}
	return answers, failures
}

// denies reports whether a PreToolUse answer refuses the tool, and why.
func (answer hookAnswer) denies() (bool, string) {
	if answer.Specific.PermissionDecision == "deny" {
		return true, answer.Specific.PermissionDecisionReason
	}
	if answer.exitCode == 2 {
		return true, answer.stderr
	}
	return false, ""
}

// warn writes a non-fatal complaint to the engine's stderr.
func warn(stderr io.Writer, format string, values ...any) {
	fmt.Fprintf(stderr, "mock-engine: "+format+"\n", values...)
}

// mergePluginHooks adds the hooks/hooks.json of every plugin in roots.
func (set hookSet) mergePluginHooks(roots []string) error {
	for _, root := range roots {
		path := filepath.Join(root, "hooks", "hooks.json")
		content, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("read %s: %w", path, err)
		}
		hooks, _, err := decodeHookDocument([]byte(strings.ReplaceAll(string(content), pluginRootToken, root)), path)
		if err != nil {
			return err
		}
		set.merge(hooks)
	}
	return nil
}
