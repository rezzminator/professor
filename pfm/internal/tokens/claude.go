package tokens

import (
	"encoding/json"
	"errors"
	"io/fs"
	"math"
	"slices"
	"strconv"
	"strings"
	"unique"

	"github.com/rezzminator/professor/pfm/internal/costledger"
	"github.com/rezzminator/professor/pfm/internal/jsvalue"
	"github.com/rezzminator/professor/pfm/internal/pricing"
	"github.com/rezzminator/professor/pfm/internal/transcript"
)

// categories: what a carried token is made of, in the report's fixed order.
var categories = [...]string{
	"fixed prefix (system prompt, tool schemas, CLAUDE.md)",
	"prompts + briefs",
	"task notifications (async agent reports)",
	"own earlier output (text, tool inputs)",
	"Read · first time",
	"Read · same file again",
	"Bash · test/build/docker runs",
	"Bash · reading (cat/grep/find…)",
	"Bash · git",
	"Bash · other",
	"Grep/Glob",
	"Edit/Write acks",
	"sub-agent reports (sync)",
	"skill bodies",
	"MCP + web",
	"other tools",
	"harness injections (reminders, memory, listings)",
	"post-compaction summary",
	"unexplained delta",
	"OUTPUT generated (text + thinking + tool inputs)",
}

const (
	catPrefix = iota
	catPrompt
	catNotification
	catOwn
	catReadFirst
	catReadAgain
	catBashTest
	catBashRead
	catBashGit
	catBashOther
	catGrep
	catEdit
	catAgent
	catSkill
	catMCP
	catOther
	catHarness
	catSummary
	catUnexplained
	catOutput
	categoryCount
)

// A test/build RUN, not merely a command that names a build tool: `dev.sh
// status` reports state and runs nothing, and a bare `tsc` inside prose is no
// invocation. A wait is a poll even when the command never repeats: one
// `sleep 300` costs a whole re-read of the context for nothing said.
var (
	bashTest = jsRegexp(
		`\b(go\s+(test|build|vet)|pytest|vitest|jest|playwright|cypress|(npm|pnpm|yarn|bun)\s+(run\s+)?(test|e2e|check|lint|typecheck|build)\S*|cargo\s+(test|build|check)|make\s+\S*(test|check|build|verify)\S*|dev\.sh\s+(all|build|test|typecheck|verify|install)\b|golangci-lint|eslint|mvn\s|gradlew?\s|phpunit|rspec|docker\s+(compose\s+)?(build|run|exec|up)|npx\s+(vitest|jest|playwright|tsc)|TEST_[A-Z_]+=|run-?lanes?|test\S*\.sh)`,
	)
	bashPoll = jsRegexp(`(^|[;&|(]\s*)(sleep|wait)\s|tail\s+-f\b|--watch\b`)
	bashGit  = jsRegexp(`(^|[;&|(]\s*|\s)(git|gh)\s`)
	bashRead = jsRegexp(`(^|[;&|(]\s*)(cat|sed|head|tail|rg|grep|find|ls|tree|wc|awk|jq|less|bat|fd|stat|diff)\b`)
	testFail = jsRegexp(`\b(FAIL|FAILED|failed|Error:|✗|×)\b|exit code [1-9]`)
	cdPrefix = jsRegexp(`^cd \S+ (&&|;) `)
	contract = jsRegexp(`(?:CLAUDE|AGENTS)\.md`)
)

func bashCategory(command string) int {
	switch {
	case bashTest.MatchString(command):
		return catBashTest
	case bashGit.MatchString(command):
		return catBashGit
	case bashRead.MatchString(command):
		return catBashRead
	}
	return catBashOther
}

// bands: the context size a call was billed at, in thousands.
var bands = [...]struct {
	below float64
	name  string
}{{50, "under 50K"}, {100, "50–100K"}, {150, "100–150K"}, {200, "150–200K"}, {400, "200–400K"}, {math.Inf(1), "over 400K"}}

// claudeMessage decodes a message's usage. A malformed usage returns its error
// for the collect gap counter beside the message, so its content (tool_use
// blocks, tool results, user text) still reads; the call has no usage to book.
func claudeMessage(line *transcript.ClaudeRecord) (*transcript.ClaudeMessage, *pricing.UsageBlock, error) {
	message := line.DecodeMessage()
	if message == nil {
		return nil, nil, nil
	}
	usage, err := message.UsageBlock()
	if err != nil {
		return message, nil, err
	}
	return message, usage, nil
}

