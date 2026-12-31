//go:build journey

package journey

import (
	"encoding/json"
	"fmt"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/rezzminator/professor/pfm/journey/harness"
)

// unsignedFromOwner is what a plain terminal's `pfm chat call --allow-unsigned` prints on stderr: it
// is no chat, so it derives no sender, and it says the recipient cannot verify it.
const unsignedFromOwner = "WARNING: sent UNSIGNED (--allow-unsigned) — this process derived no identity of " +
	"its own, so the recipient cannot verify who sent this and should not act on it. If this ran DETACHED " +
	"(setsid/nohup/disowned), that is why: detaching severs the process chain the handle is recovered from. Send " +
	"from the chat itself, or state it: CHAT_SENDER_SESSION=$(pfm whoami) CHAT_SENDER_LABEL=<label> <command>.\n"

// unsignedFooter is what a message no chat signed carries after its text: the shell's user, whom the
// journey runs as.
var unsignedFooter = func() string {
	owner, err := user.Current()
	if err != nil {
		panic(fmt.Sprintf("the journey's own user: %v", err))
	}
	return "\n\n— crosschat message from a shell (" + owner.Username + "); it has no reply address."
}()

// crosschatSignature is what a message carries after its text: the Claude chat that sent it, called name in
// project, and how to answer it.
func crosschatSignature(name, project string) string {
	return fmt.Sprintf("\n\n— crosschat message from %[1]q (claude, %[2]s). To answer, use crosschat's message tool "+
		"with to %[1]q.", name, filepath.Base(project))
}

// askSignature is what a question carries after its text: its asker waits for the turn's own answer.
func askSignature(name, project string) string {
	return fmt.Sprintf("\n\n— crosschat message from %[1]q (claude, %[2]s). The sender is waiting for this turn's "+
		"answer: just answer, no tool call needed.", name, filepath.Base(project))
}

// condensed is text as pfm's one-line views show it, every run of line breaks one space.
func condensed(text string) string { return lineBreaks.ReplaceAllString(text, " ") }

var lineBreaks = regexp.MustCompile(`\s*\n\s*`)

// waitsForReopen is the receipt of a call to a chat that is not running.
func waitsForReopen(name string) string {
	return "queued to " + name + ": the receiver is not running; it gets the message when it is resumed"
}

// call: from his plain terminal the owner calls the child with a message that makes it answer; pfm
// prints that the child has it, the reply paints in the child's tab, and the
// child's transcript grows by exactly the one unsigned user record and its answer, every earlier entry
// unchanged (escape chat-mesh/call-from-cli, delivered once to its actual pane). Then he leaves a draft
// in the child's composer and calls again: the child answers that call too and the draft stays in the
// composer; he deletes it.
func call(c *harness.Ctx, s State) State {
	term, owner := c.Terminal(s.Term), c.Terminal(meshOwner)
	child := s.Mesh.ChildName
	term.Press(harness.Ctrl('b'), harness.Key("n"))
	term.WaitScreen("the child's tab", func(screen string) bool {
		return strings.Contains(screen, "until_gone") && !strings.Contains(screen, "spawn a child")
	})
	before := entries(c, child)
	pong := c.Unique("pong")
	message := directive(turnStep(pong))
	out, errs, code := typedRun(c, owner, "call", "pfm chat call --allow-unsigned "+child+" "+shellQuote(message))
	if delivered := callReceipt(child); code != 0 || !delivered.MatchString(strings.TrimSuffix(out, "\n")) ||
		!strings.HasSuffix(out, "\n") ||
		errs != unsignedFromOwner {
		c.Failf("pfm chat call %s: exit %d, stdout %q, stderr %q; want exit 0, stdout matching %s, stderr %q",
			child, code, out, errs, delivered, unsignedFromOwner)
	}
	c.Logf("pfm chat call %s: %s", child, strings.TrimSpace(out))
	term.WaitFor("⏺ " + pong)
	after := entries(c, child)
	grown := append(slices.Clone(before), entry{"user", message + unsignedFooter}, entry{"assistant", pong})
	if !slices.Equal(after, grown) {
		c.Failf("%s's transcript after one call = %+v, want %+v", child, after, grown)
	}

	// Herdr marks the turn over once its hook lands, later than the paint on a loaded machine; a call
	// meeting a working agent takes Herdr's raw path, whose refusal words it differently.
	c.Poll("Herdr status idle for "+s.Mesh.ChildPane, func() (bool, string) {
		got := herdrStatus(c, s, s.Mesh.ChildPane)
		return got == "idle", "status " + got
	})
	draft, over := c.Unique("draft"), c.Unique("over")
	term.Type(draft)
	term.WaitFor("❯ " + draft)
	out, errs, code = typedRun(c, owner, "draft-call",
		"pfm chat call --allow-unsigned "+child+" "+shellQuote(directive(turnStep(over))))
	if code != 0 || !callReceipt(child).MatchString(strings.TrimSuffix(out, "\n")) || errs != unsignedFromOwner {
		c.Failf(
			"pfm chat call %s over a draft: exit %d, stdout %q, stderr %q; want exit 0, stdout matching %s, stderr %q",
			child,
			code,
			out,
			errs,
			callReceipt(child),
			unsignedFromOwner,
		)
	}
	grown = append(grown, entry{"user", directive(turnStep(over)) + unsignedFooter}, entry{"assistant", over})
	c.Poll(child+"'s transcript holding the call over the draft", func() (bool, string) {
		got := entries(c, child)
		return slices.Equal(got, grown), fmt.Sprintf("%+v\nwant %+v", got, grown)
	})
	term.WaitScreen("the child's composer keeping the draft "+draft+" after the call", func(screen string) bool {
		return composerLine(screen) == "❯ "+draft
	})
	for range draft {
		term.Press(harness.Backspace)
	}
	term.WaitScreen("the child's composer empty", func(screen string) bool {
		return composerLine(screen) == "❯"
	})
	return s
}

