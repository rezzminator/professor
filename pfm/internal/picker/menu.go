package picker

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/rezzminator/professor/pfm/internal/cli"
	"github.com/rezzminator/professor/pfm/internal/compose"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/fleet"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/store"
	"github.com/rezzminator/professor/pfm/internal/ui"
)

// listMenu is `pfm ls --menu`: the default view's rows as `pfm ls --tsv` lists
// them, then the chats hidden within ui.MenuHiddenWindowDays, as one JSON
// object (ui.RenderMenu). It reads the fleet as --tsv does, minus the comms
// read behind the cosmos sky and the update check, which no menu field shows.
// A row the scan could not read is reported on stderr; the answer still
// prints and exits 0, as the menu's contract fixes.
func listMenu(stdout, stderr io.Writer, runtime pfmconfig.Runtime) (exitCode int) {
	ctx := context.Background()
	database, err := store.Open(store.WithWarningWriter(stderr))
	if err != nil {
		fmt.Fprintf(stderr, "pfm ls --menu: %v\n", err)
		return 1
	}
	defer func() { cli.CloseResource(database, "pfm ls --menu: close database", stderr, &exitCode) }()
	sharedState := fleetdb.OpenSharedState(ctx, runtime.Paths)
	defer func() { cli.CloseResource(sharedState, "pfm ls --menu: close shared state", stderr, &exitCode) }()
	// Schedules stay: a fired schedule lifts its row, so the order is --tsv's only with them read.
	request := scanRequest{View: compose.DefaultView, Runtime: &runtime, Schedules: sharedState}
	result, err := fleet.Scan(ctx, database, request.fleetRequest(), stderr)
	if err != nil {
		fmt.Fprintf(stderr, "pfm ls --menu: %v\n", err)
		return 1
	}
	for _, failure := range result.Errors {
		fmt.Fprintf(stderr, "pfm ls --menu: %s\n", failure)
	}
	snapshot := buildSnapshot(ctx, result.Env, request, result.Output)
	if snapshot.ScheduleError != "" {
		fmt.Fprintf(stderr, "pfm ls --menu: %s\n", snapshot.ScheduleError)
	}
	body, err := ui.RenderMenu(snapshot, menuHidden(result.Env, result.Data))
	if err == nil {
		_, err = stdout.Write(body)
	}
	if err != nil {
		fmt.Fprintf(stderr, "pfm ls --menu: %v\n", err)
		return 1
	}
	return 0
}

// menuHidden is every chat hidden within ui.MenuHiddenWindowDays of the scan,
// newest hidden first: the window's kills composed in the killed view over
// only their own records, so the thousands of older kills cost nothing. A kill
// that reached only the carrier file records no time and falls outside every
// window. A Codex kill may name any id of its lineage; it hides the lineage.
func menuHidden(env fleet.Env, data fleet.Data) []ui.MenuHidden {
	since := env.NowNS/int64(time.Second) - int64(ui.MenuHiddenWindowDays*24*time.Hour/time.Second)
	_, roots := store.ResolveCodexLineages(data.Rollouts)
	root := func(id string) string { return cmp.Or(roots[id], id) }
	hiddenAt := make(map[string]int64)
	window := fleet.Data{CxNames: data.CxNames, Spaces: data.Spaces}
	for _, killed := range data.Killed {
		if killed.KilledAt < since {
			continue
		}
		window.Killed = append(window.Killed, killed)
		hiddenAt[root(killed.ID)] = max(hiddenAt[root(killed.ID)], killed.KilledAt*1000)
	}
	for index := range data.Transcripts {
		if hiddenAt[data.Transcripts[index].UUID] != 0 {
			window.Transcripts = append(window.Transcripts, data.Transcripts[index])
		}
	}
	for index := range data.Rollouts {
		if hiddenAt[root(data.Rollouts[index].ID)] != 0 {
			window.Rollouts = append(window.Rollouts, data.Rollouts[index])
		}
	}
	for index := range data.OpenCodeSessions {
		if hiddenAt[data.OpenCodeSessions[index].ID] != 0 {
			window.OpenCodeSessions = append(window.OpenCodeSessions, data.OpenCodeSessions[index])
		}
	}
	for index := range data.OMPSessions {
		if hiddenAt[data.OMPSessions[index].ID] != 0 {
			window.OMPSessions = append(window.OMPSessions, data.OMPSessions[index])
		}
	}
	output := fleet.ComposeFleet(env, compose.KilledView, window, gather.Snapshot{})
	hidden := make([]ui.MenuHidden, 0, len(output.Rows))
	for index := range output.Rows {
		if at := hiddenAt[root(output.Rows[index].ID)]; at != 0 {
			hidden = append(hidden, ui.MenuHidden{Row: output.Rows[index], HiddenAtMS: at})
		}
	}
	slices.SortStableFunc(hidden, func(left, right ui.MenuHidden) int {
		return cmp.Or(cmp.Compare(right.HiddenAtMS, left.HiddenAtMS), strings.Compare(left.Row.ID, right.Row.ID))
	})
	return hidden
}
