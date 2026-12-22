package chatrouter

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	pfmchat "github.com/rezzminator/professor/pfm/internal/chat"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/gitroot"
	"github.com/rezzminator/professor/pfm/internal/link"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// Command is one pfm chat command line run through crosschat and printed in pfm's shapes.
type Command struct {
	Runtime        pfmconfig.Runtime
	Runner         deps.Runner
	Launch         LaunchDoors
	Stdin          io.Reader
	Stdout, Stderr io.Writer
	// Remote and Print are `chat ls`'s: pfm's own fan-out over the links, and pfm's row printer.
	Remote func(ctx context.Context, all bool, repoName string) []link.Outcome[link.Listing]
	Print  func(stdout io.Writer, rows []link.Chat, all bool)
}

// Dispatch is the chat router ahead of pfm's verb switch: with chat.router (or PFM_CHAT_ROUTER) at
// crosschat, a verb crosschat's form can express runs there. handled false is pfm's own code to run:
// the switch at pfm, a verb or flag kept in pfm, or crosschat's exit 4 or 9. A switch set to neither
// value fails a verb crosschat could run, and leaves every other verb pfm's.
func (command Command) Dispatch(ctx context.Context, verb string, args []string) (code int, handled bool) {
	router, on, pickErr := Pick(paths.OSEnv{}.Get, command.Runtime.Config.Chat, command.Runner)
	if !on && pickErr == nil {
		return 0, false
	}
	parsed, ok := ParseVerb(verb, args)
	if !ok {
		return 0, false
	}
	if pickErr != nil {
		fmt.Fprintf(command.Stderr, "pfm chat %s: %v\n", verb, pickErr)
		return 1, true
	}
	inputs := Inputs{}
	if self, scoped := pfmchat.ScopedSelf(ctx); scoped {
		inputs.Caller = self.ID
	}
	if verb == verbNew {
		if inputs.Launch, ok = ResolveLaunch(ctx, parsed, command.Runtime, command.Launch); !ok {
			return 0, false
		}
	}
	request, ok := RequestFor(parsed, inputs)
	if !ok {
		return 0, false
	}
	return command.run(ctx, router, parsed, request)
}

// run runs request, parsed's verb; handled false is crosschat's exit 4 or 9, pfm's own code to run.
func (command Command) run(ctx context.Context, router Router, parsed Parsed, request Request) (int, bool) {
	switch {
	case parsed.Verb == "ls":
		return command.list(ctx, router, parsed)
	case request.Exec:
		code, fellThrough, err := router.Run(ctx, request, command.Stdin, command.Stdout, command.Stderr)
		return command.done(parsed, code, err), !fellThrough
	}
	answer, fellThrough, err := router.Ask(ctx, request)
	if fellThrough || err != nil {
		return command.done(parsed, 0, err), !fellThrough
	}
	if parsed.Verb == verbAsk && answer.Exit == askSuperseded {
		return command.superseded(parsed, request, answer), true
	}
	if parsed.Verb == verbSchedule && answer.Exit == 0 {
		text, err := ScheduleOutput(parsed.Positional[0], parsed.Has(flagJSON), answer)
		if err != nil {
			return command.done(parsed, 0, err), true
		}
		answer.Text = text
	}
	if parsed.Verb == verbCall && parsed.Has("to") && answer.Exit == 1 && broadcastRefused(answer.JSON) {
		answer.Exit = pfmcall.CodeUndelivered // pfm's broadcast exits 6 when any target did not take it
	}
	out := command.Stdout
	if answer.Failed {
		out = command.Stderr
	}
	if answer.Text != "" && !strings.HasSuffix(answer.Text, "\n") {
		answer.Text += "\n"
	}
	if _, err := io.WriteString(out, answer.Text); err != nil {
		return command.done(parsed, 0, fmt.Errorf("write crosschat's answer: %w", err)), true
	}
	return answer.Exit, true
}

// askSuperseded is crosschat's ask exit for an answer another message may own, pfm's exit for it too.
const askSuperseded = 7

