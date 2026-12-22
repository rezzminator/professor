package link

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/rezzminator/professor/pfm/internal/cli"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/naming"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// VerbComms is `pfm chat comms`, the chat verb that reads a machine's message ledger.
const VerbComms = "comms"

// commsMessage is one message between chats in `pfm chat comms --json`.
type commsMessage struct {
	Machine string      `json:"machine"`
	At      string      `json:"at"`
	Kind    string      `json:"kind"`
	From    commsSender `json:"from"`
	To      commsTarget `json:"to"`
	Message string      `json:"message"`
}

type commsSender struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Session string `json:"session"`
}

type commsTarget struct {
	Target string `json:"target"`
	Socket string `json:"socket"`
	Pane   string `json:"pane"`
}

// commsListing is the command's JSON; a machine in Failures was not read, which is never "no messages".
type commsListing struct {
	Messages []commsMessage `json:"messages"`
	Failures []Failure      `json:"failures"`
}

// Comms is `pfm chat comms`: the messages chats sent in the window, from this machine's comms
// ledger and with --all from each link's too, ordered by machine, newest first within one.
func Comms(
	args []string, stdout, stderr io.Writer, clk clock.Clock, links config.LinkConfig, values paths.Values,
	runner deps.Runner,
) int {
	flags := cli.NewFlagSet("chat comms", "usage: pfm chat comms [--all] [--since 24h] [--json]", stderr)
	all := flags.Bool("all", false, "every linked machine too")
	since := flags.Duration("since", 24*time.Hour, "how far back")
	asJSON := flags.Bool("json", false, "one JSON object")
	if code, ok := cli.ParseFlags(flags, args); !ok {
		return code
	}
	if flags.NArg() != 0 || *since <= 0 {
		flags.Usage()
		return 2
	}
	self, err := SelfName(links, paths.OSEnv{})
	if err != nil {
		fmt.Fprintf(stderr, "pfm chat comms: %v\n", err)
		self = "?"
	}
	var outcomes []Outcome[[]commsMessage]
	if *all {
		client := NewClient(runner)
		outcomes = Each(context.Background(), clk, ListTimeout, Sorted(links),
			func(ctx context.Context, name string, target config.Link) ([]commsMessage, error) {
				return remoteComms(ctx, client, name, target, *since)
			})
	}
	listing := commsListing{Messages: []commsMessage{}, Failures: []Failure{}}
	local, err := localComms(context.Background(), values, clk.Now().Add(-*since))
	if err != nil {
		listing.Failures = append(listing.Failures, Failure{Machine: self, Error: err.Error()})
	}
	for _, outcome := range outcomes {
		if outcome.Err != nil {
			listing.Failures = append(listing.Failures,
				Failure{Machine: outcome.Link, Error: outcome.Err.Error()})
			continue
		}
		listing.Messages = append(listing.Messages, outcome.Value...)
	}
	for index := range local {
		local[index].Machine = self
	}
	listing.Messages = append(listing.Messages, local...)
	// Links first, then this machine; the stable sort keeps that order between equal machines.
	slices.SortStableFunc(listing.Messages, func(a, b commsMessage) int {
		return strings.Compare(a.Machine, b.Machine)
	})
	code := 0
	if len(listing.Failures) > 0 {
		code = 1
	}
	if *asJSON {
		if err := json.NewEncoder(stdout).Encode(listing); err != nil {
			fmt.Fprintf(stderr, "pfm chat comms: write the listing: %v\n", err)
			return 1
		}
		return code
	}
	for index := range listing.Messages {
		message := &listing.Messages[index]
		from := message.From.Name
		if from == "" {
			from = message.From.ID
		}
		fmt.Fprintf(stdout, "%s  %s  %s -> %s  %q\n",
			message.Machine, message.At, from, message.To.Target, message.Message)
	}
	for _, failure := range listing.Failures {
		fmt.Fprintf(stdout, "%s: not read: %s\n", failure.Machine, failure.Error)
	}
	return code
}

// localComms reads this machine's ledger; a machine that never wrote one has no messages.
func localComms(ctx context.Context, values paths.Values, since time.Time) (messages []commsMessage, err error) {
	if _, statErr := os.Stat(values.StateDB); errors.Is(statErr, fs.ErrNotExist) {
		return nil, nil
	}
	state, err := fleetdb.OpenSharedStateUnlessOlder(ctx, values)
	if err != nil {
		return nil, fmt.Errorf("open the comms ledger: %w", err)
	}
	defer func() {
		if closeErr := state.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("close the comms ledger: %w", closeErr))
		}
	}()
	events, err := state.CommsSince(ctx, since.UnixNano(), math.MaxInt32)
	if err != nil {
		return nil, fmt.Errorf("read the comms ledger: %w", err)
	}
	for index := range events {
		event := &events[index]
		name := event.SenderLabel
		if naming.StandIn(name) {
			name = ""
		}
		messages = append(messages, commsMessage{
			At:      time.Unix(0, event.AtNS).UTC().Format(time.RFC3339Nano),
			Kind:    event.Kind,
			From:    commsSender{ID: event.SenderUUID, Name: name, Session: event.SenderSession},
			To:      commsTarget{Target: event.Target, Socket: event.ReceiverSocket, Pane: event.ReceiverPane},
			Message: event.Message,
		})
	}
	return messages, nil
}

// remoteComms asks one link for its own messages; a refusal or an unreadable answer is an error.
func remoteComms(
	ctx context.Context, client *Client, name string, target config.Link, since time.Duration,
) ([]commsMessage, error) {
	response, err := client.Chat(ctx, name, target, VerbComms, "--since", since.String(), "--json")
	if err != nil {
		return nil, err
	}
	var listing commsListing
	if err := json.Unmarshal([]byte(response.Stdout), &listing); err != nil {
		return nil, fmt.Errorf("%s: comms answered exit %d with no listing: %s",
			name, response.Exit, strings.TrimSpace(response.Error+" "+response.Stderr))
	}
	if len(listing.Failures) > 0 {
		return nil, fmt.Errorf("%s: %s", name, listing.Failures[0].Error)
	}
	for index := range listing.Messages {
		listing.Messages[index].Machine = name
	}
	return listing.Messages, nil
}