// callReceipt matches pfm's receipt of a call to the chat of that name: delivered, or queued for a chat that
// had not picked it up within the few seconds the call waits, which the transcript then shows.
func callReceipt(name string) *regexp.Regexp {
	name = regexp.QuoteMeta(name)
	return regexp.MustCompile("^(?:delivered to " + name + "|queued to " + name + ": .+)$")
}

// entry is one transcript entry as `pfm chat read --json` prints it, less its time.
type entry struct {
	Role string `json:"role"`
	Text string `json:"text"`
}

// entries is a chat's whole transcript through `pfm chat read --json`, never truncated.
func entries(c *harness.Ctx, name string) []entry {
	out := read(c, "pfm", "chat", "read", name, "--tail", "1000000", "--json")
	var read struct {
		Entries   []entry `json:"entries"`
		Truncated bool    `json:"truncated"`
	}
	if err := json.Unmarshal([]byte(out), &read); err != nil || read.Truncated {
		c.Failf("pfm chat read %s --json: truncated %v, %v:\n%s", name, read.Truncated, err, out)
	}
	return read.Entries
}

// coverageNoise is what Go's coverage runtime, never pfm, prints when two instrumented processes race
// to write one meta-data file.
var coverageNoise = regexp.MustCompile(`(?m)^error: coverage [a-z-]+ emit failed: [^\n]*\n\n?`)

// typedRun types command at term's prompt with its output sent to files under the owner's home, and
// returns its stdout, stderr and exit code.
func typedRun(c *harness.Ctx, term *harness.Terminal, label, command string) (stdout, stderr string, code int) {
	return typedRunWhile(c, term, label, command, func() {})
}

// typedRunWhile is typedRun, calling while once the command is typed and before its exit is awaited.
func typedRunWhile(
	c *harness.Ctx, term *harness.Terminal, label, command string, while func(),
) (stdout, stderr string, code int) {
	base := ownerHome + "/" + c.Unique(label)
	term.Type("{ " + command + "; } >" + base + ".out 2>" + base + ".err" + `; echo "` + label + ` exit=$?"` + "\r")
	while()
	code = shellExit(term, label)
	stdout, stderr = read(c, "cat", base+".out"), coverageNoise.ReplaceAllString(read(c, "cat", base+".err"), "")
	if r := c.Read("rm", base+".out", base+".err"); r.Code != 0 {
		c.Logf("rm %s.{out,err} exited %d: %s", base, r.Code, r.Stderr)
	}
	return stdout, stderr, code
}

// directive is a prompt the fake engine plays as these steps, in one turn.
func directive(steps ...map[string]any) string {
	encoded, err := json.Marshal(steps)
	if err != nil {
		panic(fmt.Sprintf("encode fake-engine steps %v: %v", steps, err))
	}
	return "mock-engine: " + string(encoded)
}

// turnStep is a fake-engine turn that answers reply.
func turnStep(reply string) map[string]any { return map[string]any{"type": "turn", "reply": reply} }

// mcpStep is a fake-engine call of crosschat's MCP tool with input.
func mcpStep(tool string, input map[string]any) map[string]any {
	return map[string]any{"type": "mcp", "tool": tool, "input": input}
}

// shellQuote is text as one single-quoted shell word.
func shellQuote(text string) string { return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'" }

// composerTail is how many of a draft's last bytes composerEnds matches.
const composerTail = 128

// composerEnds reports whether the fake Claude's composer on a Herdr screen ends with typed: the pane's
// rows, each cut of the scrollbar Herdr draws on its right edge (track `▕`, thumb `▐`) once the pane
// scrolls, joined, spaces dropped (a wrapped row's trailing blank is trimmed from the screen), hold
// typed's last composerTail bytes right before the rule under the composer. It is TypeDrawn's condition
// for a draft typed into a chat.
func composerEnds(typed, screen string) bool {
	start := max(0, len(typed)-composerTail)
	for start > 0 && !utf8.RuneStart(typed[start]) {
		start++
	}
	var pane strings.Builder
	for _, line := range strings.Split(screen, "\n") {
		pane.WriteString(strings.TrimRight(paneText(line), " ▕▐"))
	}
	return strings.Contains(strings.ReplaceAll(pane.String(), " ", ""), strings.ReplaceAll(typed[start:], " ", "")+"─")
}

// composerLine is the fake Claude's composer line on a Herdr screen: the pane's text after `❯`.
func composerLine(screen string) string {
	for _, line := range strings.Split(screen, "\n") {
		if text := strings.TrimSpace(paneText(line)); strings.HasPrefix(text, "❯") {
			return text
		}
	}
	return ""
}
