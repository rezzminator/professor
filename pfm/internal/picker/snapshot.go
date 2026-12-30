package picker

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/compose"
	"github.com/rezzminator/professor/pfm/internal/fleet"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/store"
	"github.com/rezzminator/professor/pfm/internal/theme"
	"github.com/rezzminator/professor/pfm/internal/themesync"
	"github.com/rezzminator/professor/pfm/internal/ui"
)

// buildSnapshot is the picker's view of one composed pass: rows, account
// chrome, and the cosmos over the comms ledger.
func buildSnapshot(
	ctx context.Context,
	environment fleet.Env,
	request scanRequest,
	output compose.Output,
) ui.Snapshot {
	cosmos := compose.BuildCosmos(output.Rows, nil, environment.NowNS, true)
	var cosmosEvents []fleetdb.CommsEvent
	if request.Comms != nil {
		events, err := request.Comms.CommsSince(
			ctx,
			environment.NowNS-int64(compose.CosmosWindow),
			compose.CosmosEventCap,
		)
		if err != nil {
			cosmos.Err = fmt.Errorf("read comms ledger: %w", err).Error()
		} else {
			cosmosEvents = events
			cosmos = compose.BuildCosmos(output.Rows, events, environment.NowNS, true)
			if len(events) == compose.CosmosEventCap {
				cosmos.Warnings = append(cosmos.Warnings, compose.CosmosTruncationWarning)
			}
		}
	}
	rows := output.Rows
	scheduleError := ""
	var schedulesReadNS int64
	var unseen map[string]bool
	if request.Schedules != nil {
		// Wall clock, stamped before the read: the picker's dismiss compares it
		// with its own wall-clock stamp (ui.Snapshot.SchedulesReadNS).
		readAt := clock.Real.Now().UnixNano()
		read, err := request.Schedules.UnseenScheduleSessionIDs(ctx)
		if err != nil {
			scheduleError = fmt.Errorf("read schedule flags: %w", err).Error()
		} else {
			schedulesReadNS, unseen = readAt, read
		}
	}
	// crosschat's fired schedules mark their rows whether pfm's own flags were read or not.
	if len(unseen) > 0 || len(request.live.Fired) > 0 {
		// Clone: output.Rows is shared with scanResult.Output.
		rows = slices.Clone(output.Rows)
		for index := range rows {
			if rows[index].ID != "" {
				// A continued native seat's schedules sit on its newest segment.
				continued := compose.ContinuedSegment(&rows[index])
				rows[index].ScheduleFired = unseen[rows[index].ID] || (continued != "" && unseen[continued]) ||
					request.live.Fired[rows[index].ID]
			}
		}
	}
	rows, factsError := enrichFacts(request, rows, environment.NowNS)
	rows = overlayLive(rows, request.live)
	machine := environment.Config
	cacheByAccount := make(map[int]bool)
	for _, account := range machine.AccountIDs() {
		cacheByAccount[account] = machine.EffectiveClaude(account).Cache1H
	}
	palette, themeError := pickerTheme(environment.Paths.Home)
	return ui.Snapshot{
		ThemeError:             themeError,
		Rows:                   rows,
		ScheduleError:          scheduleError,
		SchedulesReadNS:        schedulesReadNS,
		FactsError:             factsError,
		View:                   request.View,
		KilledCount:            output.KilledCount,
		SuppressedCount:        output.SuppressedCount,
		PrimaryAccount:         environment.Primary,
		AccountIDs:             machine.AccountIDs(),
		AccountEmojis:          machine.AccountEmojis(),
		CodexPrimaryAccount:    machine.PrimaryCodexAccount(),
		CodexAccountIDs:        machine.CodexAccountIDs(),
		CodexAccountEmojis:     machine.CodexAccountEmojis(),
		OpenCodePrimaryAccount: machine.PrimaryOpenCodeAccount(),
		OpenCodeAccountIDs:     machine.OpenCodeAccountIDs(),
		OMPPrimaryAccount:      machine.PrimaryOMPAccount(),
		OMPAccountIDs:          machine.OMPAccountIDs(),
		Theme:                  machine.Theme,
		ThemePalette:           palette,
		Home:                   environment.Paths.Home,
		ProjectDirs:            output.ProjectDirs,
		Spaces:                 output.Spaces,
		DirExists:              isDirectory,
		Cache1H:                machine.EffectiveClaude(environment.Primary).Cache1H,
		Cache1HByAccount:       cacheByAccount,
		NowNS:                  environment.NowNS,
		InitialQuery:           request.Query,
		NoSky:                  request.NoSky,
		CosmosSafe:             resolveCosmosSafe(request.Safe, (paths.OSEnv{}).Get("TERM_PROGRAM")),
		Cosmos:                 cosmos,
		CosmosEvents:           cosmosEvents,
	}
}

