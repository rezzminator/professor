package mockengine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	claudeengine "github.com/rezzminator/professor/pfm/internal/engine/claude"
	codexengine "github.com/rezzminator/professor/pfm/internal/engine/codex"
	opencodeengine "github.com/rezzminator/professor/pfm/internal/engine/opencode"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/index"
	"github.com/rezzminator/professor/pfm/internal/mcpserv"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/store"
	"github.com/rezzminator/professor/pfm/internal/transcript"
)

const fixtureSession = "b1111111-1111-4111-8111-111111111111"

const verbsStdioProfessorArg = "mockengine-verbs-stdio-professor"

func init() {
	if len(os.Args) < 2 || os.Args[1] != verbsStdioProfessorArg {
		return
	}
	os.Exit(serveVerbsStdioProfessor())
}

func serveVerbsStdioProfessor() int {
	// This test subprocess is a composition root, like cmd/pfm/engines.go.
	index.RegisterSource(pfmengine.Claude, claudeengine.Source{})
	index.RegisterSource(pfmengine.Codex, codexengine.Source{})
	index.RegisterSource(pfmengine.OpenCode, opencodeengine.Source{})
	gather.RegisterMatcher(pfmengine.Claude, claudeengine.Matcher{})
	gather.RegisterMatcher(pfmengine.Codex, codexengine.Matcher{})
	resolved, err := paths.Resolve()
	if err != nil {
		fmt.Fprintf(os.Stderr, "verbs stdio professor: resolve paths: %v\n", err)
		return 1
	}
	crosschat := &chatrouter.FakeCrosschat{Answer: func(call chatrouter.FakeCall) chatrouter.FakeAnswer {
		if call.Tool != "last" || call.Args != `{"args":["`+fixtureSession+`"],"json":true}` {
			return chatrouter.FakeAnswer{Exit: 4, Text: "crosschat: no chat matches it", Failed: true}
		}
		return chatrouter.FakeAnswer{JSON: map[string]any{"address": fixtureSession, "answer": "ok", "answered_at": 1}}
	}}
	runner := crosschat.Runner(os.Getenv(chatrouter.EnvBin), deps.RealRunner{})
	service, err := mcpserv.NewConfigured("test", os.Stderr, mcpserv.Runtime{
		Paths: resolved, Chat: chatrouter.NewVerbs(&config.Runtime{Paths: resolved}, runner, paths.OSEnv{}, os.Stderr),
		AllowAmbientIdentity: true,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "verbs stdio professor: configure chat: %v\n", err)
		return 1
	}
	defer func() {
		if err := service.Close(); err != nil {
			fmt.Fprintf(os.Stderr, "verbs stdio professor: close chat: %v\n", err)
		}
	}()
	professor, err := mcpserv.NewFamilyServers(mcpserv.FamilyServerOptions{Version: "test", Chat: service})
	if err != nil {
		fmt.Fprintf(os.Stderr, "verbs stdio professor: %v\n", err)
		return 1
	}
	if err := professor.RunStdio(context.Background(), os.Stdin, os.Stdout, mcpserv.StdioOptions{
		Home: resolved.Home, SIDDir: resolved.SIDDir, Warnings: os.Stderr,
	}); err != nil {
		fmt.Fprintf(os.Stderr, "verbs stdio professor: %v\n", err)
		return 1
	}
	return 0
}

// claudeArgs is the argv pfm's spawn template hands a Claude chat
// (internal/action/claude_spawn.go): the caller's words, then LaunchArgs.
func claudeArgs(extra ...string) []string {
	return append(
		extra,
		"--settings",
		`{"env":{"ANTHROPIC_SMALL_FAST_MODEL":"claude-haiku-5-5","CLAUDE_CODE_AUTO_COMPACT_WINDOW":"100000","CLAUDE_CODE_ENABLE_FUNCTION_HOOKS":"1"},"outputStyle":"default"}`,
		"--model",
		"claude-sonnet-4-5-fixture",
	)
}

func (fix *fixture) claudeTranscript(sessionID string) string {
	return filepath.Join(fix.configDir, "projects", claudeProjectSlug(fix.work), sessionID+".jsonl")
}