// superseded is an ask answered while another message reached the chat: pfm prints the answer on
// stdout alone and the warning on stderr, where crosschat's text mixes them in one failed result.
func (command Command) superseded(parsed Parsed, request Request, answer Answer) int {
	var turn struct {
		Answer string `json:"answer"`
	}
	if err := json.Unmarshal(answer.JSON, &turn); err != nil {
		return command.done(parsed, 0, fmt.Errorf("read crosschat ask --json: %w", err))
	}
	if turn.Answer != "" {
		fmt.Fprintln(command.Stdout, turn.Answer)
	}
	words, _ := request.Args[keyArgs].([]string)
	fmt.Fprintf(command.Stderr, "pfm chat ask: another message reached %s while this one was waiting — "+
		"the answer above is the newest one, and may be theirs\n", words[0])
	return askSuperseded
}

// broadcastRefused reports whether a broadcast call's result names a target that did not take the
// message: crosschat exits 1 for it, where pfm's broadcast exits CodeUndelivered.
func broadcastRefused(data json.RawMessage) bool {
	var each struct {
		Targets []struct {
			Error string `json:"error"`
		} `json:"targets"`
	}
	if json.Unmarshal(data, &each) != nil {
		return false
	}
	for _, target := range each.Targets {
		if target.Error != "" {
			return true
		}
	}
	return false
}

// done is code, or exit 1 with err on stderr under the verb's name.
func (command Command) done(parsed Parsed, code int, err error) int {
	if err == nil {
		return code
	}
	fmt.Fprintf(command.Stderr, "pfm chat %s: %v\n", parsed.Verb, err)
	return 1
}

// list is `chat ls`: this machine's rows from crosschat, every link's from pfm's own fan-out,
// rendered as pfm's ls renders them (`--json`'s shape unchanged).
func (command Command) list(ctx context.Context, router Router, parsed Parsed) (int, bool) {
	all := parsed.Has(flagAll) || parsed.Has("a") || len(parsed.Positional) == 1
	repo := ""
	if !all {
		directory, err := os.Getwd()
		if err != nil {
			fmt.Fprintf(command.Stderr, "pfm chat ls: read the current directory: %v; listing every repo\n", err)
			all = true
		} else {
			repo = gitroot.RepoRoot(directory)
		}
	}
	remote := make(chan []link.Outcome[link.Listing], 1)
	go func() { remote <- command.Remote(ctx, all, filepath.Base(repo)) }()
	answer, fellThrough, err := router.Ask(ctx, Request{Tool: "ls", Args: map[string]any{flagJSON: true}})
	outcomes := <-remote
	if fellThrough {
		return 0, false
	}
	if err == nil && answer.Exit != 0 {
		err = fmt.Errorf("crosschat ls exited %d: %s", answer.Exit, strings.TrimSpace(answer.Text))
	}
	self, selfErr := link.SelfName(command.Runtime.Config.LinkConfig, paths.OSEnv{})
	if selfErr != nil {
		fmt.Fprintf(command.Stderr, "pfm chat ls: %v\n", selfErr)
		self = "?"
	}
	var rows []link.Chat
	if err == nil {
		rows, err = Listing(answer.JSON, self, command.Runtime.Paths.Home, func(directory string) bool {
			return repo == "" || gitroot.RepoRoot(directory) == repo
		})
	}
	var failures []link.Failure
	if err != nil { // this machine's rows are missing; every link's still list
		failures = append(failures, link.Failure{Machine: self, Error: fmt.Sprintf("%s: %v", self, err)})
	}
	for _, outcome := range outcomes {
		if outcome.Err != nil {
			failures = append(failures, link.Failure{Machine: outcome.Link, Error: outcome.Err.Error()})
			continue
		}
		rows = append(rows, outcome.Value.Chats...)
	}
	code := 0
	if len(failures) > 0 {
		code = 1
	}
	if parsed.Has(flagJSON) {
		return command.done(parsed, code, link.WriteListingJSON(command.Stdout, rows, failures)), true
	}
	if all {
		fmt.Fprintln(
			command.Stdout,
			"live chats everywhere (machine · name · session · state · herdr · dir · last activity):",
		)
	} else {
		fmt.Fprintln(
			command.Stdout,
			"live chats in this repo (machine · name · session · state · herdr · last activity):",
		)
	}
	command.Print(command.Stdout, rows, all)
	if len(rows) == 0 {
		fmt.Fprintln(command.Stdout, "  (none)")
	}
	for _, failure := range failures {
		fmt.Fprintln(command.Stdout, failure.Error)
	}
	return code, true
}
