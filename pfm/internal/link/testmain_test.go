package link

import (
	"context"
	"os"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

func TestMain(m *testing.M) { os.Exit(testjail.Run(m)) }

// fakeSSH answers every ssh exec by its host and remote command, standing in for the real ssh.
func fakeSSH(answer func(host, command string) (deps.RunResult, error)) (*Client, *deps.FakeRunner) {
	runner := &deps.FakeRunner{}
	runner.Handle([]string{"ssh"}, func(_ context.Context, call deps.RunCall) (deps.RunResult, error) {
		argv := call.Argv
		return answer(argv[len(argv)-2], argv[len(argv)-1])
	})
	return &Client{Runner: runner, ControlDir: func() (string, error) { return "/ctl", nil }}, runner
}

func answerJSON(body string) func(string, string) (deps.RunResult, error) {
	return func(string, string) (deps.RunResult, error) { return deps.RunResult{Stdout: []byte(body + "\n")}, nil }
}
