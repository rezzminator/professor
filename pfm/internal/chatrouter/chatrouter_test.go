package chatrouter

import (
	"bytes"
	"context"
	"os"
	"slices"
	"strings"
	"testing"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

func TestMain(m *testing.M) { os.Exit(testjail.Run(m)) }

func TestPickReadsTheSwitchAndTheBinary(t *testing.T) {
	onPath := &deps.FakeRunner{}
	onPath.ScriptLookPath("crosschat", "/bin/crosschat", nil)
	missing := &deps.FakeRunner{}
	named := &deps.FakeRunner{}
	named.ScriptLookPath("/env/cc", "/env/cc", nil)
	named.ScriptLookPath("/cfg/cc", "/cfg/cc", nil)
	for _, test := range []struct {
		name    string
		env     map[string]string
		chat    pfmconfig.ChatConfig
		runner  *deps.FakeRunner
		wantOn  bool
		wantBin string
		wantErr string
	}{
		{name: "default", chat: pfmconfig.ChatConfig{Router: "pfm"}, runner: onPath},
		{name: "unset", runner: onPath},
		{
			name: "config", chat: pfmconfig.ChatConfig{Router: "crosschat"}, runner: onPath, wantOn: true,
			wantBin: "/bin/crosschat",
		},
		{
			name: "env on", env: map[string]string{EnvRouter: "crosschat"}, runner: onPath, wantOn: true,
			wantBin: "/bin/crosschat",
		},
		{
			name: "env off", env: map[string]string{EnvRouter: "pfm"}, chat: pfmconfig.ChatConfig{Router: "crosschat"},
			runner: onPath,
		},
		{
			name: "env bin first", env: map[string]string{EnvRouter: "crosschat", EnvBin: "/env/cc"},
			chat: pfmconfig.ChatConfig{CrosschatBin: "/cfg/cc"}, runner: named, wantOn: true, wantBin: "/env/cc",
		},
		{
			name: "config bin", chat: pfmconfig.ChatConfig{Router: "crosschat", CrosschatBin: "/cfg/cc"}, runner: named,
			wantOn: true, wantBin: "/cfg/cc",
		},
		{
			name: "configured binary missing", chat: pfmconfig.ChatConfig{Router: "crosschat", CrosschatBin: "/cfg/cc"},
			runner: missing,
			wantErr: `chat router is crosschat but no crosschat binary was found (exec: "/cfg/cc": executable ` +
				`file not found in $PATH): set CROSSCHAT_BIN or chat.crosschat_bin to it, or set the router back to ` +
				`pfm (PFM_CHAT_ROUTER=pfm or chat.router "pfm")`,
		},
		{
			name: "unknown router", env: map[string]string{EnvRouter: "herdr"}, runner: onPath,
			wantErr: `chat router "herdr" is neither pfm nor crosschat`,
		},
		{
			name: "no binary", chat: pfmconfig.ChatConfig{Router: "crosschat"}, runner: missing,
			wantErr: `chat router is crosschat but no crosschat binary was found (exec: "crosschat": executable ` +
				`file not found in $PATH): set CROSSCHAT_BIN or chat.crosschat_bin to it, or set the router back to ` +
				`pfm (PFM_CHAT_ROUTER=pfm or chat.router "pfm")`,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			router, on, err := Pick(func(key string) string { return test.env[key] }, test.chat, test.runner)
			gotErr := ""
			if err != nil {
				gotErr = err.Error()
			}
			if on != test.wantOn || router.Bin != test.wantBin || gotErr != test.wantErr {
				t.Fatalf(
					"Pick = %q %v %q, want %q %v %q",
					router.Bin,
					on,
					gotErr,
					test.wantBin,
					test.wantOn,
					test.wantErr,
				)
			}
		})
	}
}

