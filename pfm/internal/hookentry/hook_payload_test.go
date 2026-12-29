package hookentry

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"testing"
	"testing/iotest"
)

// TestReadHookPayloadFailsOpen: only a decoded payload is ok; every other read
// names why on stderr, but for an empty one the caller asked to keep quiet.
func TestReadHookPayloadFailsOpen(t *testing.T) {
	type payload struct {
		ID string `json:"id"`
	}
	for _, row := range []struct {
		name  string
		input io.Reader
		quiet bool
		want  string
	}{
		{name: "decoded", input: bytes.NewBufferString(`{"id":"a"}`), want: `a true ""`},
		{name: "empty, quiet", input: bytes.NewReader(nil), quiet: true, want: ` false ""`},
		{
			name: "empty", input: bytes.NewReader(nil),
			want: ` false "h: decode hook payload (fail-open): unexpected end of JSON input\n"`,
		},
		{
			name: "unreadable", input: iotest.ErrReader(errors.New("broken")), quiet: true,
			want: ` false "h: read hook payload (fail-open): broken\n"`,
		},
	} {
		t.Run(row.name, func(t *testing.T) {
			var stderr bytes.Buffer
			hook, _, ok := readHookPayload[payload]("h", row.input, &stderr, row.quiet)
			if got := fmt.Sprintf("%s %v %q", hook.ID, ok, stderr.String()); got != row.want {
				t.Fatalf("readHookPayload = %s, want %s", got, row.want)
			}
		})
	}
}

// TestWriteDenyNamesAFailedWrite: a written deny is exit 0; a failed write is
// exit 1, named unless the caller has no name.
func TestWriteDenyNamesAFailedWrite(t *testing.T) {
	var out, stderr bytes.Buffer
	code := writeDeny("h", &out, &stderr, "no")
	want := `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny",` +
		`"permissionDecisionReason":"no"}}` + "\n"
	if code != 0 || out.String() != want || stderr.Len() != 0 {
		t.Fatalf("writeDeny = %d, %q, %q; want 0, %q", code, out.String(), stderr.String(), want)
	}
	for name, line := range map[string]string{"h": "h: write deny: broken\n", "": ""} {
		stderr.Reset()
		code := writeDeny(name, failingWriter{}, &stderr, "no")
		if code != 1 || stderr.String() != line {
			t.Fatalf("writeDeny(%q) over a failing stdout = %d, %q; want 1, %q", name, code, stderr.String(), line)
		}
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("broken") }