func pickerTheme(home string) (*theme.Palette, string) {
	variant, err := themesync.CurrentVariant(themesync.DefaultStateDir(home))
	if err != nil {
		obs.Logger(context.Background()).Warn("picker theme unreadable; using configured palette", obs.FieldErr, err)
		return nil, err.Error()
	}
	if variant == nil {
		return nil, ""
	}
	palette := theme.FromVariant(*variant)
	return &palette, ""
}

// sentRefresh is one published pass: the composed output (kept so a parked
// poll can re-read row facts over it without a new gather) and the snapshot
// the picker received.
type sentRefresh struct {
	failed   bool
	output   compose.Output
	snapshot ui.Snapshot
}

func sendRefresh(
	ctx context.Context,
	database *store.Store,
	environment fleet.Env,
	request scanRequest,
	data fleet.Data,
	live gather.Snapshot,
	refreshing bool,
	updates chan<- ui.Snapshot,
) (sentRefresh, bool) {
	native, failures, err := fleet.NativeSeats(ctx, environment.Paths, request.ReadOnly)
	if err == nil && len(failures) > 0 {
		err = fmt.Errorf("probe native seats: %s", strings.Join(failures, "\n"))
	}
	if err != nil {
		return sentRefresh{failed: true}, sendRefreshFailure(
			ctx,
			updates,
			"native seats",
			err,
			time.Unix(0, environment.NowNS),
		)
	}
	// A seat ComposeNative could not read stays bare beside every other seat's
	// enrichment; it, a failed refill and any account fault are named in the
	// header.
	scanErrors := slices.Clone(environment.Faults)
	output, err := fleet.ComposeNative(ctx, database, environment, request.View, data, live, native)
	if err != nil {
		scanErrors = append(scanErrors, err.Error())
	}
	snapshot := buildSnapshot(ctx, environment, request, output)
	if request.liveError != "" {
		scanErrors = append(scanErrors, request.liveError)
	}
	snapshot.ScanError = strings.Join(scanErrors, "; ")
	snapshot.Refreshing = refreshing
	return sentRefresh{output: output, snapshot: snapshot}, publishSnapshot(ctx, snapshot, updates)
}

// publishSnapshot hands the picker one snapshot, or reports false when the
// picker is going away.
func publishSnapshot(ctx context.Context, snapshot ui.Snapshot, updates chan<- ui.Snapshot) bool {
	select {
	case updates <- snapshot:
		return true
	case <-ctx.Done():
		return false
	}
}

// sendRefreshFailure publishes a failed pass to the picker: a snapshot that
// carries no fleet, only the stage, the error and when it failed. The picker
// keeps its last good rows and marks them stale; the next snapshot that lands
// clears the mark. It reports false when the picker is going away.
func sendRefreshFailure(
	ctx context.Context,
	updates chan<- ui.Snapshot,
	stage string,
	err error,
	at time.Time,
) bool {
	snapshot := ui.Snapshot{RefreshFailure: &ui.RefreshFailure{
		Stage: strings.TrimSpace(stage),
		Err:   err.Error(),
		AtNS:  at.UnixNano(),
	}}
	return publishSnapshot(ctx, snapshot, updates)
}

// overlayLive is rows with crosschat's live state: a running chat it holds is working while its turn runs, and
// marked while it waits on its owner.
func overlayLive(rows []compose.Row, live chatrouter.LiveReading) []compose.Row {
	if len(live.States) == 0 {
		return rows
	}
	rows = slices.Clone(rows)
	for index := range rows {
		if busy, known := live.Busy(rows[index].ID); known && rows[index].Kind.IsLiveSeat() {
			rows[index].Working = busy
			rows[index].Blocked = rows[index].Blocked || live.Waiting(rows[index].ID)
		}
	}
	return rows
}
