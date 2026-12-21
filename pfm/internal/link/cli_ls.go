package link

import (
	"context"
	"fmt"
	"io"
	"maps"
	"strconv"
	"text/tabwriter"

	"github.com/rezzminator/professor/pfm/internal/config"
)

func runLs(ctx context.Context, args []string, stdout, stderr io.Writer, d Deps) int {
	if len(args) != 0 {
		return usage(stderr)
	}
	links := Sorted(d.Config.LinkConfig)
	if len(links) == 0 {
		fmt.Fprintln(stdout, "no links (pfm link add [name] {ssh-host})")
		return 0
	}
	outcomes := Each(
		ctx,
		d.Clock,
		ListTimeout,
		links,
		func(ctx context.Context, name string, link config.Link) (config.Link, error) {
			response, err := d.Client.Call(ctx, name, link, VerbHello)
			link.Protocol, link.Version = response.Protocol, response.Version
			return link, err
		},
	)
	return report(stdout, outcomes)
}

func runTest(ctx context.Context, args []string, stdout, stderr io.Writer, d Deps) int {
	links := Sorted(d.Config.LinkConfig)
	if len(args) > 1 {
		return usage(stderr)
	}
	if len(args) == 1 {
		link, ok := d.Config.Links[args[0]]
		if !ok {
			return unknownLink(stderr, "test", args[0])
		}
		links = []Named{{Name: args[0], Link: link}}
	}
	if len(links) == 0 {
		fmt.Fprintln(stdout, "no links (pfm link add [name] {ssh-host})")
		return 0
	}
	outcomes := Each(
		ctx,
		d.Clock,
		ProbeTimeout,
		links,
		func(ctx context.Context, name string, link config.Link) (config.Link, error) {
			return d.Client.Probe(ctx, name, link.Host)
		},
	)
	updated := maps.Clone(d.Config.Links)
	for _, outcome := range outcomes {
		found := outcome.Value
		if found.PFM == "" {
			continue
		}
		if found.Self == "" {
			// The path answered but no hello decoded: keep what the link last recorded, the path moved.
			kept := d.Config.Links[outcome.Link]
			kept.PFM = found.PFM
			found = kept
		}
		updated[outcome.Link] = found
	}
	if err := config.WriteLinks(d.Config, d.Config.Self, updated); err != nil {
		fmt.Fprintf(stderr, "pfm link test: %v\n", err)
		return 1
	}
	return report(stdout, outcomes)
}

// report prints each answered link's row, then one line per failed link; 1 when any failed.
func report(stdout io.Writer, outcomes []Outcome[config.Link]) int {
	var rows []Named
	failed := 0
	for _, outcome := range outcomes {
		if outcome.Err == nil {
			rows = append(rows, Named{Name: outcome.Link, Link: outcome.Value})
		}
	}
	printRows(stdout, rows)
	for _, outcome := range outcomes {
		if outcome.Err != nil {
			fmt.Fprintln(stdout, outcome.Err)
			failed++
		}
	}
	if failed > 0 {
		return 1
	}
	return 0
}

func printRows(stdout io.Writer, rows []Named) {
	table := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	for _, row := range rows {
		fmt.Fprintf(
			table,
			"%s\t%s\tok\t%s\tprotocol %s\n",
			row.Name,
			row.Link.Host,
			row.Link.Version,
			strconv.Itoa(row.Link.Protocol),
		)
	}
	_ = table.Flush() // a failed write to stdout has nowhere left to be reported
}
