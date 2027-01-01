package chatrouter

import (
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/cli"
)

// PrintChatUsage lists the commands available without opening a connection.
func PrintChatUsage(w io.Writer) {
	fmt.Fprintln(w, "usage: pfm chat <command> [options]")
	fmt.Fprintln(w, "       pfm chat help <command> | pfm chat <command> --help")
	fmt.Fprintln(w, "       use -- before literal arguments, e.g. pfm chat call -- worker --help")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "commands:")
	fmt.Fprintln(w, "  new         start a chat in tmux or Herdr")
	fmt.Fprintln(w, "  open        open a chat by name, socket, or id")
	fmt.Fprintln(w, "  switch      show a chat to the person and keep this one running")
	fmt.Fprintln(w, "  status      inspect state")
	fmt.Fprintln(w, "  last        the chat's last assistant message")
	fmt.Fprintln(w, "  read        read the chat's transcript")
	fmt.Fprintln(w, "  stream      follow the transcript as it is written")
	fmt.Fprintln(w, "  call        deliver a message to the chat")
	fmt.Fprintln(w, "  ask         deliver a message and wait for the answer")
	fmt.Fprintln(w, "  watch       block, reporting IDLE / EXIT / DEAD")
	fmt.Fprintln(w, "  capture     print a live chat's tmux scrollback")
	fmt.Fprintln(w, "  keys        press keys in a live chat's pane (Escape, Enter, C-c, …)")
	fmt.Fprintln(w, "  recover     rebuild a Codex conversation from its rollout")
	fmt.Fprintln(w, "  name        rename a chat and converge its window")
	fmt.Fprintln(w, "  modal       deny a dialog by moving down and pressing Enter")
	fmt.Fprintln(w, "  kill        hide and stop a chat; --exit changes nothing")
	fmt.Fprintln(w, "  unkill      remove a chat kill")
	fmt.Fprintln(w, "  end         stop a running chat")
	fmt.Fprintln(w, "  schedule    recurring or one-time alarms that wake a chat: set | ls | rm")
	fmt.Fprintln(w, "  reload      restart a chat in place under another account, model, effort or cache mode")
	fmt.Fprintln(w, "  space       move this chat into a named Herdr space; no name returns it to its folder's place")
	fmt.Fprintln(w, "  find        locate a transcript using an excerpt file")
	fmt.Fprintln(w, "  save        append transcript and environment snapshot to a file")
	fmt.Fprintln(w, "  branch      fork a Claude or Codex session")
	fmt.Fprintln(w, "  history     show recent messages by session prefix or JSONL path")
	fmt.Fprintln(w, "  ls          list running chats here and on linked machines")
	fmt.Fprintln(w, "  comms       list messages in the communication ledger")
	fmt.Fprintln(w, "  resolve     print a target's socket, session and id")
	fmt.Fprintln(w, "  whoami      alias for pfm whoami")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "targets: seat:<id> is an exact durable native seat, never a label or pane fallback")
	fmt.Fprintln(w, "labels: the prefix seat: is reserved (case-insensitive)")
	fmt.Fprintln(w, "exit codes: 0 done · 1 failure · 2 usage, ambiguous target or lookup failure")
	fmt.Fprintln(w, "            3 chat not running or answer unavailable · 4 no such chat · 5 answer timed out")
	fmt.Fprintln(w, "            6 delivery failed or blocked · 7 answer may belong to another message")
	fmt.Fprintln(w, "            8 model server refused the turn · 10 hosting refused")
}

// MessageWords accepts a delimiter immediately after a positional target.
// If one was already consumed before the target, every later word is data.
func MessageWords(flags *flag.FlagSet, args []string) []string {
	body := flags.Args()[1:]
	if len(body) > 0 && body[0] == "--" && !cli.Terminated(flags, args) {
		return body[1:]
	}
	return body
}

// WantsHelp distinguishes a help request from a literal argument.
// A message is not a second options list. Preserve embedded words (e.g.
// 'explain the -h output'), but reserve a final help word for discovery.
func WantsHelp(verb string, args []string, flags *flag.FlagSet) bool {
	const (
		messageVerb = "call"
		nameVerb    = "name"
	)
	if verb == "reload" {
		return ReloadHelp(args)
	}
	target := false
	for i := 0; i < len(args); i++ {
		word := args[i]
		if word == "--" {
			return false
		}
		if cli.IsHelpFlag(word) {
			return true
		}
		if cli.TakesValue(flags, word) {
			i++
		}
		if len(word) > 1 && word[0] == '-' {
			name, _, _ := strings.Cut(strings.TrimLeft(word, "-"), "=")
			if verb == flagNew && name == nameVerb || verb == messageVerb && name == "to" {
				target = true
			}
			continue
		}
		switch verb {
		case flagNew, messageVerb, "ask", nameVerb:
			if !target {
				target = true
				if verb == flagNew {
					continue
				}
				if i+1 < len(args) && cli.IsHelpFlag(args[i+1]) {
					return true
				}
				if verb == messageVerb && i+1 < len(args) && args[i+1] == "--file" {
					i += 2
					continue
				}
			}
		case "branch":
		default:
			continue
		}
		body := args[i+1:]
		return len(body) > 0 && !slices.Contains(body, "--") && cli.IsHelpFlag(body[len(body)-1])
	}
	return false
}