// indexedTranscripts runs pfm's own Claude indexer over the jail and returns
// what it stored — the judge of every transcript the mock wrote.
func (fix *fixture) indexedTranscripts() []store.Transcript {
	fix.t.Helper()
	database, err := store.Open(store.WithWarningWriter(os.Stderr))
	if err != nil {
		fix.t.Fatal(err)
	}
	defer func() {
		if err := database.Close(); err != nil {
			fix.t.Errorf("close store: %v", err)
		}
	}()
	ctx := context.Background()
	counters := index.Counters{}
	if err := index.SyncClaude(
		ctx,
		database,
		[]string{filepath.Join(fix.configDir, "projects")},
		&counters,
	); err != nil {
		fix.t.Fatalf("index Claude transcripts: %v", err)
	}
	if counters.FilesSeen == 0 {
		fix.t.Fatalf("the indexer saw no transcript under %s", filepath.Join(fix.configDir, "projects"))
	}
	rows, err := database.Transcripts(ctx)
	if err != nil {
		fix.t.Fatal(err)
	}
	return rows
}

func readMeta(t *testing.T, path string) transcript.Meta {
	t.Helper()
	meta, err := transcript.ReadMeta(path, string(pfmengine.Claude))
	if err != nil {
		t.Fatalf("ReadMeta %s: %v", path, err)
	}
	return meta
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

func intPtr(value int) *int { return &value }

func TestClaudeTurnShowsABusyFooterThenAReplyAndWritesTheTranscript(t *testing.T) {
	fix := play(t, Scenario{SessionID: fixtureSession, Steps: []Step{{
		Type: StepTurn, Reply: "granite", BusyMS: 700,
		Tokens: &Tokens{Input: 20, Output: 5, CacheRead: 300, CacheCreation: 7},
	}}})
	session := fix.claude()
	if pfmcall.IsBusy(session.out.frame()) {
		t.Fatalf("an idle composer reads busy:\n%s", session.out.frame())
	}
	session.typeLine("hello there")
	session.waitFrame("the busy footer pfmcall.IsBusy matches", pfmcall.IsBusy)
	fix.next(700 * time.Millisecond)
	frame := session.waitFrame("the reply with the footer gone", func(frame string) bool {
		return !pfmcall.IsBusy(frame) && strings.Contains(frame, "granite")
	})
	if pfmcall.SelectorLine(frame) != "" {
		t.Fatalf("an idle reply frame reads as an open menu: %q", pfmcall.SelectorLine(frame))
	}

	path := fix.claudeTranscript(fixtureSession)
	meta := readMeta(t, path)
	if meta.HumanPrompts != 1 || meta.Model != "claude-sonnet-4-5-fixture" || meta.ContextTokens != 20+300+7 {
		t.Fatalf("ReadMeta = %+v, want 1 human prompt, the --model word, 327 context tokens", meta)
	}
	rows := fix.indexedTranscripts()
	if len(rows) != 1 || rows[0].UUID != fixtureSession || rows[0].CWD != fix.work ||
		rows[0].FirstPrompt != "hello there" || rows[0].PromptCount != 1 || rows[0].IsBG {
		t.Fatalf("indexed transcripts = %+v, want one interactive row for %s in %s", rows, fixtureSession, fix.work)
	}
	entries := parsedEntries(t, path)
	if last := entries[len(entries)-1]; last.Role != transcript.RoleAssistant || last.Text != "granite" {
		t.Fatalf("last transcript entry = %+v, want the assistant reply", last)
	}
}

func TestClaudeNameFlagAndRenameLandAsCustomTitle(t *testing.T) {
	fix := play(t, Scenario{SessionID: fixtureSession})
	session := fix.claude("--name", "worker 7", "audit the firewall")
	session.waitFrame("the launch prompt answered", func(frame string) bool {
		return strings.Contains(frame, DefaultReply) && !pfmcall.IsBusy(frame)
	})
	rows := fix.indexedTranscripts()
	if len(rows) != 1 || rows[0].CustomTitle != "worker 7" || rows[0].FirstPrompt != "audit the firewall" {
		t.Fatalf("indexed = %+v, want title from --name and the launch prompt recorded", rows)
	}
	session.typeLine("/rename fresh-name")
	waitFile(t, fix.claudeTranscript(fixtureSession), func(content string) bool {
		return strings.Contains(content, "fresh-name")
	})
	rows = fix.indexedTranscripts()
	if len(rows) != 1 || rows[0].CustomTitle != "fresh-name" || rows[0].PromptCount != 1 {
		t.Fatalf("indexed after /rename = %+v, want the new title and no extra prompt", rows)
	}
}

func TestClaudeMenuIsAnOpenSelectorUntilAnswered(t *testing.T) {
	fix := play(t, Scenario{SessionID: fixtureSession, Steps: []Step{
		{Type: StepMenu, Options: []string{"Yes", "No, and tell Claude what to do differently"}, Selected: 1},
	}})
	session := fix.claude()
	session.typeLine("do the thing")
	frame := session.waitFrame("an open menu pfmcall.SelectorLine reads", func(frame string) bool {
		return pfmcall.SelectorLine(frame) != ""
	})
	if selector, want := pfmcall.SelectorLine(frame), "❯ 1. Yes"; selector != want {
		t.Fatalf("selector line = %q, want %q", selector, want)
	}
	if pfmcall.IsBusy(frame) {
		t.Fatalf("an open menu must not read as a busy turn:\n%s", frame)
	}
	session.typeRaw("\r")
	session.waitFrame("the menu closed", func(frame string) bool {
		return pfmcall.SelectorLine(frame) == "" && strings.Contains(frame, "❯")
	})
}

func TestClaudeCompactPrintsTheReceiptAndMarksTheTranscript(t *testing.T) {
	fix := play(t, Scenario{SessionID: fixtureSession, Steps: []Step{
		{Type: StepTurn, Reply: "first"},
		{Type: StepCompact, PostTokens: 777},
	}})
	session := fix.claude()
	session.ask("warm up", "first")
	if pfmcall.CompactionReceipt(session.out.frame()) {
		t.Fatal("a receipt is showing before any compaction")
	}
	session.typeLine("/compact")
	session.waitFrame("the compaction receipt pfmcall.CompactionReceipt matches", pfmcall.CompactionReceipt)
	meta := readMeta(t, fix.claudeTranscript(fixtureSession))
	if !meta.CompactedAfterUsage || meta.PostCompactTokens != 777 || meta.HumanPrompts != 1 {
		t.Fatalf("ReadMeta = %+v, want a compaction after usage with 777 post tokens and 1 human prompt", meta)
	}
}

func TestClaudeBackgroundAgentIsIdleAndExitAsksToStopIt(t *testing.T) {
	fix := play(t, Scenario{SessionID: fixtureSession, Steps: []Step{
		{Type: StepBackgroundAgent, Name: "tracer", Status: "mapping the seams"},
		{Type: StepTurn, Reply: "dispatched"},
	}})
	session := fix.claude()
	session.typeLine("map it")
	frame := session.see("dispatched", "● tracer")
	if pfmcall.IsBusy(frame) {
		t.Fatalf("a background agent must leave the main turn idle:\n%s", frame)
	}
	if pfmcall.SelectorLine(frame) != "" {
		t.Fatalf("the agent row read as a menu: %q", pfmcall.SelectorLine(frame))
	}
	session.typeLine("/exit")
	frame = session.waitFrame("the exit confirmation pfmcall.ExitDialogOpen matches", pfmcall.ExitDialogOpen)
	if !strings.Contains(pfmcall.SelectorLine(frame), "Exit") {
		t.Fatalf("selector = %q, want the Exit row preselected", pfmcall.SelectorLine(frame))
	}
	session.typeRaw("\r")
	session.wantExit(0)
	meta := readMeta(t, fix.claudeTranscript(fixtureSession))
	rows := fix.indexedTranscripts()
	if meta.HumanPrompts != 1 || len(rows) != 1 || rows[0].PromptCount != 1 {
		t.Fatalf("sidechain records leaked into the count: meta=%+v rows=%+v", meta, rows)
	}
}

func TestClaudeExitWithoutBackgroundWorkQuitsAtOnce(t *testing.T) {
	session := play(t, Scenario{SessionID: fixtureSession}).claude()
	session.quit()
	if pfmcall.ExitDialogOpen(session.out.all()) {
		t.Fatal("an exit dialog appeared with no background work to stop")
	}
}

func TestClaudeCrashStepExitsMidTurnWithItsCode(t *testing.T) {
	fix := play(t, Scenario{SessionID: fixtureSession, Steps: []Step{{Type: StepCrash, ExitCode: 7}}})
	session := fix.claude()
	session.typeLine("go")
	session.waitFrame("the crashing turn's busy footer", pfmcall.IsBusy)
	fix.next(150 * time.Millisecond)
	session.wantExit(7)
	if meta := readMeta(t, fix.claudeTranscript(fixtureSession)); meta.HumanPrompts != 1 {
		t.Fatalf("the prompt that crashed the turn was not recorded: %+v", meta)
	}
}

// TestClaudeLaunchCrashExitsBeforeAnyPrompt pins launch_crash: the pane prints its last words and exits 1
// before any record, the prompt it was launched with never read.
func TestClaudeLaunchCrashExitsBeforeAnyPrompt(t *testing.T) {
	fix := play(t, Scenario{SessionID: fixtureSession, LaunchCrash: "Error: the engine died at launch"})
	session := fix.startTUI("claude", claudeArgs("hello"), nil)
	fix.next(launchCrashBoot)
	session.wantExit(1)
	if got := session.stderr.String(); got != "Error: the engine died at launch\n" {
		t.Fatalf("stderr = %q, want the last words alone", got)
	}
	wantAbsent(t, "a crashed launch left a transcript", fix.claudeTranscript(fixtureSession))
}

func TestClaudeResumeAppendsToTheSameTranscript(t *testing.T) {
	fix := play(t, Scenario{})
	first := fix.claude("--session-id", fixtureSession)
	first.ask("one", DefaultReply)
	first.quit()
	fix.claude("--resume", fixtureSession).ask("two", DefaultReply)
	if meta := readMeta(t, fix.claudeTranscript(fixtureSession)); meta.HumanPrompts != 2 {
		t.Fatalf("resumed transcript ReadMeta = %+v, want 2 human prompts in one file", meta)
	}
	if rows := fix.indexedTranscripts(); len(rows) != 1 || rows[0].PromptCount != 2 || rows[0].LastPrompt != "two" {
		t.Fatalf("indexed = %+v, want one row with both prompts", rows)
	}
}

func TestClaudeSessionIDFlagNamesTheTranscript(t *testing.T) {
	const selected = "c2222222-2222-4222-8222-222222222222"
	fix := play(t, Scenario{SessionID: fixtureSession})
	fix.claude("--session-id", selected).ask("chosen id", DefaultReply)
	if meta := readMeta(t, fix.claudeTranscript(selected)); meta.HumanPrompts != 1 {
		t.Fatalf("selected transcript meta=%+v", meta)
	}
	if rows := fix.indexedTranscripts(); len(rows) != 1 || rows[0].UUID != selected {
		t.Fatalf("indexed transcripts=%+v, want selected id", rows)
	}
}

func TestClaudeInlineTurnsKeepThePositionalCursor(t *testing.T) {
	for _, row := range []struct {
		name, directive, reply string
		refused                bool
	}{
		{"object", `{"type":"turn","reply":"R1"}`, "R1", false},
		{"compact", `{"type":"compact"}`, "fallback", false},
		{"unknown type", `{"type":"nope"}`, "unknown step type", true},
		{"broken JSON", `{"type":`, "", true},
		{"unknown field", `{"type":"turn","delay":3}`, "unknown field", true},
		{"trailing JSON", `{"type":"turn"} {}`, "", true},
	} {
		t.Run(row.name, func(t *testing.T) {
			fix := play(t, Scenario{SessionID: fixtureSession, Reply: "fallback", Steps: []Step{
				{Type: StepTurn, Reply: "positional"},
			}})
			session := fix.claude()
			prompt := "hi mock-engine: " + row.directive
			session.typeLine(prompt)
			frame := session.waitFrame("a completed turn", func(frame string) bool {
				return !pfmcall.IsBusy(frame) && strings.Contains(frame, "⏺ ")
			})
			want := "⏺ " + row.reply
			if row.refused {
				want = "⏺ mock-engine: inline steps refused — "
			}
			if !strings.Contains(frame, want) || !strings.Contains(frame, row.reply) {
				t.Fatalf("inline reply lacks %q and %q:\n%s", want, row.reply, frame)
			}
			entries := parsedEntries(t, fix.claudeTranscript(fixtureSession))
			if len(entries) != 2 || entries[0].Text != prompt {
				t.Fatalf("inline transcript = %+v, want the whole prompt and a reply", entries)
			}
			wantAbsent(t, "inline turn moved the positional cursor", fix.scenario+cursorSuffix)
			if row.name == "compact" &&
				strings.Count(readFile(t, fix.claudeTranscript(fixtureSession)), `"compact_boundary"`) != 1 {
				t.Fatal("the inline compaction did not run")
			}
			session.ask("plain prompt", "⏺ positional")
			if got := readFile(t, fix.scenario+cursorSuffix); got != "1" {
				t.Fatalf("plain turn cursor=%q, want 1", got)
			}
		})
	}
}

func TestClaudeInlineArrayAndQueuedPromptsHaveTheirOwnSteps(t *testing.T) {
	fix := play(t, Scenario{SessionID: fixtureSession, Steps: []Step{{Type: StepTurn, Reply: "positional"}}})
	session := fix.claude()
	first := `first mock-engine: [{"type":"background_agent","name":"a"},{"type":"turn","reply":"R2","busy_ms":500}]`
	second := `queued mock-engine: {"type":"turn","reply":"queued-reply"}`
	session.typeLine(first)
	session.waitFrame("the busy turn", pfmcall.IsBusy)
	for _, line := range []string{second, "plain queued prompt"} {
		session.typeRaw(line)
		session.waitFrame("the typed draft "+line, func(frame string) bool { return composerRow(frame) == "❯ "+line })
		session.typeRaw("\r")
		session.waitFrame("the draft "+line+" queued", func(frame string) bool {
			return composerRow(frame) == "❯ " && strings.Contains(frame, "Press up to edit queued messages")
		})
	}
	fix.next(500 * time.Millisecond)
	session.see("⏺ positional")
	frame := session.out.frame()
	for _, needle := range []string{"⏺ R2", "⏺ queued-reply", "❯ ● a  running (background)"} {
		if !strings.Contains(frame, needle) {
			t.Fatalf("queued pane lacks %q:\n%s", needle, frame)
		}
	}
	entries := parsedEntries(t, fix.claudeTranscript(fixtureSession))
	if len(entries) != 6 || entries[0].Text != first || entries[2].Text != second || entries[5].Text != "positional" {
		t.Fatalf("queued transcript = %+v", entries)
	}
	sidechains, err := filepath.Glob(
		filepath.Join(strings.TrimSuffix(fix.claudeTranscript(fixtureSession), ".jsonl"), "subagents", "*.jsonl"),
	)
	if err != nil || len(sidechains) != 1 || !strings.Contains(readFile(t, sidechains[0]), `"isSidechain":true`) {
		t.Fatalf("sidechains=%v err=%v", sidechains, err)
	}
	if got := readFile(t, fix.scenario+cursorSuffix); got != "1" {
		t.Fatalf("queued cursor=%q, want only the plain turn consumed", got)
	}
}

func TestClaudeMCPWithoutAToolKeepsItsNamedRefusal(t *testing.T) {
	session := play(t, Scenario{Steps: []Step{{Type: StepMCP}}}).claude()
	session.typeLine("handshake")
	session.wantExit(ExitUnpinned)
	const want = "mock-engine: mcp: claude MCP client calls are not scripted here: pfm registers its servers " +
		"for Claude through the launch registry (internal/claudelaunch/render.go) and no pfm reader consumes " +
		"the handshake\n"
	if got := session.stderr.String(); got != want {
		t.Fatalf("stderr = %q, want %q", got, want)
	}
}

func TestParseClaudeArgsRemoteControlName(t *testing.T) {
	for _, row := range []struct {
		name           string
		args           []string
		prompt, resume string
	}{
		{"a name before the resume", []string{"--remote-control", "my chat: [1,2]", "--resume", fixtureSession}, "", fixtureSession},
		{"no name, then a flag", []string{"--remote-control", "--settings", "{}", "hello"}, "hello", ""},
		{"the equals form", []string{"--remote-control=-dash", "hello"}, "hello", ""},
		{"the terminator", []string{"--remote-control", "--", "hello"}, "hello", ""},
	} {
		call := parseClaudeArgs(row.args)
		if call.prompt != row.prompt || call.resumeID != row.resume {
			t.Errorf("%s: parseClaudeArgs(%q) prompt %q resume %q, want prompt %q resume %q",
				row.name, row.args, call.prompt, call.resumeID, row.prompt, row.resume)
		}
	}
}
