package doctor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/clock"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/resolve"
	"github.com/rezzminator/professor/pfm/internal/spawn"
)

// printSelectedHerdrBackendDoctor explains the configured/environment candidate
// and checks Herdr when selected. Doctor has no requester-seat override.
func printSelectedHerdrBackendDoctor(
	ctx context.Context,
	stdout io.Writer,
	dependencies Dependencies,
	cfg pfmconfig.Config,
	lifetimeUnverified bool,
	filter warningFilter,
) (warnings, failures int) {
	backend := cfg.Chat.Backend
	backendReason := "selects " + backend
	if backend == spawn.BackendAuto {
		environment := resolve.CallerEnvironmentFrom(dependencies.Env)
		identifier, err := resolve.NewWhoami(
			resolve.WhoamiDependencies{Environment: &environment, CodexSeats: chat.CodexSeats(nil)},
		)
		var caller resolve.Identity
		if err == nil {
			caller, err = identifier.Identify(ctx)
		}
		server := spawn.HerdrServerFrom(dependencies.Env)
		choice, placeErr := spawn.Place(ctx, "doctor", spawn.BackendAuto, "", false, caller, err, server)
		if placeErr != nil {
			fmt.Fprintf(stdout, "doctor: herdr backend UNRESOLVED — %v\n", placeErr)
			return 0, 1
		}
		backend = choice.Backend
		backendReason = "resolves to tmux here: no Herdr server runs at " + server.Socket
		if backend == spawn.BackendHerdr {
			fmt.Fprintf(
				stdout,
				"doctor: herdr backend CHECKING — chat.backend=auto (%s) resolved to Herdr at %s; "+
					"a new chat is born in its place's workspace\n",
				cfg.Source("chat.backend"), choice.HerdrSocket,
			)
		}
	}

	if backend == spawn.BackendHerdr {
		return printHerdrBackendDoctor(ctx, stdout, dependencies, lifetimeUnverified, filter)
	}
	fmt.Fprintf(stdout, "doctor: herdr backend NOT CHECKED — chat.backend=%s (%s) %s\n",
		cfg.Chat.Backend, cfg.Source("chat.backend"), backendReason)
	return 0, 0
}

// printHerdrBackendDoctor checks a required Herdr backend; it never changes it.
// The config row describes disk, not the running server's last loaded settings.
func printHerdrBackendDoctor(
	ctx context.Context,
	stdout io.Writer,
	dependencies Dependencies,
	lifetimeUnverified bool,
	filter warningFilter,
) (warnings, failures int) {
	unreachable := func(reason string) {
		failures += printRow(stdout, "doctor: herdr backend UNREACHABLE — %s\n", reason)
		fmt.Fprintln(
			stdout,
			"doctor: herdr backend repair — install or start Herdr, then run herdr status --json; change chat.backend if Herdr is not required",
		)
	}
	socket, err := herdrDoctorSocket(ctx, dependencies)
	if err != nil {
		unreachable(err.Error())
		return warnings, failures
	}
	pong, err := herdr.ProbeProtocol(ctx, socket)
	var mismatch *herdr.ProtocolMismatch
	switch {
	case errors.As(err, &mismatch):
		failures += printRow(stdout, "doctor: %v\n", mismatch)
	case err != nil:
		unreachable(err.Error())
		return warnings, failures
	default:
		fmt.Fprintf(stdout, "doctor: herdr backend ok (protocol %d, %s)\n", pong.Protocol, socket)
	}
	if lifetimeUnverified {
		warnings += filter.warn(stdout, warnHerdrLifetime, fmt.Sprintf(
			"doctor: herdr macOS lifetime fix (#5236) UNVERIFIED in this Herdr build (%s) — no supported fixed release established",
			pong.Version,
		), "")
	}
	resume, err := herdr.ResumeOnRestore(dependencies.Env)
	switch {
	case err != nil:
		warnings += printRow(stdout, "doctor: herdr restore config UNREADABLE — %v\n", err)
	case !resume:
		warnings += printRow(
			stdout,
			"doctor: herdr resume_agents_on_restore=false — Herdr chats will not come back after a restart\n",
		)
	default:
		fmt.Fprintln(stdout, "doctor: herdr resume_agents_on_restore=true (on-disk config)")
	}
	return warnings, failures
}

