package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"

	pfmchat "github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/compose"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/gitroot"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/link"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/transcript"
)

// runChatLS is `pfm chat ls`: chat.List's live, unkilled chats in the current
// directory's repository, or with --all in every repository, then each link's
// chats in a repository of the same directory name, or with --all all of them,
// every row led by its machine. MCP ls's `all` differs: it adds killed and
// background rows as well.
func runChatLS(args []string, stdout, stderr io.Writer, clk clock.Clock, runtimes ...commandRuntime) int {
	clk = defaultClock(clk)
	all, asJSON := false, false
	for _, arg := range args {
		switch arg {
		case "--all", "-a", "all":
			all = true
		case "--json":
			asJSON = true
		default:
			fmt.Fprintln(
				stderr,
				"usage: pfm chat ls [--all] [--json] | --reap  (--all: chats in every repo; --json: one JSON object; "+
					"--reap: end empty pfm tmux servers)",
			)
			return 2
		}
	}
	request := pfmchat.ListRequest{View: compose.AllView, LiveOnly: true, ReadOnly: true}
	if !all {
		directory, err := os.Getwd()
		if err != nil {
			fmt.Fprintf(stderr, "pfm chat ls: read the current directory: %v; listing every repo\n", err)
			all, request.NoCurrentDir = true, true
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
	rows, listed, err := listLocalChats(runtime, request, "", clk.Now(), stderr)
	outcomes := <-remote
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
	if len(listed.Errors) > 0 || len(failures) > 0 {
		code = 1
	}
	if asJSON {
		if err := link.WriteListingJSON(stdout, rows, failures); err != nil {
			fmt.Fprintf(stderr, "pfm chat ls: %v\n", err)
			return 1
		}
		return code
	}
	if all {
		fmt.Fprintln(stdout, "live chats everywhere (machine · name · session · state · herdr · dir · last activity):")
	} else {
		fmt.Fprintln(stdout, "live chats in this repo (machine · name · session · state · herdr · last activity):")
	}
	printChatRows(stdout, rows, all)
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

// listLocalChats is this machine's `chat ls` rows, the one build the human listing and a link's
// ls share: with repoName, only rows whose repository directory has that name. Partial failures
// are written to stderr and left in the result's Errors.
func listLocalChats(
	runtime *commandRuntime,
	request pfmchat.ListRequest,
	repoName string,
	now time.Time,
	stderr io.Writer,
) (
	[]link.Chat, pfmchat.ListResult, error,
) {
	// The process answers this one listing and ends: collecting its garbage a
	// third as often spends a little memory it is about to give back.
	defer debug.SetGCPercent(debug.SetGCPercent(300))
	listed, statuses, inspectErrs, err := pfmchat.ListInspected(context.Background(), runtime, request, now, stderr)
	if err != nil {
		return nil, listed, err
	}
	for _, failure := range listed.Errors {
		fmt.Fprintln(stderr, failure)
	}
	rows := make([]link.Chat, 0, len(listed.Rows))
	for index := range listed.Rows {
		row := &listed.Rows[index]
		if inspectErrs[index] != nil {
			fmt.Fprintf(stderr, "pfm chat ls: inspect %s: %v\n", row.Name, inspectErrs[index])
		}
		if repoName != "" && link.RepoName(row.CWD) != repoName {
			continue
		}
		state := pfmchat.ListedState(*row, func() (headless.Status, error) {
			return statuses[index], inspectErrs[index]
		})
		// Name is the actionable identity; retain the raw tmux session second
		// so parsers lose no information.
		handle := row.Socket
		if row.SessionName != "" {
			handle = row.SessionName
		}
		rows = append(rows, link.Chat{
			Name: row.ListedName(), Session: handle, State: state, Presence: listed.PresenceOf(index),
			Dir: strings.Replace(row.CWD, listed.Home, "~", 1), LastPrompt: row.LastPrompt, Note: row.LostNote,
			Address: pfmchat.FromRow(*row).Handle(),
		})
	}
	return rows, listed, nil
}

func printChatRows(stdout io.Writer, rows []link.Chat, all bool) {
	width := 0
	for index := range rows {
		width = max(width, len(rows[index].Machine))
	}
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
