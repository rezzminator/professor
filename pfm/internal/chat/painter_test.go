package chat

import (
	"bytes"
	"context"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// The painter's run is built over this package's inspector and screen reader
// before it looks for its Herdr server.
func TestPaintHerdrIndicatorsBuildsItsRunOverTheChatReads(t *testing.T) {
	testjail.Fleet(t)
	const want = "herdr indicators: no Herdr socket: HERDR_SOCKET_PATH is not set"
	var stderr bytes.Buffer
	err := PaintHerdrIndicators(context.Background(), "", t.TempDir(), &stderr)
	if err == nil || err.Error() != want || stderr.String() != want+"\n" {
		t.Fatalf("PaintHerdrIndicators = %v, stderr %q; want %q", err, stderr.String(), want)
	}
}
