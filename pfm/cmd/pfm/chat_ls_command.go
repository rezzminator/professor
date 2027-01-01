package main

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/gitroot"
	"github.com/rezzminator/professor/pfm/internal/link"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/transcript"
)

const chatLSUsage = "usage: pfm chat ls [--all|-a|all] [--json] | --reap\n" +
	"List running chats in this repo here and on linked machines; --all includes every repo.\n" +
	"--json prints one JSON object; --reap instead ends empty pfm tmux servers."

// runChatLS is `pfm chat ls`: the running, unkilled chats of this repo and each link's same-named one (--all: every
// chat), led by machine; this machine's rows print before any link answers, --json waits for every link.
func runChatLS(args []string, stdout, stderr io.Writer, clk clock.Clock, runtimes ...commandRuntime) int {
	clk = defaultClock(clk)
	all, asJSON := false, false
	for _, arg := range args {
		switch arg {
		case "--all", "-a", "all":
			all = true
		case "--json":
			asJSON = true
		case helpFlag, "-h":
			fmt.Fprintln(stdout, chatLSUsage)
			return 0
		default:
			fmt.Fprintf(stderr, "pfm chat ls: unexpected argument %q; --reap must stand alone\n%s\n", arg, chatLSUsage)
			return 2
		}
	}
	request := chatrouter.ChatsRequest{Lost: true}
	if !all {
		directory, err := os.Getwd()
		if err != nil {
			fmt.Fprintf(stderr, "pfm chat ls: read the current directory: %v; listing every repo\n", err)
			all = true
		} else {
			request.Repo = gitroot.RepoRoot(directory)
		}
	}
	runtime := firstRuntime(runtimes)
	links := runtimeLinks(runtime)
	remote := make(chan []link.Outcome[link.Listing], 1)
	go func() {
		remote <- listAcrossLinks(context.Background(), clk, links, all, filepath.Base(request.Repo))
	}()
	rows, listed, err := listLocalChats(context.Background(), runtime, request, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "pfm chat ls: %v\n", err)
		return 1
	}
	self, err := link.SelfName(links, paths.OSEnv{})
	if err != nil {
		fmt.Fprintf(stderr, "pfm chat ls: %v\n", err)
		self = "?"
	}
	for index := range rows {
		rows[index].Machine = self
	}
	width := 0 // of the machine column: known before any link answers
	if len(rows) > 0 {
		width = len(self)
	}
	for _, named := range link.Sorted(links) {
		width = max(width, len(named.Name))
	}
	if !asJSON { // this machine's rows never wait for a link
		title := "live chats in this repo (machine · name · session · state · herdr · last activity):"
		if all {
			title = "live chats everywhere (machine · name · session · state · herdr · dir · last activity):"
		}
		fmt.Fprintln(stdout, title)
		printChatRows(stdout, rows, all, width)
	}
	local := len(rows)
	outcomes := <-remote
	var failures []link.Failure
	for _, outcome := range outcomes {
		if outcome.Err != nil {
			failures = append(failures, link.Failure{Machine: outcome.Link, Error: outcome.Err.Error()})
			continue
		}
		for _, line := range strings.Split(strings.TrimSpace(outcome.Value.Stderr), "\n") {
			if line != "" {
				fmt.Fprintf(stderr, "pfm chat ls: %s: %s\n", outcome.Link, line)
			}
		}
		rows = append(rows, outcome.Value.Chats...)
	}
	code := 0
	if len(listed.Warnings) > 0 || len(failures) > 0 {
		code = 1
	}
	if asJSON {
		if err := link.WriteListingJSON(stdout, rows, failures); err != nil {
			fmt.Fprintf(stderr, "pfm chat ls: %v\n", err)
			return 1
		}
		return code
	}
	printChatRows(stdout, rows[local:], all, width)
	if len(rows) == 0 {
		fmt.Fprintln(stdout, "  (none)")
	}
	if listed.Elsewhere > 0 {
		fmt.Fprintf(stdout, "  (+%d live in other dirs — pfm chat ls --all to see them)\n", listed.Elsewhere)
	}
	if listed.KilledCount > 0 {
		fmt.Fprintf(stdout, "  (+%d killed — pfm ls --killed to manage)\n", listed.KilledCount)
	}
	for _, failure := range failures {
		fmt.Fprintln(stdout, failure.Error)
	}
	return code
}

// listAcrossLinks asks every link for its chats at once, each bounded by link.ListTimeout: the one
// fan-out the shell listing and the MCP ls share.
func listAcrossLinks(
	ctx context.Context, clk clock.Clock, links config.LinkConfig, all bool, repoName string,
) []link.Outcome[link.Listing] {
	client := link.NewClient(commandRunner)
	return link.Each(ctx, clk, link.ListTimeout, link.Sorted(links),
		func(ctx context.Context, name string, target config.Link) (link.Listing, error) {
			return client.ListChats(ctx, name, target, all, repoName)
		})
}

// runtimeLinks is the machine config's links, none without a runtime.
func runtimeLinks(runtime *commandRuntime) config.LinkConfig {
	if runtime == nil {
		return config.LinkConfig{}
	}
	return runtime.Config.LinkConfig
}

// listLocalChats is this machine's `chat ls` rows, the one build the human listing and a link's ls
// share. What could not be read is written to stderr and left in the result's Warnings.
func listLocalChats(
	ctx context.Context, runtime *commandRuntime, request chatrouter.ChatsRequest, stderr io.Writer,
) ([]link.Chat, chatrouter.Chats, error) {
	listed, err := chatVerbs(runtime).Chats(ctx, request)
	if err != nil {
		return nil, listed, err
	}
	for _, warning := range listed.Warnings {
		fmt.Fprintln(stderr, warning)
	}
	home := ""
	if runtime != nil {
		home = runtime.Paths.Home
	}
	rows := make([]link.Chat, 0, len(listed.Rows))
	for index := range listed.Rows {
		row := &listed.Rows[index]
		directory := row.Directory
		if home != "" {
			directory = strings.Replace(directory, home, "~", 1)
		}
		// Name is the actionable identity; the tmux session stays second so parsers lose no information.
		rows = append(rows, link.Chat{
			Name: row.Name, Session: row.Session, State: row.State, Presence: row.Presence,
			Dir: directory, LastPrompt: row.LastPrompt, Note: row.LostNote,
			Address: cmp.Or(row.SessionID, row.ChatID), Nameless: row.Nameless,
		})
	}
	return rows, listed, nil
}

func printChatRows(stdout io.Writer, rows []link.Chat, all bool, width int) {
	for index := range rows {
		row := &rows[index]
		location := row.Presence + "  "
		if all {
			location += row.Dir + "  "
		}
		fmt.Fprintf(
			stdout,
			"  %-*s %-28s %-24s %-7s %s%s\n",
			width,
			row.Machine,
			transcript.Truncate(
				row.Name,
				28,
			),
			row.Session,
			row.State,
			location,
			transcript.Truncate(row.LastPrompt, 64),
		)
		if row.Note != "" {
			fmt.Fprintf(stdout, "    loss note: %s\n", row.Note)
		}
	}
}
