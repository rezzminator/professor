package doctor

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/installer"
)

// crosschatRow is one row of `crosschat doctor --json`.
type crosschatRow struct {
	Status string `json:"status"` // ok, WARN or FAIL
	Check  string `json:"check"`
	Text   string `json:"text"`
	Fix    string `json:"fix"`
}

// printCrosschatDoctor prints crosschat's own doctor rows and counts them. A crosschat that is missing
// or does not answer is one failure naming the fix: no `pfm chat` verb on it runs.
func printCrosschatDoctor(ctx context.Context, stdout io.Writer, dependencies Dependencies, tally *doctorTally) {
	router, err := chatrouter.LocateCrosschat(dependencies.Env, dependencies.Runner)
	if err != nil {
		tally.fail()
		fmt.Fprintf(stdout, "doctor: crosschat FAIL: %v\n", err)
		return
	}
	// Its exit code says only whether the checks ran; the rows are what tells an answer from a crash.
	result, err := dependencies.Runner.Run(ctx, []string{router.Bin, "doctor", "--json"}, deps.RunOptions{})
	var rows []crosschatRow
	if err == nil {
		err = json.Unmarshal(result.Stdout, &rows)
	}
	if err != nil || len(rows) == 0 {
		tally.fail()
		fmt.Fprintf(
			stdout,
			"doctor: crosschat FAIL: %s doctor did not answer (exit %d, %v): %s — fix: reinstall it with "+
				"`make -C pfm host-install` in the Professor clone\n",
			router.Bin,
			result.ExitCode,
			err,
			installer.EscapeControl(strings.TrimSpace(string(result.Stderr))),
		)
		return
	}
	for _, row := range rows {
		switch row.Status {
		case "ok":
		case "WARN":
			tally.warn()
		default:
			tally.fail()
		}
		line := row.Status + " " + row.Check + ": " + row.Text
		if row.Fix != "" {
			line += " — fix: " + row.Fix
		}
		fmt.Fprintf(stdout, "doctor: crosschat %s\n", installer.EscapeControl(line))
	}
}

// printCrosschatWiringDoctor holds crosschat's settings to pfm's accounts and launchers: a chat the chat tools start
// takes both from there.
func printCrosschatWiringDoctor(stdout io.Writer, wiring *installer.CrosschatWiring, tally *doctorTally) {
	gaps, err := wiring.Gaps()
	switch {
	case err != nil:
		tally.failures += printRow(
			stdout,
			"doctor: crosschat_settings FAIL %v — repair it, then run pfm install --yes\n",
			err,
		)
	case len(gaps) > 0:
		tally.failures += printRow(stdout, "doctor: crosschat_settings FAIL %s — run pfm install --yes\n",
			strings.Join(gaps, "; "))
	default:
		fmt.Fprintf(stdout, "doctor: crosschat_settings ok — %s\n", wiring.Summary())
	}
}