// callKey is the record's response key: one API response is one call however
// many content-block lines repeat its usage.
func callKey(line *transcript.ClaudeRecord, message *transcript.ClaudeMessage, file string, number int) string {
	return transcript.ResponseKey(jsString(message.ID), jsString(line.RequestID), jsString(line.UUID),
		file+":"+strconv.Itoa(number))
}

// isString reports raw as a JSON string.
func isString(raw json.RawMessage) bool { return len(raw) > 0 && raw[0] == '"' }

// coalesce is a ?? b ?? …: the first value neither absent nor null.
func coalesce(values ...json.RawMessage) json.RawMessage {
	for _, value := range values {
		if len(value) != 0 && string(value) != jsNull {
			return value
		}
	}
	return nil
}

// firstOf is a || b || …: the first truthy string, else "".
func firstOf(values ...json.RawMessage) string {
	for _, value := range values {
		if truthy(value) {
			return keyString(value)
		}
	}
	return ""
}

// stringifiedLength is JSON.stringify(value).length.
func stringifiedLength(raw json.RawMessage) float64 {
	text, err := jsvalue.StringifyRaw(raw)
	if err != nil {
		return 0
	}
	return float64(utf16Len(text))
}

// resultChars is the characters a tool result or prompt carries: text by its
// length, an image as 6000, anything else by its JSON.
func resultChars(raw json.RawMessage) float64 {
	if isString(raw) {
		return float64(utf16Len(jsString(raw)))
	}
	if total, ok := blockChars(raw); ok {
		return total
	}
	if truthy(raw) {
		return stringifiedLength(raw)
	}
	return 0
}

// blockChars is resultChars of a content-block list, each item decoded once;
// ok is false when raw is no list.
func blockChars(raw json.RawMessage) (float64, bool) {
	list, isList := transcript.DecodeContent(raw)
	if !isList {
		return 0, false
	}
	total := 0.0
	for k := range list {
		block := &list[k]
		switch block.Kind() {
		case blockText:
			total += float64(utf16Len(jsString(block.Text)))
		case "image":
			total += 6000
		default:
			total += stringifiedLength(block.Raw)
		}
	}
	return total, true
}

// inputString is String(input[field] || ""): a tool input's string field.
func inputString(input json.RawMessage, fields ...string) string {
	var members map[string]json.RawMessage
	if json.Unmarshal(input, &members) != nil {
		return ""
	}
	for _, field := range fields {
		if value := members[field]; truthy(value) {
			return keyString(value)
		}
	}
	return ""
}

// event is one step of a transcript the replay walks: a model call, a
// compaction, or something that entered the context (a prompt, a tool
// result, a harness injection).
type event struct {
	compact bool
	err     bool
	call    string
	cat     int // a Bash result's is its Bash category
	chars   float64
	ts      float64 // NaN without a timestamp
	trig    string
	tool    string // "" when no tool result
	target  string
	dur     float64
	att     string // the attachment type, "" when no injection
}

// callUsage is one call as its last record states it.
type callUsage struct {
	usage    pricing.ClaudeUsage
	requests []pricing.ClaudeUsage  // the executor's requests, which sum to usage; none when only the advisor billed
	advisors []pricing.AdvisorUsage // the advisor consultations the response billed beside its own usage
	unknown  []string               // the usage iteration types pfm does not know
	thinking int64
	model    string
	ts       float64
	effort   string
	split    bool
	noModel  bool // the record named no model at all
	copied   bool // its record names another session it was forked from
}

// toolUse is an issued tool call, kept until its result arrives.
type toolUse struct {
	name  string
	input json.RawMessage
	ts    float64
}

// briefStats is what a sub-agent did with its brief.
type briefStats struct {
	tests, testFails                      float64
	testCmd                               *object
	readsBeforeEdit, firstEditCall, edits float64
	editFiles                             *object
}

// collected is a transcript read into its replay events.
type collected struct {
	seq        []event
	usage      map[string]*callUsage
	order      int // distinct calls seen
	seenReads  map[string]bool
	allCmd     map[string]float64
	title      string
	aiTitle    string
	cwd        string
	harnessUSD *float64
	anchors    costledger.Anchors // every cost-state line, each placed at its exit
	brief      *string
	stats      briefStats
	lines, bad int
	isSub      bool
	sid        string
	meta       transcript.SubagentMeta
	bytes      *toolBytes // --tree alone
	// lastTS is the newest timestamp this file's records have carried, NaN
	// until one has: the time an undated call is placed at.
	lastTS float64
}

