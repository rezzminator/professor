package chatrouter

import (
	"context"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/deps"
)

// The fake serves only its own binary's MCP server; every other command stays with the runner under it.
func TestFakeCrosschatLeavesOtherCommandsToTheRunnerUnderIt(t *testing.T) {
	rest := &deps.FakeRunner{}
	rest.Script([]string{"git", "status"}, deps.RunResult{Stdout: []byte("clean")}, nil)
	runner := (&FakeCrosschat{}).Runner("/bin/crosschat", rest)
	result, err := runner.Run(context.Background(), []string{"git", "status"}, deps.RunOptions{})
	if err != nil || string(result.Stdout) != "clean" {
		t.Fatalf("git status = %q, %v; want the scripted answer", result.Stdout, err)
	}
	if _, err := runner.Start(
		context.Background(),
		[]string{"/bin/crosschat", "watch"},
		deps.StartOptions{StdinPipe: true},
	); err == nil {
		t.Fatal("crosschat watch was served, want the runner's own refusal")
	}
}
