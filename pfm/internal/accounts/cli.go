package accounts

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/cli"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/fleet"
)

const usage = "usage: pfm accounts [--json | --best] | pfm accounts prefer <account>"

// Main runs `pfm accounts`: the ranked table, --json the same ranking as
// data, --best the best account's number alone, prefer N the primary account.
func Main(args []string, stdout, stderr io.Writer, runtime pfmconfig.Runtime) int {
	if len(args) != 0 && args[0] == "prefer" {
		return prefer(args[1:], stdout, stderr, runtime)
	}
	flags := cli.NewFlagSet("accounts", usage, stderr)
	asJSON := flags.Bool("json", false, "print the ranking as JSON")
	bestOnly := flags.Bool("best", false, "print only the best account's number")
	if code, ok := cli.ParseFlags(flags, args); !ok {
		return code
	}
	if flags.NArg() != 0 || *asJSON && *bestOnly {
		flags.Usage()
		return 2
	}
	if len(runtime.Config.Accounts) == 0 {
		fmt.Fprintln(stderr, "pfm accounts: no Claude accounts configured (pfm config)")
		return 1
	}
	primary, err := fleet.PrimaryAccountOrImplicit(runtime.Paths, runtime.Config)
	if err != nil {
		fmt.Fprintf(stderr, "pfm accounts: primary account unreadable (%v); account %d stands in\n", err, primary)
	}
	ranking := Sample(context.Background(), runtime, LiveSampler(runtime), primary)
	switch {
	case *asJSON:
		encoder := json.NewEncoder(stdout)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(ranking); err != nil {
			fmt.Fprintf(stderr, "pfm accounts: write JSON: %v\n", err)
			return 1
		}
	case *bestOnly:
		if ranking.Reason == ReasonAllFull {
			fmt.Fprintf(stderr, "pfm accounts: every account is full; account %d resets first\n", ranking.Best)
		}
		fmt.Fprintln(stdout, ranking.Best)
	default:
		cli.WriteLines(stdout, tableLines(ranking))
	}
	return 0
}

func prefer(args []string, stdout, stderr io.Writer, runtime pfmconfig.Runtime) int {
	flags := cli.NewFlagSet("accounts prefer", usage, stderr)
	if code, ok := cli.ParseFlags(flags, args); !ok {
		return code
	}
	if flags.NArg() != 1 {
		flags.Usage()
		return 2
	}
	account, err := strconv.Atoi(flags.Arg(0))
	if err != nil {
		flags.Usage()
		return 2
	}
	if err := fleet.SetPrimaryAccount(runtime.Paths, runtime.Config, account); err != nil {
		fmt.Fprintf(stderr, "pfm accounts prefer: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "preferred account: %d\n", account)
	return 0
}

// tableLines draws one row per account, most room first, then the best line.
func tableLines(ranking Ranking) []string {
	lines := []string{"ACCOUNT        ROOM        WINDOWS"}
	for _, account := range ranking.Accounts {
		name := strconv.Itoa(account.ID) + " " + account.Emoji
		if account.Primary {
			name += " primary"
		}
		room := "unknown"
		if account.Known {
			room = fmt.Sprintf("%.0f%%", *account.Room)
			if account.Full {
				room += " full"
			}
		}
		windows := make([]string, 0, len(account.Windows))
		for _, window := range account.Windows {
			text := window.Name + " —"
			if window.Utilization != nil {
				text = fmt.Sprintf("%s %.0f%%", window.Name, *window.Utilization)
			}
			if window.ResetsAt != nil {
				text += " resets " + window.ResetsAt.Local().Format("Mon 15:04")
			}
			if !window.Counted {
				text += " (not counted)"
			}
			windows = append(windows, text)
		}
		row := fmt.Sprintf("%-14s %-11s %s", name, room, strings.Join(windows, " · "))
		if account.Status != "" {
			row += " — " + account.Status
		}
		lines = append(lines, strings.TrimRight(row, " "))
	}
	switch ranking.Reason {
	case ReasonPrimary:
		lines = append(lines, fmt.Sprintf("best: %d (primary, not full)", ranking.Best))
	case ReasonPrimaryFull:
		lines = append(lines, fmt.Sprintf("best: %d (primary %d is full)", ranking.Best, ranking.Primary))
	case ReasonAllFull:
		lines = append(lines, fmt.Sprintf("best: %d (every account is full; it resets first)", ranking.Best))
	}
	return lines
}