// costState hands anchors a cost-state line's total and clock fields. read is false when the line
// carries no total; clockRead is false when startTime or totalDuration is present and not a number,
// a line the caller counts as bad: the stamps alone then place the exit.
func costState(anchors *costledger.Anchors, line *transcript.ClaudeRecord) (cost float64, read, clockRead bool) {
	if len(line.TotalCostUSD) == 0 || json.Unmarshal(line.TotalCostUSD, &cost) != nil {
		return 0, false, true
	}
	var start, duration float64
	clockRead = true
	for _, field := range []struct {
		raw  json.RawMessage
		into *float64
	}{{line.StartTime, &start}, {line.TotalDuration, &duration}} {
		if len(field.raw) != 0 && json.Unmarshal(field.raw, field.into) != nil {
			*field.into, clockRead = 0, false
		}
	}
	anchors.State(cost, start, duration)
	return cost, true, clockRead
}

// collect reads file, once, into everything the run needs of it: the replay
// events, the calls it holds (index, when given), its ledger facts when its
// session has a ledger, and with --tree the bytes its tools wrote and read.
func (a *auditor) collect(file string, index callIndex) (*collected, error) {
	c := &collected{
		usage: map[string]*callUsage{}, seenReads: map[string]bool{}, allCmd: map[string]float64{},
		isSub: transcript.IsSubagentTranscript(file), sid: transcript.TranscriptSession(file),
		stats: briefStats{testCmd: newObject(), editFiles: newObject()}, lastTS: math.NaN(),
	}
	if a.writeScope != "" {
		c.bytes = &toolBytes{scope: a.writeScope, uses: map[string]bool{}, results: map[string]bool{}}
	}
	var facts ledgerFacts
	if c.isSub {
		c.meta, facts.metaErr = transcript.ReadSubagentMeta(transcript.SubagentMetaPath(file))
		if err := facts.metaErr; err != nil && !errors.Is(err, fs.ErrNotExist) {
			a.scan.readErrors = append(a.scan.readErrors, err.Error())
		}
	}
	ledgered := a.ledgered[c.sid]
	toolUses := map[string]toolUse{}
	err := eachLine(file, func(raw []byte) {
		c.lines++
		line, decoded := transcript.DecodeClaudeRecord(raw)
		if ledgered {
			facts.request(raw, &line, decoded)
		}
		if !decoded && c.bytes != nil {
			c.bytes.undecodable++
		}
		kind, typed := line.Kind()
		if !decoded || !typed {
			a.scan.badLines++
			c.bad++
			return
		}
		ts := math.NaN()
		if truthy(line.Timestamp) {
			ts, _ = dateParse(keyString(line.Timestamp), a.loc)
			c.anchors.Stamp(keyString(line.Timestamp))
		}
		if !math.IsNaN(ts) {
			c.lastTS = ts
		}
		if c.cwd == "" && truthy(line.CWD) {
			c.cwd = keyString(line.CWD)
		}
		switch kind {
		case "custom-title", "agent-name":
			if title, named := line.Title(); named {
				c.title = title
			}
			return
		case "ai-title":
			if truthy(line.AITitle) {
				c.aiTitle = keyString(line.AITitle)
			}
			return
		case "cost-state":
			cost, read, clockRead := costState(&c.anchors, &line)
			if read {
				c.harnessUSD = &cost
			}
			if !clockRead {
				a.scan.badLines++
				c.bad++
			}
			return
		case "system":
			if jsString(line.Subtype) == "compact_boundary" {
				c.seq = append(c.seq, event{compact: true})
				return
			}
		}
		message, usage, usageErr := claudeMessage(&line)
		if usageErr != nil {
			// The usage is the only thing lost: the line is counted, and its
			// content below still registers tool uses and reads user events.
			a.scan.badLines++
			c.bad++
		}
		var list []transcript.ContentBlock
		isList := false
		if message != nil && (kind == transcript.RoleAssistant || kind == transcript.RoleUser) {
			list, isList = transcript.DecodeContent(message.Content)
			if c.bytes != nil {
				c.bytes.add(kind, list)
			}
		}
		switch {
		case kind == transcript.RoleAssistant && usageErr != nil:
			registerToolUses(toolUses, list, ts)
		case kind == transcript.RoleAssistant && usage != nil:
			id := callKey(&line, message, file, c.lines)
			index.add(id, file, &line)
			if a.collectCall(c, &line, message, usage, id, file, ts) {
				registerToolUses(toolUses, list, ts)
			}
		case kind == transcript.RoleUser:
			a.collectUser(c, &line, message, list, isList, ts, toolUses)
		case kind == "attachment" && jsString(attachmentType(line.Attachment)) != "prompt_snapshot":
			att := firstOf(attachmentType(line.Attachment))
			if att == "" {
				att = "?"
			}
			c.seq = append(
				c.seq,
				event{cat: catHarness, chars: stringifiedLength(line.Attachment), ts: ts, att: att},
			)
		}
	})
	if ledgered {
		facts.meta, facts.anchors, facts.err = c.meta, c.anchors, err
		a.facts[file] = &facts
	}
	if err != nil {
		return nil, err
	}
	c.seq = slices.Clone(c.seq) // it waits for the last transcript's read without append's spare room
	return c, nil
}

