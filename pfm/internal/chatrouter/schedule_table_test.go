package chatrouter

import (
	"slices"
	"strings"
	"testing"
)

func TestScheduleFailureStaysWithItsRow(t *testing.T) {
	rows := []ScheduleRow{
		{ID: 1, To: "worker", LastAt: "2030-01-02 12:34:56", LastError: "not running", Body: "one\ntwo\tthree"},
		{ID: 2, To: "reader", Every: "1h", Next: "2030-01-02 14:45:00", Body: strings.Repeat("界", 61)},
	}
	var out strings.Builder
	if err := WriteScheduleTable(&out, rows); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	for i, line := range lines {
		lines[i] = strings.Join(strings.Fields(line), " ")
	}
	want := []string{
		"ID CHAT EVERY NEXT LAST UNSEEN PROMPT",
		"1 worker once - 2030-01-02 12:34 one two three",
		"last fire failed 2030-01-02 12:34: not running",
		"2 reader 1h 2030-01-02 14:45 - " + strings.Repeat("界", 59) + "…",
	}
	if !slices.Equal(lines, want) {
		t.Errorf("schedule lines %q, want %q", lines, want)
	}
}
