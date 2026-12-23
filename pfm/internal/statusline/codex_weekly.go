package statusline

import (
	"encoding/json"
	"fmt"
	"strconv"
	"time"
)

type codexUsageCache struct {
	Primary   *codexWindow `json:"primary"`
	Secondary *codexWindow `json:"secondary"`
	PlanType  string       `json:"planType"`
}

type codexWindow struct {
	UsedPercent        float64 `json:"usedPercent"`
	WindowDurationMins int64   `json:"windowDurationMins"`
	ResetsAt           int64   `json:"resetsAt"`
}

// codexWeeklyRow reads the source daemon's Codex limits into a drawable
// reading; claudeQuotaRows sizes and draws it. No good answer yet says why;
// an answer that reports no weekly window (an account on credits) draws no
// row, a zero label.
func codexWeeklyRow(runtime Runtime, now time.Time) quotaRow {
	reading := readCodexQuota(runtime)
	switch {
	case reading.mark == codexFailed:
		return quotaRow{label: dim + "codex-7d: no data" + reset}
	case reading.mark == codexPending:
		return quotaRow{label: dim + "codex-7d: " + string(codexPending) + reset}
	case reading.mark != "":
		return quotaRow{label: cWarn + "codex-7d: " + string(reading.mark) + reset}
	case reading.body == nil:
		return quotaRow{}
	}
	window, err := readCodexWeekly(reading.body)
	row := quotaRow{}
	if err != nil {
		fmt.Fprintf(runtime.Warn, "statusline: Codex weekly quota %s: %v\n", reading.home, err)
		row.label = red + "codex-7d: error" + reset
	} else if window != nil {
		row.hasData = true
		row.percent = gaugePercent(window.UsedPercent)
		row.label = percentColor(row.percent) + "codex-7d-used:" + strconv.Itoa(row.percent) + "%" + reset +
			resetCountdown(now, window.ResetsAt)
		if reading.stale {
			row.label += " " + yellow + "stale " + spanText(now.Sub(reading.goodAt)) + reset
		}
	}
	return row
}

// readCodexWeekly is the answer's seven-day window, nil when it reports none.
func readCodexWeekly(body []byte) (*codexWindow, error) {
	// An absent or null percent is unknown, not a measured zero. Reuse the
	// shared window fields while decoding this required value with presence.
	type weeklyWindow struct {
		codexWindow
		UsedPercent *float64 `json:"usedPercent"`
	}
	var usage struct {
		Primary   *weeklyWindow `json:"primary"`
		Secondary *weeklyWindow `json:"secondary"`
	}
	if err := json.Unmarshal(body, &usage); err != nil {
		return nil, fmt.Errorf("decode the source's value: %w", err)
	}
	var window *codexWindow
	// Slots are not durations: a weekly-only plan reports its week as primary.
	// Prefer primary deterministically if both slots describe a seven-day window.
	for _, candidate := range []*weeklyWindow{usage.Primary, usage.Secondary} {
		if candidate == nil || candidate.WindowDurationMins != 7*24*60 {
			continue
		}
		if candidate.UsedPercent == nil {
			return nil, fmt.Errorf("weekly window has no used percent")
		}
		window = &candidate.codexWindow
		window.UsedPercent = *candidate.UsedPercent
		// An unknown reset only drops the countdown (resetCountdown).
		if window.UsedPercent < 0 || window.UsedPercent > 100 {
			return nil, fmt.Errorf("invalid weekly window")
		}
		break
	}
	return window, nil
}