func attachmentType(attachment json.RawMessage) json.RawMessage {
	var fields struct {
		Type json.RawMessage `json:"type"`
	}
	if len(attachment) == 0 || attachment[0] != '{' || json.Unmarshal(attachment, &fields) != nil {
		return nil
	}
	return fields.Type
}

// forkedSession is the session a record names as the one it was forked from.
func forkedSession(line *transcript.ClaudeRecord) json.RawMessage {
	var forked struct {
		SessionID json.RawMessage `json:"sessionId"`
	}
	if len(line.ForkedFrom) != 0 && line.ForkedFrom[0] == '{' {
		_ = json.Unmarshal(line.ForkedFrom, &forked)
	}
	return forked.SessionID
}

// collectCall keeps the call id states; false when the record is no call.
func (a *auditor) collectCall(
	c *collected, line *transcript.ClaudeRecord, message *transcript.ClaudeMessage, block *pricing.UsageBlock,
	id, file string, ts float64,
) bool {
	usage, split := block.Billed()
	advisors := block.Advisors()
	model := jsString(message.Model)
	if transcript.NotARequest(model, block) {
		a.scan.syntheticCalls++
		return false
	}
	if math.IsNaN(ts) {
		// A call with no time of its own is placed at the previous record's:
		// the stamp only places a call in the window and its hour, it never
		// decides whether the call was billed.
		if ts = a.undatedAt(file, c.lastTS); math.IsNaN(ts) {
			return false
		}
	}
	if !truthy(message.ID) && !truthy(line.RequestID) {
		a.scan.identityUnknownRecords++
	}
	fork := firstOf(forkedSession(line))
	current := firstOf(line.SessionID)
	if current == "" {
		current = c.sid
	}
	if _, seen := c.usage[id]; !seen {
		c.seq = append(c.seq, event{call: id})
		c.order++
	}
	effort := "-"
	if value := coalesce(line.Effort, line.PerTurnEffort); value != nil {
		effort = keyString(value)
	}
	c.usage[id] = &callUsage{
		usage: usage, split: split, requests: block.Requests(), advisors: advisors,
		unknown: block.UnknownIterations(), thinking: block.Thinking(),
		model: unique.Make(model).Value(), effort: unique.Make(effort).Value(), ts: ts,
		noModel: len(message.Model) == 0 || string(message.Model) == jsNull,
		copied:  fork != "" && fork != current,
	}

	return true
}

// registerToolUses records each tool_use block of an assistant message, so a
// later tool_result names its tool.
func registerToolUses(toolUses map[string]toolUse, list []transcript.ContentBlock, ts float64) {
	for k := range list {
		use := &list[k]
		if use.Kind() != "tool_use" {
			continue
		}
		input := use.Input
		if !truthy(input) {
			input = json.RawMessage(`{}`)
		}
		blockID := keyString(use.ID)
		toolUses[blockID] = toolUse{name: keyString(use.Name), input: input, ts: ts}
	}
}

