//go:build jail

package mockengine

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/hookentry"
	"github.com/rezzminator/professor/pfm/internal/mockengine/control/controltest"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testwait"
	"github.com/rezzminator/professor/pfm/internal/transcript"
)

func TestClaudePfmsRenderedSettingsRunPlayedHooks(t *testing.T) {
	fix := play(t, Scenario{
		SessionID: fixtureSession,
		Steps:     []Step{{Type: StepToolCall, Tool: "Bash"}, {Type: StepTurn, Reply: "finished"}},
	})
	bin := filepath.Join(fix.home, ".local", "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	commands := filepath.Join(fix.recordDir, "pfm-commands")
	script := "#!/bin/sh\nprintf '%s|%s\\n' \"$*\" \"$(cat)\" >> \"" + commands + "\"\n"
	if err := testjail.WriteExecutable(filepath.Join(bin, "pfm"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := testjail.WriteExecutable(
		filepath.Join(bin, "pfm-statusline"),
		[]byte("#!/bin/sh\nprintf 'rendered status\\n'\n"),
		0o700,
	); err != nil {
		t.Fatal(err)
	}
	launch, err := claudelaunch.Render(
		claudelaunch.Request{Purpose: claudelaunch.PurposeInteractive, Home: fix.home, ConfigDir: fix.configDir},
		config.Config{},
	)
	if err != nil {
		t.Fatal(err)
	}
	session := fix.startTUI("claude", launch.Argv, nil)
	session.see("rendered status")
	session.ask("go", "finished")
	session.quit()
	got := readFile(t, commands)
	seen := map[string]int{}
	for _, line := range lines(got) {
		parts := strings.SplitN(line, "|", 2)
		if len(parts) != 2 {
			t.Fatalf("hook record has no payload: %q", line)
		}
		payload := decode[hookEnvelope](t, parts[1])
		seen[payload.Event+"|"+parts[0]]++
	}
	for _, hook := range claudelaunch.HookTemplates(fix.home) {
		if hook.Event != hookSessionStart && hook.Event != hookUserPromptSubmit &&
			hook.Event != hookPreToolUse && hook.Event != hookPostToolUse &&
			hook.Event != hookStop &&
			hook.Event != hookSessionEnd {
			continue
		}
		if hook.Event == hookPreToolUse && !hook.Selects("Bash") {
			continue
		}
		// A SessionStart matcher selects the start source; this run is a fresh
		// startup, so only unmatched and startup-matched hooks fire.
		if hook.Event == hookSessionStart && hook.Matcher != "" && hook.Matcher != sourceStartup {
			continue
		}
		key := hook.Event + "|" + strings.TrimPrefix(hook.Command, filepath.Join(bin, "pfm")+" ")
		if seen[key] != 1 {
			t.Errorf("%s ran %d times, want 1; records: %q", key, seen[key], got)
		}
	}
}

func TestClaudeFiresTheInstalledHooksAndHonoursTheirAnswers(t *testing.T) {
	fix := play(t, Scenario{SessionID: fixtureSession, Steps: []Step{
		{Type: StepToolCall, Tool: "Agent", Input: json.RawMessage(`{"subagent_type":"Explore","prompt":"look"}`)},
		{Type: StepTurn, Reply: "mapped"},
	}})
	fix.installHooks()
	session := fix.claude("--name", "hooked")

	start := decodeEnvelope(t, fix.waitRecorded("SessionStart", 1)[0])
	transcriptPath := fix.claudeTranscript(fixtureSession)
	if start.Event != "SessionStart" || start.Source != "startup" || start.SessionID != fixtureSession ||
		start.TranscriptPath != transcriptPath || start.CWD != fix.work {
		t.Fatalf("SessionStart payload = %+v", start)
	}

	session.typeLine("map it")
	session.waitFrame("the reply after the denied tool", func(frame string) bool {
		return strings.Contains(frame, "mapped") && !pfmcall.IsBusy(frame)
	})
	submit := decodeEnvelope(t, fix.waitRecorded("UserPromptSubmit", 1)[0])
	if submit.Event != "UserPromptSubmit" || submit.Prompt != "map it" || submit.SessionID != fixtureSession ||
		submit.TranscriptPath != transcriptPath || submit.AgentID != "" {
		t.Fatalf("UserPromptSubmit payload = %+v", submit)
	}
	pre := fix.waitRecorded("PreToolUse", 1)[0]
	if envelope := decodeEnvelope(t, pre); envelope.Event != "PreToolUse" || envelope.ToolName != "Agent" {
		t.Fatalf("PreToolUse payload = %+v", envelope)
	}
	if frame := session.out.frame(); !strings.Contains(frame, "FIXTURE-DENY") {
		t.Fatalf("the deny reason never reached the pane:\n%s", frame)
	}
	entries := parsedEntries(t, transcriptPath)
	if len(entries) < 3 || entries[0].Role != "user" || entries[1].Role != transcript.RoleTool ||
		entries[1].Tool != "Agent" || entries[len(entries)-1].Text != "mapped" {
		t.Fatalf("transcript entries = %+v, want user, tool Agent, assistant mapped", entries)
	}
	if meta := readMeta(t, transcriptPath); meta.HumanPrompts != 1 {
		t.Fatalf("the SessionStart additionalContext counted as a human prompt: %+v", meta)
	}

	session.ask("/pfm:reload --model opus", "reload scheduled")
	reload := fix.waitRecorded("UserPromptSubmit", 2)[1]
	var blocked, blockErr bytes.Buffer
	front := func(_ context.Context, args []string, _, _ io.Writer, _ config.Runtime) int {
		if !slices.Equal(args, []string{"--typed", "--model", "opus"}) {
			t.Errorf("reload front got %q", args)
		}
		return 0
	}
	if code := hookentry.CommandIntercept(
		nil,
		strings.NewReader(reload),
		&blocked,
		&blockErr,
		config.Runtime{},
		front,
		nil,
	); code != 0 ||
		!strings.Contains(blocked.String(), `"decision":"block"`) {
		t.Fatalf(
			"pfm's command-intercept read the payload as exit=%d out=%q err=%q",
			code,
			blocked.String(),
			blockErr.String(),
		)
	}
	if meta := readMeta(t, transcriptPath); meta.HumanPrompts != 1 {
		t.Fatalf("a blocked prompt reached the transcript: %+v", meta)
	}

	session.typeLine("e")
	session.waitFrame("the e prompt answered", func(frame string) bool {
		return strings.Count(session.out.all(), DefaultReply) >= 1 || strings.Contains(frame, DefaultReply)
	})
	exitWord := fix.waitRecorded("UserPromptSubmit", 3)[2]
	killed := false
	kill := func(_ context.Context, args []string, _, _ io.Writer, _ ...config.Runtime) int {
		killed = len(args) == 2 && args[0] == "--self" && args[1] == "--exit"
		return 0
	}
	var quiet, quietErr bytes.Buffer
	if code := hookentry.ExitIntercept(
		strings.NewReader(exitWord),
		&quiet,
		&quietErr,
		config.Runtime{},
		kill,
	); code != 0 ||
		!killed {
		t.Fatalf("pfm's exit-intercept read %q as exit=%d killed=%v", exitWord, code, killed)
	}

	session.quit()
	end := fix.waitRecorded("SessionEnd", 1)[0]
	if envelope := decodeEnvelope(t, end); envelope.Event != "SessionEnd" || envelope.Reason != "prompt_input_exit" {
		t.Fatalf("SessionEnd payload = %+v", envelope)
	}
}

// TestClaudePromptHookErrorStopsTheTurnInsteadOfFallingOpen covers F2: a
// UserPromptSubmit handler that cannot be read must not fall through as if it
// had approved — the pane would otherwise be indistinguishable from a hook
// that ran cleanly.
func TestClaudePromptHookErrorStopsTheTurnInsteadOfFallingOpen(t *testing.T) {
	fix := play(t, Scenario{SessionID: fixtureSession})
	fix.installBrokenHook("UserPromptSubmit")
	session := fix.claude()
	session.typeLine("go")
	session.wantExit(ExitUnpinned) // a broken prompt hook must not fall open
	if !strings.Contains(session.stderr.String(), "prompt hooks") {
		t.Fatalf("stderr = %q, want it to name the failed prompt hooks", session.stderr.String())
	}
}

// TestClaudeToolHookErrorStopsTheTurnInsteadOfFallingOpen covers F2's other
// arm: a PreToolUse handler that cannot be read must not paint the tool as
// having run and been approved.
func TestClaudeToolHookErrorStopsTheTurnInsteadOfFallingOpen(t *testing.T) {
	fix := play(t, Scenario{SessionID: fixtureSession, Steps: []Step{
		{Type: StepToolCall, Tool: "Agent", Input: json.RawMessage(`{}`)},
		{Type: StepTurn, Reply: "unreachable"},
	}})
	fix.installBrokenHook("PreToolUse")
	session := fix.claude()
	session.typeLine("go")
	session.wantExit(ExitUnpinned) // a broken tool hook must not fall open
	if !strings.Contains(session.stderr.String(), "tool Agent") {
		t.Fatalf("stderr = %q, want it to name the failed tool hook", session.stderr.String())
	}
}

func TestRunHookCommandTimeoutDoesNotWaitForOrphan(t *testing.T) {
	dir := t.TempDir()
	fifo := controltest.FIFO(t, filepath.Join(dir, "orphan"))
	started := filepath.Join(dir, "started")
	clk := clock.NewFake(time.Unix(0, 0))
	done := make(chan error, 1)
	// The subshell writes the marker itself, so the marker proves the process that becomes the orphan cat
	// exists: a timeout landing right after it kills the hook's sh, never an sh that had not forked yet.
	command := `( : > "` + started + `"; exec cat "` + fifo + `" ); true`
	go func() {
		_, err := runHookCommand(context.Background(), clk, command, nil, dir, os.Environ(), 200*time.Millisecond)
		done <- err
	}()
	testwait.Until(t, "the hook to start and arm its timeout on the mock's clock", func() (bool, string) {
		_, err := os.Stat(started)
		return err == nil && clk.Pending() == 1, fmt.Sprintf("marker %v, pending %d", err, clk.Pending())
	})
	clk.Advance(200 * time.Millisecond)
	err, _ := testwait.Receive(t, "runHookCommand to return once its timeout passed", done)
	if err == nil || err.Error() != "timed out after 200ms" {
		t.Fatalf("runHookCommand error = %v, want timed out after 200ms", err)
	}
	controltest.Release(t, fifo) // the orphan cat still blocks on the FIFO: it outlived the hook
}

// TestHookShellNamesAMissingShell: with no sh on PATH both hook runners report
// the missing shell before any exec, never a bare-name exec failure later.
func TestHookShellNamesAMissingShell(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	notFound := `sh not found: exec: "sh": executable file not found in $PATH`
	clk := clock.NewFake(time.Unix(0, 0))
	_, hookErr := runHookCommand(context.Background(), clk, "true", nil, t.TempDir(), os.Environ(), time.Second)
	if hookErr == nil || hookErr.Error() != notFound {
		t.Fatalf("runHookCommand error = %v, want %q", hookErr, notFound)
	}
	_, _, lineErr := invokeStatusLine(context.Background(), clk, "true", map[string]string{}, t.TempDir(), os.Environ(),
		time.Second)
	if want := "statusline: " + notFound; lineErr == nil || lineErr.Error() != want {
		t.Fatalf("invokeStatusLine error = %v, want %q", lineErr, want)
	}
}

func TestRunHookCommandReadsAnswerWithoutWaitingForBackgroundChild(t *testing.T) {
	dir := t.TempDir()
	fifo := controltest.FIFO(t, filepath.Join(dir, "child"))
	command := `printf '%s\n' '{"decision":"block","reason":"orphan"}'; cat "` + fifo + `" &`
	type result struct {
		answer hookAnswer
		err    error
	}
	done := make(chan result, 1)
	go func() {
		answer, err := runHookCommand(context.Background(), clock.NewFake(time.Unix(0, 0)), command, nil, dir,
			os.Environ(), 10*time.Second)
		done <- result{answer, err}
	}()
	got, _ := testwait.Receive(t, "runHookCommand to return while its background child still runs", done)
	if got.err != nil {
		t.Fatalf("runHookCommand: %v", got.err)
	}
	if got.answer.Decision != "block" || got.answer.Reason != "orphan" {
		t.Fatalf("runHookCommand answer = %+v, want block with reason orphan", got.answer)
	}
	controltest.Release(t, fifo) // the background cat still blocks on the FIFO: the answer did not wait for it
}

// account and project write one settings layer.
func (fix *fixture) account(hooks map[string]any) {
	fix.t.Helper()
	writeHookSettings(fix.t, filepath.Join(fix.configDir, "settings.json"), hooks)
}

func (fix *fixture) project(hooks map[string]any) {
	fix.t.Helper()
	writeHookSettings(fix.t, filepath.Join(fix.work, ".claude", "settings.json"), hooks)
}

// inline opens claude with hooks as its --settings layer.
func (fix *fixture) inline(hooks map[string]any) *tui {
	fix.t.Helper()
	return fix.open("claude", []string{"--settings", inlineHookSettings(fix.t, hooks, "")})
}

// toolThen plays one tool call and, when reply is set, a turn answering it.
func toolThen(tool, reply string) Scenario {
	scenario := Scenario{SessionID: fixtureSession, Steps: []Step{{Type: StepToolCall, Tool: tool}}}
	if reply != "" {
		scenario.Steps = append(scenario.Steps, Step{Type: StepTurn, Reply: reply})
	}
	return scenario
}

func denyHook(reason string) string {
	return `printf '%s\n' '{"hookSpecificOutput":{"permissionDecision":"deny","permissionDecisionReason":"` +
		reason + `"}}'`
}

func TestClaudeSettingsLayersFireAllPlayedEventsInOrder(t *testing.T) {
	fix := play(t, toolThen("Bash", "finished"))
	order := filepath.Join(fix.recordDir, "settings-order")
	events := []string{
		hookSessionStart, hookUserPromptSubmit, hookPreToolUse, hookPostToolUse, hookStop, hookSessionEnd,
	}
	layer := func(name string) map[string]any {
		hooks := map[string]any{}
		for _, event := range events {
			hooks[event] = commandHook(`printf '%s\n' '` + name + `:` + event + `' >> "` + order + `"`)
		}
		return hooks
	}
	fix.account(layer("account"))
	fix.project(layer("project"))
	session := fix.inline(layer("inline"))
	session.ask("go", "finished")
	session.quit()
	var want []string
	for _, event := range events {
		for _, name := range []string{"account", "project", "inline"} {
			want = append(want, name+":"+event)
		}
	}
	if got := lines(readFile(t, order)); !reflect.DeepEqual(got, want) {
		t.Fatalf("order=%q, want %q", got, want)
	}
}

// TestClaudeSessionStartMatchesItsSource: a SessionStart matcher reads the session's source, as Claude's
// does, so pfm's clear-name-start ("clear") and resume-unkill (resume) handlers run only at their start.
func TestClaudeSessionStartMatchesItsSource(t *testing.T) {
	fix := play(t, Scenario{SessionID: fixtureSession})
	order := filepath.Join(fix.recordDir, "sources")
	var entries []any
	for _, source := range []string{sourceStartup, sourceResume, sourceClear} {
		entries = append(entries, matcherHook(source, `printf '%s\n' '`+source+`' >> "`+order+`"`))
	}
	fix.account(map[string]any{hookSessionStart: entries})
	session := fix.open("claude", nil)
	session.typeLine("/clear")
	session.typeLine("/resume " + fixtureSession)
	session.quit()
	want := []string{sourceStartup, sourceClear, sourceResume}
	if got := lines(readFile(t, order)); !reflect.DeepEqual(got, want) {
		t.Fatalf("SessionStart handlers run = %q, want %q (%s)", got, want, order)
	}
}

func matcherHook(matcher, command string) map[string]any {
	return map[string]any{"matcher": matcher, "hooks": []any{map[string]any{"type": "command", "command": command}}}
}

// handedMail is a message as crosschat hands it over: its text, then the line naming its sender.
func handedMail(reply string) string {
	return `mock-engine: {"type":"turn","reply":"` + reply + `"}` +
		"\n\n— crosschat message from a shell (tester); it has no reply address."
}

// answerTimes is a hook command that gives answer on descriptor to and exits with code, the first times it runs.
func answerTimes(t *testing.T, fix *fixture, answer string, to, code, times int) string {
	t.Helper()
	path, ran := filepath.Join(fix.root, "hook-answer"), filepath.Join(fix.root, "hook-ran")
	writeFile(t, path, answer)
	return fmt.Sprintf(`cat >/dev/null; printf x >> %q; [ "$(wc -c < %q)" -gt %d ] || { cat %q >&%d; exit %d; }`,
		ran, ran, times, path, to, code)
}

// A real engine goes on with what a hook puts before its model: a blocking Stop hook's reason, and the context a
// prompt hook adds. crosschat hands messages over in both, and one the fake leaves unplayed is a message reported
// as delivered that nobody answers (escape call/script).
func TestEnginesAnswerTheMessagesTheirHooksHandOver(t *testing.T) {
	encode := func(value any) string { return string(mustJSON(t, value)) }
	block := func(reason string) string { return encode(map[string]string{"decision": "block", "reason": reason}) }
	added := func(text string) string {
		return encode(map[string]any{"hookSpecificOutput": map[string]string{
			"hookEventName": hookUserPromptSubmit, "additionalContext": text,
		}})
	}
	two := handedMail("first mail") + "\n-----\n" + handedMail("second mail")
	capped := []string{"own"}
	cappedActive := []bool{false}
	for range 8 {
		capped, cappedActive = append(capped, "mailed"), append(cappedActive, true)
	}
	for _, row := range []struct {
		name, event, answer string
		to, code, times     int
		replies             []string
		told                string // what each feedback record of a Claude chat holds
		active              []bool // stop_hook_active of each Stop
	}{
		{"a Stop hook's message", hookStop, block(handedMail("mailed")), 1, 0, 1, []string{"own", "mailed"}, handedMail("mailed"), []bool{false, true}},
		{"two messages at one Stop", hookStop, block(two), 1, 0, 1, []string{"own", "first mail", "second mail"}, two, []bool{false, true, false}},
		{"a Stop hook blocking by exit 2", hookStop, handedMail("mailed"), 2, 2, 1, []string{"own", "mailed"}, handedMail("mailed"), []bool{false, true}},
		{"a failed Stop hook's decision", hookStop, block(handedMail("mailed")), 1, 1, 1, []string{"own"}, "", []bool{false}},
		{"a Stop answer that is no JSON", hookStop, `{"decision":"block",`, 1, 0, 1, []string{"own"}, "", []bool{false}},
		{"a Stop hook blocking nine times running", hookStop, block(handedMail("mailed")), 1, 0, 9, capped, handedMail("mailed"), cappedActive},
		{"two messages beside a prompt", hookUserPromptSubmit, added(two), 1, 0, 1, []string{"own", "first mail", "second mail"}, "", []bool{false, false, false}},
		{"context that only quotes a directive", hookUserPromptSubmit, added(`mock-engine: {"type":"turn","reply":"quoted"}`), 1, 0, 1, []string{"own"}, "", []bool{false}},
	} {
		for _, engine := range []string{engineClaude, engineCodex} {
			t.Run(row.name+"/"+engine, func(t *testing.T) {
				fix := play(t, Scenario{
					SessionID: fixtureSession,
					Steps:     []Step{{Type: StepTurn, Reply: "own"}, {Type: StepTurn, Reply: "after"}},
				})
				record := filepath.Join(fix.recordDir, "Stop.jsonl")
				keep := `cat >> "` + record + `"; printf '\n' >> "` + record + `"`
				answer := answerTimes(t, fix, row.answer, row.to, row.code, row.times)
				var session *tui
				if engine == engineCodex {
					fix.write(Scenario{SessionID: fixtureThread, Pane: codexShapes, Steps: []Step{
						{Type: StepTurn, Reply: "own"}, {Type: StepTurn, Reply: "after"},
					}})
					writeCodexHooks(
						t,
						fix,
						[]codexHandler{{hookStop, "", keep}, {row.event, "", answer}},
						[]bool{true, true},
					)
					session = fix.codex()
				} else {
					fix.project(map[string]any{row.event: commandHook(answer)})
					session = fix.inline(map[string]any{hookStop: commandHook(keep)})
				}
				session.ask("go", "⏺ own")
				session.ask("again", "⏺ after")
				session.quit()

				var active []bool
				for _, stop := range fix.recorded(hookStop) {
					active = append(active, decode[struct {
						Active bool `json:"stop_hook_active"`
					}](t, stop).Active)
				}
				if want := slices.Concat(row.active, []bool{false}); !slices.Equal(active, want) {
					t.Errorf("stop_hook_active of each Stop = %v, want %v (%s)", active, want, record)
				}
				path, parser := fix.claudeTranscript(fixtureSession), string(pfmengine.Claude)
				if engine == engineCodex {
					path, parser = fix.rolloutPath(), string(pfmengine.Codex)
				}
				var got, told []string
				for _, line := range lines(readFile(t, path)) {
					entry, ok := transcript.Parse([]byte(line), parser)
					if feedback, isFeedback := strings.CutPrefix(entry.Text, "Stop hook feedback:\n"); isFeedback {
						told = append(told, feedback)
					} else if ok {
						got = append(got, entry.Role+":"+entry.Text)
					}
				}
				want := []string{"user:go"}
				for _, reply := range row.replies {
					want = append(want, "assistant:"+reply)
				}
				want = append(want, "user:again", "assistant:after")
				if !reflect.DeepEqual(got, want) {
					t.Errorf("chat %s = %q, want %q", path, got, want)
				}
				wantTold := 0 // Codex's is a developer message, which no reader shows
				if engine == engineClaude {
					wantTold = len(
						slices.DeleteFunc(slices.Clone(row.active), func(active bool) bool { return !active }),
					)
				}
				if len(told) != wantTold ||
					slices.ContainsFunc(told, func(text string) bool { return text != row.told }) {
					t.Errorf("Stop hook feedback in %s = %q, want %d times %q", path, told, wantTold, row.told)
				}
			})
		}
	}
}

func TestClaudeSettingsPathStatusPrecedenceMatchersAndDedup(t *testing.T) {
	fix := play(t, Scenario{})
	project := filepath.Join(fix.work, ".claude", "settings.json")
	path := filepath.Join(fix.root, "inline-settings.json")
	order := filepath.Join(fix.recordDir, "matching")
	mark := func(label string) string { return `printf '%s\n' '` + label + `' >> "` + order + `"` }
	write := func(filename, status string, entries ...any) {
		t.Helper()
		writeFile(t, filename, inlineHookSettings(t, map[string]any{hookPreToolUse: entries}, mark(status)))
	}
	shared := mark("once")
	write(filepath.Join(fix.configDir, "settings.json"), "status-account",
		matcherHook("*", shared), matcherHook("", mark("all")), matcherHook("Bash", mark("bash")))
	write(project, "status-project", matcherHook("Bash", mark("project-bash")))
	write(path, "status-inline", matcherHook("*", shared),
		map[string]any{"hooks": []any{map[string]any{"type": "command", "command": mark("omitted")}}})
	set, status, err := loadClaudeHooks(fix.configDir, fix.work, path)
	if err != nil {
		t.Fatal(err)
	}
	if want := (statusLineSetting{command: mark("status-inline"), refresh: 5 * time.Second}); status != want {
		t.Fatalf("status=%+v want %+v", status, want)
	}
	for _, tool := range []string{"Bash", "Write"} {
		if _, err := set.fire(context.Background(), clock.NewFake(time.Unix(0, 0)), hookPreToolUse, tool,
			hookPayload{Event: hookPreToolUse}, fix.work, os.Environ(), io.Discard); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"once", "all", "bash", "project-bash", "omitted", "once", "all", "omitted"}
	if got := lines(readFile(t, order)); !reflect.DeepEqual(got, want) {
		t.Fatalf("matching/dedup=%q want %q", got, want)
	}
	for _, row := range []struct{ name, remove, status string }{
		{name: "project status", status: "status-project"},
		{name: "account status", remove: project, status: "status-account"},
	} {
		if row.remove != "" {
			if err := os.Remove(row.remove); err != nil {
				t.Fatal(err)
			}
		}
		if _, status, err := loadClaudeHooks(
			fix.configDir,
			fix.work,
			"",
		); err != nil ||
			status.command != mark(row.status) {
			t.Fatalf("%s=%+v err=%v", row.name, status, err)
		}
	}
}

func TestClaudeInlineAsyncRunsWithoutApplyingItsAnswer(t *testing.T) {
	fix := play(t, toolThen("Bash", "continued"))
	marker := filepath.Join(fix.recordDir, "async")
	command := `printf 'ran\n' >> "` + marker + `"; printf '%s\n' '{"decision":"block","reason":"async block",` +
		`"hookSpecificOutput":{"permissionDecision":"deny","permissionDecisionReason":"async deny",` +
		`"additionalContext":"async context"}}'`
	async := []any{map[string]any{"hooks": []any{
		map[string]any{"type": "command", "command": command, "async": true},
	}}}
	session := fix.inline(map[string]any{hookUserPromptSubmit: async, hookPreToolUse: async})
	session.ask("go", "continued")
	session.quit()
	if got := readFile(t, marker); got != "ran\nran\n" {
		t.Fatalf("async runs=%q", got)
	}
	transcriptText := readFile(t, fix.claudeTranscript(fixtureSession))
	for _, applied := range []string{"async context", "async deny", "async block"} {
		if strings.Contains(transcriptText, applied) {
			t.Fatalf("async answer %q applied: %s", applied, transcriptText)
		}
	}
}

func TestClaudeInlinePromptBlockAndToolDenial(t *testing.T) {
	t.Run("prompt exits two", func(t *testing.T) {
		fix := play(t, Scenario{SessionID: fixtureSession})
		session := fix.inline(map[string]any{
			hookUserPromptSubmit: commandHook(`printf 'inline blocked\n' >&2; exit 2`),
		})
		session.ask("blocked prompt", "inline blocked")
		session.quit()
		transcriptText := readFile(t, fix.claudeTranscript(fixtureSession))
		if strings.Contains(transcriptText, "blocked prompt") {
			t.Fatalf("blocked prompt reached transcript: %s", transcriptText)
		}
	})
	t.Run("first prompt block wins", func(t *testing.T) {
		fix := play(t, Scenario{SessionID: fixtureSession})
		block := func(reason string) map[string]any {
			return map[string]any{hookUserPromptSubmit: commandHook(`printf '%s\n' '` + reason + `' >&2; exit 2`)}
		}
		fix.account(block("account blocked"))
		fix.project(block("project blocked"))
		session := fix.inline(block("inline blocked"))
		session.ask("blocked prompt", "account blocked")
		session.quit()
		frame := session.out.all()
		for _, later := range []string{"Blocked by hook: project blocked", "Blocked by hook: inline blocked"} {
			if strings.Contains(frame, later) {
				t.Fatalf("later block %q replaced first: %s", later, frame)
			}
		}
	})
	t.Run("a refused prompt's context is never answered", func(t *testing.T) {
		fix := play(t, Scenario{SessionID: fixtureSession, Steps: []Step{{Type: StepTurn, Reply: "own"}}})
		addedPath := filepath.Join(fix.root, "context")
		writeFile(t, addedPath, string(mustJSON(t, map[string]any{"hookSpecificOutput": map[string]string{
			"hookEventName": hookUserPromptSubmit, "additionalContext": handedMail("mailed"),
		}})))
		once := func(name, then string) map[string]any {
			ran := filepath.Join(fix.root, name)
			command := fmt.Sprintf(`cat >/dev/null; [ -e %q ] || { : >%q; %s; }`, ran, ran, then)
			return map[string]any{hookUserPromptSubmit: commandHook(command)}
		}
		fix.account(once("added", fmt.Sprintf("cat %q", addedPath)))
		session := fix.inline(once("refused", `printf 'inline refused\n' >&2; exit 2`))
		session.ask("refused prompt", "inline refused")
		session.ask("again", "⏺ own")
		session.quit()
		var got []string
		for _, line := range lines(readFile(t, fix.claudeTranscript(fixtureSession))) {
			if entry, ok := transcript.Parse([]byte(line), string(pfmengine.Claude)); ok {
				got = append(got, entry.Role+":"+entry.Text)
			}
		}
		if want := []string{"user:again", "assistant:own"}; !reflect.DeepEqual(got, want) {
			t.Errorf("chat = %q, want %q", got, want)
		}
	})
	t.Run("inline tool denial and matching id", func(t *testing.T) {
		fix := play(t, toolThen("Bash", "finished"))
		payloadFile := filepath.Join(fix.recordDir, "pre-payload")
		command := `cat > "` + payloadFile + `"; ` + denyHook("inline denied")
		session := fix.inline(map[string]any{hookPreToolUse: commandHook(command)})
		session.ask("go", "inline denied")
		session.quit()
		payload := decode[struct {
			ToolUseID string `json:"tool_use_id"`
		}](t, readFile(t, payloadFile))
		transcriptText := readFile(t, fix.claudeTranscript(fixtureSession))
		if payload.ToolUseID == "" || !strings.Contains(transcriptText, `"id":"`+payload.ToolUseID+`"`) ||
			!strings.Contains(transcriptText, `"content":"inline denied"`) {
			t.Fatalf("tool_use_id=%q transcript=%s", payload.ToolUseID, transcriptText)
		}
	})
	t.Run("first denial wins", func(t *testing.T) {
		fix := play(t, toolThen("Bash", "finished"))
		deny := func(reason string) map[string]any {
			return map[string]any{hookPreToolUse: commandHook(denyHook(reason))}
		}
		fix.account(deny("account denied"))
		fix.project(deny("project denied"))
		session := fix.inline(deny("inline denied"))
		session.ask("go", "account denied")
		session.quit()
		transcriptText := readFile(t, fix.claudeTranscript(fixtureSession))
		if !strings.Contains(transcriptText, `"content":"account denied"`) ||
			strings.Contains(transcriptText, `"content":"inline denied"`) {
			t.Fatalf("wrong denial: %s", transcriptText)
		}
	})
}

func TestClaudeProjectHooksMergeWithSeatHooksAndStopEachTurn(t *testing.T) {
	fix := play(t, toolThen("Write", ""))
	order := filepath.Join(fix.recordDir, "hook-order")
	command := func(label, event, answer string) []any {
		record := fix.recordDir + `/` + event + `.jsonl`
		return commandHook(`printf '%s:%s\n' '` + label + `' "$CLAUDE_PROJECT_DIR" >> "` + order + `"; ` +
			`cat >> "` + record + `"; printf '\n' >> "` + record + `"; ` + answer)
	}
	fix.account(map[string]any{
		"PreToolUse": command("seat-pre", "seat-pre",
			`printf '%s\n' '{"hookSpecificOutput":{"permissionDecision":"allow"}}'`),
		"Stop": command("seat-stop", "Stop",
			`printf '%s\n' '{"decision":"block","reason":"ignored stop answer"}'; printf 'Stop failure\n' >&2; exit 1`),
	})
	fix.project(map[string]any{
		"PreToolUse": command("project-pre", "project-pre", denyHook("project denied")),
		"Stop":       command("project-stop", "project-Stop", ":"),
	})
	session := fix.claude()
	session.ask("first turn", "⏺ ok")
	content := readFile(t, fix.claudeTranscript(fixtureSession))
	if !strings.Contains(content, `"is_error":true`) || !strings.Contains(content, "project denied") {
		t.Fatalf("project hook denial did not reach the transcript: %s", content)
	}
	session.typeLine("second turn")
	stops := fix.waitRecorded("Stop", 2)
	fix.waitRecorded("project-Stop", 2)
	for _, line := range stops {
		payload := decode[hookEnvelope](t, line)
		if payload.Event != "Stop" || payload.SessionID != fixtureSession || payload.CWD != fix.work ||
			payload.TranscriptPath != fix.claudeTranscript(fixtureSession) {
			t.Fatalf("Stop payload=%+v", payload)
		}
	}
	session.quit()
	if seat, project := len(fix.recorded("Stop")), len(fix.recorded("project-Stop")); seat != 2 || project != 2 {
		t.Fatalf("Stop runs = %d seat, %d project, want one per turn", seat, project)
	}
	want := ""
	for _, label := range []string{"seat-pre", "project-pre", "seat-stop", "project-stop", "seat-stop", "project-stop"} {
		want += label + ":" + fix.work + "\n"
	}
	if got := readFile(t, order); got != want {
		t.Fatalf("hook order/env=%q, want %q", got, want)
	}
	got := readFile(t, filepath.Join(fix.recordDir, "hook-Stop.json"))
	if !strings.Contains(got, "Stop failure") || !strings.Contains(got, `"exit_code":1`) {
		t.Fatalf("Stop failure telemetry=%s", got)
	}
}

func TestClaudeHeadlessStopRunsOnceAfterTheAssistant(t *testing.T) {
	fix := play(t, Scenario{SessionID: fixtureSession})
	stop := filepath.Join(fix.recordDir, "Stop.jsonl")
	fix.account(map[string]any{"Stop": commandHook(
		`cat >> "` + stop + `"; printf '\n' >> "` + stop + `"; tail -1 "` + fix.claudeTranscript(fixtureSession) +
			`" > "` + fix.recordDir + `/stop-assistant"`,
	)})
	code, stdout, stderr := runOnce(fix, "claude", []string{"-p", "--output-format", "json"}, "hello")
	result := decode[map[string]any](t, stdout)
	delete(result, "duration_ms") // the one field a run's speed decides
	want := `{"is_error":false,"modelUsage":{"claude-sonnet-4-5":{"cacheCreationInputTokens":40,` +
		`"cacheReadInputTokens":1000,"inputTokens":12,"outputTokens":3}},"num_turns":1,"result":"ok",` +
		`"session_id":"b1111111-1111-4111-8111-111111111111","subtype":"success","total_cost_usd":0.001155,` +
		`"type":"result","usage":{"cache_creation_input_tokens":40,"cache_read_input_tokens":1000,` +
		`"input_tokens":12,"output_tokens":3}}`
	if got := string(mustJSON(t, result)); code != 0 || got != want {
		t.Fatalf("exit %d stdout = %q, want %q (stderr %q)", code, got, want, stderr)
	}
	last := jsonRecords(t, readFile(t, filepath.Join(fix.recordDir, "stop-assistant")), "role", "assistant", "content")
	if want := "[{\"text\":\"ok\",\"type\":\"text\"}]"; len(fix.recorded("Stop")) != 1 || last != want {
		t.Fatalf("Stop runs %d, the last record before it = %q, want %q", len(fix.recorded("Stop")), last, want)
	}

	// A message its Stop hook hands over is one more turn, whose answer is the run's.
	mailed := play(t, Scenario{SessionID: fixtureSession})
	reason := string(mustJSON(t, map[string]string{"decision": "block", "reason": handedMail("mailed")}))
	mailed.account(map[string]any{hookStop: commandHook(answerTimes(t, mailed, reason, 1, 0, 1))})
	if code, stdout, stderr = runOnce(
		mailed,
		engineClaude,
		[]string{"-p"},
		"hello",
	); code != 0 ||
		stdout != "mailed\n" {
		t.Fatalf("exit %d stdout %q stderr %q, want 0 and the message's answer", code, stdout, stderr)
	}
	path, chat := mailed.claudeTranscript(fixtureSession), []string{
		"user:hello", "assistant:ok", "user:Stop hook feedback:\n" + handedMail("mailed"), "assistant:mailed",
	}
	if got := entries(t, path); !slices.Equal(got, chat) {
		t.Fatalf("chat %s = %q, want %q", path, got, chat)
	}
	if ran := readFile(t, filepath.Join(mailed.root, "hook-ran")); ran != "xx" {
		t.Fatalf("Stop hook runs %q, want one per turn: xx", ran)
	}
}
