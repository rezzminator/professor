package obs

import (
	"fmt"
	"log/slog"
	"strings"
	"testing"
)

// 2 KB passes whole; more is cut to the cap, never splitting a rune, with a
// marker counting every byte dropped.
func TestTruncateValueAtTheCapBoundary(t *testing.T) {
	if MaxValueBytes != 2048 {
		t.Fatalf("MaxValueBytes = %d, want 2048 (the spec's 2 KB field cap)", MaxValueBytes)
	}
	x := func(count int) string { return strings.Repeat("x", count) }
	for _, row := range []struct{ name, value, want string }{
		{"at the cap", x(2048), "{2048×x}"},
		{"one byte over", x(2048) + "y", "{2048×x}…(truncated 1 bytes)"},
		{"far over", x(5000), "{2048×x}…(truncated 2952 bytes)"},
		{"a rune across the cap", x(2047) + "étail", "{2047×x}…(truncated 6 bytes)"},
	} {
		if got := runs(TruncateValue(row.value)); got != row.want {
			t.Errorf("%s: TruncateValue = %q, want %q", row.name, got, row.want)
		}
	}
}

func TestHandlerCapsEveryStringFieldAtDebug(t *testing.T) {
	ctx, recorder := Test(t)
	Logger(ctx).Debug("dump", "path", strings.Repeat("p", 3000), "reason", strings.Repeat("r", 2048))
	Logger(ctx).Error("fail", FieldErr, slog.AnyValue(strings.Repeat("e", 2049)))
	records := recorder.Records()
	if len(records) != 2 {
		t.Fatalf("records = %d, want 2: %s", len(records), recorder.Raw())
	}
	path, _ := records[0].Field("path")
	reason, _ := records[0].Field("reason")
	err, _ := records[1].Field(FieldErr)
	if got, want := runs(
		fmt.Sprint(path, " | ", reason, " | ", err),
	), "{2048×p}…(truncated 952 bytes) | {2048×r} | {2048×e}…(truncated 1 bytes)"; got != want {
		t.Fatalf("path | reason | err = %q, want %q", got, want)
	}
}
