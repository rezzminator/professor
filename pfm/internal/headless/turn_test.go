package headless

import (
	"testing"
	"time"
)

func TestTimeoutLineSaysTheMessageWasDelivered(t *testing.T) {
	want := "w is still working after 9s — the message was delivered, the answer is not in yet"
	if got := TimeoutLine("w", 9500*time.Millisecond); got != want {
		t.Fatalf("TimeoutLine = %q, want %q", got, want)
	}
}
