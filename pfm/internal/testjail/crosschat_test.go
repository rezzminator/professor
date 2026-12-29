package testjail

import (
	"context"
	"os"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/deps"
)

// A jailed package's crosschat answers its doctor and nothing else.
func TestDefaultCrosschatAnswersItsDoctorAlone(t *testing.T) {
	const healthy = `[{"status":"ok","check":"binary","text":"crosschat 9.0.0-testjail"}]` + "\n"
	for _, test := range []struct {
		args       []string
		wantExit   int
		wantStdout string
	}{{[]string{"doctor", "--json"}, 0, healthy}, {[]string{"mcp"}, 1, ""}} {
		argv := append([]string{os.Getenv("CROSSCHAT_BIN")}, test.args...)
		result, err := deps.RealRunner{}.Run(context.Background(), argv, deps.RunOptions{})
		if err != nil || result.ExitCode != test.wantExit || string(result.Stdout) != test.wantStdout {
			t.Errorf(
				"%q = %d, %q, %v; want %d, %q",
				argv,
				result.ExitCode,
				result.Stdout,
				err,
				test.wantExit,
				test.wantStdout,
			)
		}
	}
}
