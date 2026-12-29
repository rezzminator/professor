package obs

import (
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// The one level parser: six spellings, `warning` an alias of `warn`, `off`
// above every record, case and space ignored; the canonical name comes back.
func TestParseLevelAcceptsEveryNameAndTheWarningAlias(t *testing.T) {
	for _, row := range []struct {
		text string
		want Level
		name string
	}{
		{"debug", slog.LevelDebug, "debug"},
		{"info", slog.LevelInfo, "info"},
		{"warn", slog.LevelWarn, "warn"},
		{"warning", slog.LevelWarn, "warn"},
		{"WARNING", slog.LevelWarn, "warn"},
		{" Error ", slog.LevelError, "error"},
		{"off", LevelOff, "off"},
	} {
		got, err := ParseLevel(row.text)
		if err != nil || got != row.want || LevelName(got) != row.name {
			t.Errorf("ParseLevel(%q) = %v, %v, name %q; want %v %q",
				row.text, got, err, LevelName(got), row.want, row.name)
		}
	}
	if LevelOff <= slog.LevelError {
		t.Errorf("LevelOff = %v must sit above ERROR so an ERROR record never passes it", LevelOff)
	}
	if strings.Join(LevelNames, ",") != "debug,info,warn,warning,error,off" {
		t.Errorf("LevelNames = %v, want the six spec spellings in order", LevelNames)
	}
	// A level between two names reads as the lower.
	if got := LevelName(slog.Level(3)); got != "info" {
		t.Errorf("LevelName(3) = %q, want info", got)
	}
}

func TestParseLevelNamesTheAcceptedValues(t *testing.T) {
	for _, text := range []string{"", "chatty", "warn ing", "trace"} {
		want := fmt.Sprintf("level %q is not one of debug, info, warn, warning, error, off", text)
		if _, err := ParseLevel(text); fmt.Sprint(err) != want {
			t.Errorf("ParseLevel(%q) error = %q, want %q", text, fmt.Sprint(err), want)
		}
	}
}

// The rule every per-call door shares: the failure level on err, INFO when
// retried or slow, DEBUG for a routine success.
func TestRoutineLevelPicksTheLevelByOutcome(t *testing.T) {
	failed := errors.New("boom")
	for _, tc := range []struct {
		name    string
		err     error
		failure slog.Level
		retries int
		elapsed time.Duration
		want    slog.Level
	}{
		{"routine success", nil, slog.LevelError, 0, time.Millisecond, slog.LevelDebug},
		{"just under slow", nil, slog.LevelError, 0, SlowCall - time.Millisecond, slog.LevelDebug},
		{"slow success", nil, slog.LevelError, 0, SlowCall, slog.LevelInfo},
		{"retried success", nil, slog.LevelError, 2, time.Millisecond, slog.LevelInfo},
		{"failure at the door's level", failed, slog.LevelError, 0, time.Millisecond, slog.LevelError},
		{"failure beats slow and retried", failed, slog.LevelError, 3, 2 * SlowCall, slog.LevelError},
		{"failure the door keeps soft", failed, slog.LevelInfo, 0, 5 * SlowCall, slog.LevelInfo},
	} {
		if got := RoutineLevel(tc.err, tc.failure, tc.retries, tc.elapsed); got != tc.want {
			t.Errorf("%s: level = %s, want %s", tc.name, got, tc.want)
		}
	}
}
