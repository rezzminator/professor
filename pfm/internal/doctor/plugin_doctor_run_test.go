package doctor

import (
	"strings"
	"testing"
)

// The stderr tail keeps the last three non-blank lines, cut to their last 300
// characters, control characters escaped; nothing on stderr says so.
func TestPluginDoctorStderrTail(t *testing.T) {
	long := strings.Repeat("x", 290) + "0123456789abc"
	for _, testCase := range []struct{ name, stderr, want string }{
		{"empty", "", "stderr empty"},
		{"blank lines only", "\n  \n", "stderr empty"},
		{"last three lines", "one\ntwo\n\nthree\nfour\n", "stderr: two | three | four"},
		{"exactly 300 characters", strings.Repeat("y", 300), "stderr: " + strings.Repeat("y", 300)},
		{"cut to the last 300", long, "stderr: …" + long[3:]},
		{"control characters", "bad\x1b[0m", `stderr: bad\x1b[0m`},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			if got := pluginDoctorStderrTail([]byte(testCase.stderr)); got != testCase.want {
				t.Fatalf("pluginDoctorStderrTail(%q) = %q, want %q", testCase.stderr, got, testCase.want)
			}
		})
	}
}
