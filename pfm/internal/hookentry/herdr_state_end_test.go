package hookentry

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestHerdrStatePayloadLimitIsExplicit(t *testing.T) {
	var stderr bytes.Buffer
	deps := herdrDeps{now: time.Now}
	input := strings.NewReader(`{"tool_response":"` + strings.Repeat("x", 64<<20) + `","agent_id":"child"}`)
	before := input.Len()
	if rc := reportToHerdr(
		[]string{"working"},
		input,
		&stderr,
		deps,
	); rc != 0 ||
		!strings.Contains(stderr.String(), "exceeds") {
		t.Fatalf("over-limit input: rc=%d stderr=%s", rc, &stderr)
	}
	if read := before - input.Len(); read != (64<<20)+1 {
		t.Fatalf("hook consumed %d bytes, want exactly the budget plus one probe byte", read)
	}
}