func (a *auditor) collectUser(
	c *collected, line *transcript.ClaudeRecord, message *transcript.ClaudeMessage, list []transcript.ContentBlock,
	isList bool, ts float64, toolUses map[string]toolUse,
) {
	var content json.RawMessage
	if message != nil {
		content = message.Content
	}
	var origin struct {
		Kind json.RawMessage `json:"kind"`
	}
	if len(line.Origin) != 0 && line.Origin[0] == '{' {
		_ = json.Unmarshal(line.Origin, &origin)
	}
	notification := jsString(origin.Kind) == "task-notification"
	textCat, trig := catPrompt, "user prompt"
	switch {
	case notification:
		textCat, trig = catNotification, "agent report"
	case truthy(line.IsCompactSummary):
		textCat = catSummary
	case truthy(line.IsMeta):
		textCat = catHarness
	}
	if c.brief == nil && c.isSub && !notification && !truthy(line.IsMeta) {
		if isString(content) {
			brief := jsString(content)
			c.brief = &brief
		} else if isList {
			var texts []string
			for k := range list {
				block := &list[k]
				if block.Kind() == blockText {
					texts = append(texts, jsString(block.Text))
				}
			}
			if len(texts) != 0 {
				brief := strings.Join(texts, "\n")
				c.brief = &brief
			}
		}
	}
	if isString(content) {
		c.seq = append(
			c.seq,
			event{cat: textCat, chars: float64(utf16Len(jsString(content))), ts: ts, trig: trig},
		)
		return
	}
	for k := range list {
		block := &list[k]
		switch block.Kind() {
		case "tool_result":
			c.seq = append(c.seq, a.toolResult(c, block, ts, toolUses))
		case blockText:
			c.seq = append(
				c.seq,
				event{cat: textCat, chars: float64(utf16Len(jsString(block.Text))), ts: ts, trig: trig},
			)
		case "image":
			c.seq = append(c.seq, event{cat: textCat, chars: 6000, ts: ts, trig: "user prompt"})
		}
	}
}

func (a *auditor) toolResult(
	c *collected, block *transcript.ContentBlock, ts float64, toolUses map[string]toolUse,
) event {
	use, known := toolUses[keyString(block.ToolUseID)]
	name := "?"
	if known && use.name != "" {
		name = use.name
	}
	result := event{
		cat: catOther, chars: resultChars(block.Content), ts: ts, trig: triggerToolResult, tool: name,
		err: truthy(block.IsError),
	}
	if known && !math.IsNaN(ts) {
		result.dur = math.Max(0, ts-use.ts)
	}
	stats := &c.stats
	switch {
	case name == toolRead:
		result.target = inputString(use.input, "file_path")
		if stats.firstEditCall == 0 {
			stats.readsBeforeEdit++
		}
		result.cat = catReadFirst // replay classifies repeats where context resets are known
		c.seenReads[result.target] = true
	case name == toolBash:
		full := collapseSpaces(inputString(use.input, "command"))
		result.target = utf16Slice(full, 0, 140)
		result.cat = bashCategory(full)
		if result.cat == catBashTest {
			stats.tests++
			text := jsString(block.Content)
			if !isString(block.Content) {
				raw := block.Content
				if !truthy(raw) {
					raw = json.RawMessage(`""`)
				}
				text, _ = jsvalue.StringifyRaw(raw)
			}
			if result.err || testFail.MatchString(utf16Slice(text, 0, 40000)) {
				stats.testFails++
			}
			stats.testCmd.bump(utf16Slice(cdPrefix.ReplaceAllString(full, ""), 0, 200), 1)
		}
		if result.cat == catBashRead && stats.firstEditCall == 0 {
			stats.readsBeforeEdit++
		}
		c.allCmd[result.target]++
	case name == "Edit" || name == "Write" || name == "MultiEdit" || name == "NotebookEdit":
		result.cat = catEdit
		result.target = inputString(use.input, "file_path")
		stats.edits++
		stats.editFiles.bump(result.target, 1)
		if stats.firstEditCall == 0 {
			stats.firstEditCall = float64(c.order)
		}
	case name == "Grep" || name == "Glob" || name == "LS":
		if stats.firstEditCall == 0 {
			stats.readsBeforeEdit++
		}
		result.cat = catGrep
		result.target = inputString(use.input, "pattern", "path")
	case name == "Agent" || name == "Task":
		result.cat = catAgent
		result.target = inputString(use.input, "subagent_type", "description")
	case name == "Skill":
		result.cat = catSkill
		result.target = inputString(use.input, "skill")
	case strings.HasPrefix(name, "mcp__") || strings.HasPrefix(name, "Web"):
		result.cat = catMCP
	}
	return result
}
