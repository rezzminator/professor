package mockengine

import "strings"

// How crosschat writes the messages it hands over (plugins/crosschat/internal/envelope): the line between two
// delivered at once, and the start of the line naming a message's sender.
const (
	mailSeparator = "\n-----\n"
	mailFooter    = "\n— crosschat message from "
)

// stopBlockCap is how many blocks in a row Claude Code (2.1.358) goes on for: it runs the Stop hooks a ninth time,
// drops their block and ends the turn.
// shortcut: Codex, whose limit is not known, shares it, when a test needs Codex's own.
const stopBlockCap = 8

// blocks reports whether an answer stops the prompt or the turn's end, and why: exit 2 with its stderr, or the
// decision of a hook that succeeded.
func (answer hookAnswer) blocks() (bool, string) {
	if answer.exitCode == 2 {
		return true, answer.stderr
	}
	return answer.exitCode == 0 && answer.Decision == "block", answer.Reason
}

// goOn queues what the blocking answers of a turn's Stop hooks told the model, the turn that goes on with it, and
// returns that text, "" when the turn ends. The model answers all of it at once; the fake plays the first text, then
// each further message that carries a directive of its own.
func (proc *process) goOn(answers []hookAnswer) string {
	var reasons []string
	for index := range answers {
		if blocked, reason := answers[index].blocks(); blocked {
			reasons = append(reasons, reason)
		}
	}
	if len(reasons) == 0 || proc.stopBlocks == stopBlockCap {
		proc.stopBlocks = 0
		return ""
	}
	proc.stopBlocks++
	told := strings.Join(reasons, mailSeparator)
	for index, message := range strings.Split(told, mailSeparator) {
		if index == 0 || strings.Contains(message, inlineMarker) {
			proc.unplayed = append(proc.unplayed, message)
		}
	}
	return told
}

// queueMail queues the scripted messages crosschat put into text and reports whether there was one. Other text is
// left alone: a hook's context may quote a prompt already played.
func (proc *process) queueMail(text string) (queued bool) {
	for _, message := range strings.Split(text, mailSeparator) {
		if strings.Contains(message, inlineMarker) && strings.Contains(message, mailFooter) {
			proc.unplayed, queued = append(proc.unplayed, message), true
		}
	}
	return queued
}

// answering is the script that answers prompt; the further messages crosschat delivered in it are queued behind.
func (proc *process) answering(prompt string) *script {
	if first, further, _ := strings.Cut(prompt, mailSeparator); proc.queueMail(further) {
		prompt = first
	}
	return proc.script.forPrompt(prompt)
}

// nextUnplayed takes the oldest queued text; false when none is left.
func (proc *process) nextUnplayed() (string, bool) {
	if len(proc.unplayed) == 0 {
		return "", false
	}
	next := proc.unplayed[0]
	proc.unplayed = proc.unplayed[1:]
	return next, true
}