func herdrDoctorSocket(ctx context.Context, dependencies Dependencies) (string, error) {
	if socket := resolve.CallerEnvironmentFrom(dependencies.Env).HerdrSocket; socket != "" {
		return socket, nil
	}
	var lookupError error
	binary, ok := resolveHerdrBinary(dependencies.Runner, dependencies, func(checked, detail, _ string) {
		lookupError = fmt.Errorf("%s: %s", checked, detail)
	})
	if !ok {
		return "", lookupError
	}
	if binary == "" {
		return "", errors.New("herdr not installed but chat.backend=herdr requires it")
	}
	bounded, cancel := context.WithTimeout(ctx, clock.Bound(herdrStatusBound))
	defer cancel()
	result, err := dependencies.Runner.Run(bounded, []string{binary, "status", "--json"}, deps.RunOptions{
		WaitDelay: 2 * time.Second, ProcessGroup: true,
	})
	switch {
	case bounded.Err() != nil:
		return "", fmt.Errorf("herdr status --json: %w", bounded.Err())
	case err != nil:
		return "", fmt.Errorf("herdr status --json: %w", err)
	case result.ExitCode != 0:
		return "", fmt.Errorf("herdr status --json: exit %d: %s", result.ExitCode, capturedLine(result.Stderr, "empty"))
	}
	var status struct {
		Server *struct {
			Running *bool  `json:"running"`
			Socket  string `json:"socket"`
		} `json:"server"`
	}
	if err := json.Unmarshal(result.Stdout, &status); err != nil {
		return "", fmt.Errorf("herdr status --json: malformed status: %w", err)
	}
	if status.Server == nil || status.Server.Running == nil || !*status.Server.Running ||
		strings.TrimSpace(status.Server.Socket) == "" {
		return "", fmt.Errorf("herdr status --json: no running server endpoint reported")
	}
	return status.Server.Socket, nil
}

// herdrExecutable is resolveHerdrBinary's answer, asked once per doctor run;
// unusable is the row each status report prints for a binary it cannot use.
type herdrExecutable struct {
	path, unusable string
	found          bool
}

// The reporter-errors check reads the per-session error logs the Herdr
// reporter appends to when a report fails (tmux `run-shell -b` discards the
// reporter's stderr, so the log is the only trace of such a failure).
const (
	herdrReporterRow = "doctor: herdr-reporter-errors:"
	// herdrReporterWindowHours is how far back an error still counts.
	herdrReporterWindowHours = 24
	herdrReporterWindow      = herdrReporterWindowHours * time.Hour
)

// printHerdrReporterErrors prints the herdr-reporter-errors row and returns
// its warning count: an ok row when no reporter error is logged in dir within
// herdrReporterWindow of now, else one WARN naming the count, the newest
// error and its retained log. An unreadable log or incomplete retention window
// is a WARN, never an ok row; an incomplete window also lists retained errors.
func printHerdrReporterErrors(stdout io.Writer, dir string, now time.Time) (warnings int) {
	records, err := herdr.RecentErrors(dir, now.Add(-herdrReporterWindow))
	var incomplete *herdr.ErrorLogIncompleteError
	if errors.As(err, &incomplete) {
		fmt.Fprintf(stdout,
			"%s WARN need=complete reporter error history checked=%s retained-count=%d error=%q — "+
				"fix: inspect retained logs; discarded errors leave the requested window after %dh\n",
			herdrReporterRow, dir, len(records), err.Error(), herdrReporterWindowHours)
		for _, record := range records {
			fmt.Fprintf(stdout, "  retained error session=%s at=%s message=%q log=%s\n",
				record.Session, record.At.UTC().Format(time.RFC3339), record.Message, record.LogPath)
		}
		return 1
	}
	switch {
	case err != nil:
		return printRow(
			stdout,
			"%s WARN need=readable reporter error log checked=%s error=%q — "+
				"fix: repair or delete the log the error names, then rerun pfm doctor\n",
			herdrReporterRow, dir, err.Error(),
		)
	case len(records) == 0:
		fmt.Fprintf(stdout, "%s ok none in the last %dh\n", herdrReporterRow, herdrReporterWindowHours)
		return 0
	}
	newest := records[0]
	return printRow(
		stdout,
		"%s WARN need=no reporter errors in the last %dh checked=%s count=%d newest=%q session=%s at=%s — "+
			"fix: read %s and repair what it reports; the row clears %dh after the last error\n",
		herdrReporterRow, herdrReporterWindowHours, dir, len(records), newest.Message, newest.Session,
		newest.At.UTC().Format(time.RFC3339), newest.LogPath,
		herdrReporterWindowHours,
	)
}
