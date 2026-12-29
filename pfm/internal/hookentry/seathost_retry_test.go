package hookentry

import (
	"bufio"
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestSeatRetryChoice(t *testing.T) {
	const ask = "press Enter to retry, q to close\n"
	for _, row := range []struct {
		name, typed string
		quit        bool
		code        int
		asked       bool
		stderr      string
		hungUp      bool
		probeErr    error
	}{
		{name: "Enter retries", typed: "\n", asked: true, stderr: ask},
		{name: "q closes", typed: "q\n", quit: true, asked: true, stderr: ask},
		{name: "another answer is asked again", typed: "x\n q \n", quit: true, asked: true, stderr: ask + ask},
		{
			name: "an input that ends on a terminal still open is a read fault", code: 1,
			stderr: ask + "pfm internal seat-host: read retry choice: EOF\n",
		},
		{name: "an input that ends on a closed pane is its hangup", code: 129, stderr: ask, hungUp: true},
		{
			name: "an unanswered hangup probe is named with the read fault", code: 1,
			stderr: ask + "pfm internal seat-host: read retry choice: EOF; " +
				"whether the pane closed is unknown: probe refused\n",
			probeErr: errors.New("probe refused"),
		},
	} {
		t.Run(row.name, func(t *testing.T) {
			var stderr bytes.Buffer
			hungUp := func() (bool, error) { return row.hungUp, row.probeErr }
			quit, code, asked := seatRetryChoice(bufio.NewReader(strings.NewReader(row.typed)), hungUp, &stderr)
			if quit != row.quit || code != row.code || asked != row.asked || stderr.String() != row.stderr {
				t.Fatalf(
					"seatRetryChoice(%q) = quit %t, code %d, asked %t, stderr %q; want quit %t, code %d, asked %t, stderr %q",
					row.typed,
					quit,
					code,
					asked,
					stderr.String(),
					row.quit,
					row.code,
					row.asked,
					row.stderr,
				)
			}
		})
	}
}