func TestAskCallsOneToolAndFallsThroughOnNoSuchChatAndNoTerminal(t *testing.T) {
	for _, test := range []struct {
		name     string
		answer   FakeAnswer
		want     Answer
		wantFell bool
		wantErr  string
	}{
		{
			name: "answered", answer: FakeAnswer{Text: "the answer", JSON: map[string]any{"answer": "a"}},
			want: Answer{Text: "the answer", JSON: []byte(`{"answer":"a"}`)},
		},
		{
			name: "not running", answer: FakeAnswer{Exit: 3, Text: "crosschat: w1 is not running", Failed: true},
			want: Answer{Exit: 3, Text: "crosschat: w1 is not running", Failed: true},
		},
		{
			name: "timed out", answer: FakeAnswer{Exit: 5, Text: "still working"},
			want: Answer{Exit: 5, Text: "still working"},
		},
		{
			name: "no such chat", answer: FakeAnswer{Exit: 4, Text: "crosschat: no chat w1", Failed: true},
			wantFell: true,
		},
		{
			name: "no terminal", answer: FakeAnswer{Exit: 9, Text: "crosschat: w1 has no terminal", Failed: true},
			wantFell: true,
		},
		{
			name: "no exit", answer: FakeAnswer{Text: "odd", Bare: true},
			wantErr: "crosschat tool last: answered without an exit code in its structured content (null): odd",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			runner := &deps.FakeRunner{}
			fake := &FakeCrosschat{Answer: func(FakeCall) FakeAnswer { return test.answer }}
			fake.Serve(runner, "/bin/cc")
			answer, fell, err := Router{Bin: "/bin/cc", Runner: runner}.Ask(context.Background(),
				Request{Tool: "last", Args: map[string]any{"args": []string{"w1"}}})
			gotErr := ""
			if err != nil {
				gotErr = err.Error()
			}
			if gotErr != test.wantErr || fell != test.wantFell || answer.Exit != test.want.Exit ||
				answer.Text != test.want.Text || answer.Failed != test.want.Failed ||
				string(answer.JSON) != string(test.want.JSON) {
				t.Fatalf("Ask = %+v (json %s) fell %v err %q, want %+v (json %s) fell %v err %q",
					answer, answer.JSON, fell, gotErr, test.want, test.want.JSON, test.wantFell, test.wantErr)
			}
			calls := fake.Calls()
			if len(calls) != 1 || calls[0] != (FakeCall{Tool: "last", Args: `{"args":["w1"]}`, Verbs: true}) {
				t.Fatalf("calls = %+v, want one last {\"chat\":\"w1\"} declaring %s", calls, VerbsCapability)
			}
			starts := runner.Starts()
			if len(starts) != 1 || !slices.Equal(starts[0].Argv, []string{"/bin/cc", "mcp"}) {
				t.Fatalf("starts = %+v, want one /bin/cc mcp", starts)
			}
		})
	}
}

func TestRunFallsThroughOnNoSuchChatAndNoTerminal(t *testing.T) {
	for _, test := range []struct {
		name        string
		code        int
		wantFell    bool
		wantStderr  string
		wantCodeOut int
	}{
		{name: "attached", code: 0, wantStderr: "warn\n"},
		{name: "not running", code: 3, wantStderr: "warn\n", wantCodeOut: 3},
		{name: "no such chat", code: 4, wantFell: true, wantCodeOut: 4},
		{name: "no terminal", code: 9, wantFell: true, wantCodeOut: 9},
	} {
		t.Run(test.name, func(t *testing.T) {
			runner := &deps.FakeRunner{}
			runner.ScriptStartOutput([]string{"/bin/cc", "open"}, deps.StartOutput{
				Stdout: "out\n", Stderr: "warn\n", ExitCode: test.code,
			})
			var stdout, stderr bytes.Buffer
			code, fell, err := Router{Bin: "/bin/cc", Runner: runner}.Run(context.Background(),
				Request{Tool: "open", Args: map[string]any{"args": []string{"w1"}}, Exec: true},
				strings.NewReader(""), &stdout, &stderr)
			if err != nil || code != test.wantCodeOut || fell != test.wantFell ||
				stdout.String() != "out\n" || stderr.String() != test.wantStderr {
				t.Fatalf("Run = %d %v %v stdout %q stderr %q, want %d %v stdout %q stderr %q",
					code, fell, err, stdout.String(), stderr.String(),
					test.wantCodeOut, test.wantFell, "out\n", test.wantStderr)
			}
			starts := runner.Starts()
			if len(starts) != 1 || !slices.Equal(starts[0].Argv, []string{"/bin/cc", "open", "w1"}) {
				t.Fatalf("starts = %+v, want one /bin/cc open w1", starts)
			}
		})
	}
}
