package chatrouter

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

func TestMain(m *testing.M) { os.Exit(testjail.Run(m)) }

// installed writes a crosschat nobody runs at path.
func installed(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := testjail.WriteExecutableNeverRun(path, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLocateCrosschatNamesTheNamedOrTheInstalledCrosschatOrSaysHowToInstallIt(t *testing.T) {
	root := t.TempDir()
	home, elsewhere, empty := filepath.Join(
		root,
		"home",
	), filepath.Join(
		root,
		"elsewhere",
	), filepath.Join(
		root,
		"empty",
	)
	stable := installed(t, filepath.Join(home, ".local", "share", "crosschat", "bin", "crosschat"))
	moved := installed(t, filepath.Join(elsewhere, "bin", "crosschat"))
	named := installed(t, filepath.Join(root, "dev", "crosschat"))
	plain := filepath.Join(root, "plain")
	if err := os.WriteFile(plain, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	const mend = " — install it with `make -C pfm host-install` in the Professor clone"
	missing := filepath.Join(empty, ".local", "share", "crosschat", "bin", "crosschat")
	for _, test := range []struct {
		name    string
		home    string
		env     map[string]string
		want    string
		wantErr string
	}{
		{"installed", home, nil, stable, ""},
		{"crosschat's own home moved", home, map[string]string{"CROSSCHAT_HOME": elsewhere}, moved, ""},
		{"named", home, map[string]string{"CROSSCHAT_BIN": named, "CROSSCHAT_HOME": elsewhere}, named, ""},
		{
			"not installed", empty, nil, "",
			"crosschat is not usable at " + missing + ": stat " + missing + ": no such file or directory" + mend,
		},
		{
			"named but no program", home,
			map[string]string{"CROSSCHAT_BIN": plain},
			"",
			"crosschat is not usable at " + plain + ": not executable" + mend,
		},
	} {
		router, err := LocateCrosschat(&paths.MapEnv{Values: test.env, HomeDir: test.home}, &deps.FakeRunner{})
		if router.Bin != test.want || errText(err) != test.wantErr {
			t.Errorf("%s: Locate = %q, %q; want %q, %q", test.name, router.Bin, errText(err), test.want, test.wantErr)
		}
	}
}

// A crosschat that answers no verb is one clear error, whatever broke; a verb that fails is an answer; a call pfm
// itself cut short says so, blames no binary and asks for no install.
func TestAskTellsABrokenCrosschatFromAFailedVerb(t *testing.T) {
	const mend = " — install it with `make -C pfm host-install` in the Professor clone"
	for _, test := range []struct {
		name    string
		tool    string
		answer  FakeAnswer
		cut     bool // the call is cancelled while crosschat works on it
		want    Answer
		wantErr string
	}{
		{
			name: "cancelled by pfm", tool: "resolve", answer: FakeAnswer{JSON: map[string]any{}}, cut: true,
			wantErr: "pfm stopped waiting for crosschat: tool resolve: context canceled",
		},
		{
			name: "answered", tool: "last", answer: FakeAnswer{Text: "the answer", JSON: map[string]any{"answer": "a"}},
			want: Answer{Text: "the answer", JSON: []byte(`{"answer":"a"}`)},
		},
		{
			name: "failed verb", tool: "last", answer: FakeAnswer{Exit: 4, Text: "crosschat: no chat w1", Failed: true},
			want: Answer{Exit: 4, Text: "crosschat: no chat w1"},
		},
		{
			name: "no exit code", tool: "last", answer: FakeAnswer{Text: "odd", Bare: true},
			wantErr: "crosschat at /bin/cc is broken: tool last: answered without an exit code in its " +
				"structured content (null): odd" + mend,
		},
		{
			name: "a verb it does not have", tool: "modal",
			wantErr: `crosschat at /bin/cc is broken: tool modal: calling "tools/call": unknown tool "modal"` + mend,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			asked := make(chan struct{})
			fake := &FakeCrosschat{Answer: func(FakeCall) FakeAnswer {
				if test.cut {
					cancel()
					<-asked // still at work when pfm leaves
				}
				return test.answer
			}}
			server, err := Router{Bin: "/bin/cc", Runner: fake.Runner("/bin/cc", &deps.FakeRunner{})}.
				connect(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			answer, err := server.ask(ctx, newRequest(test.tool, nil, "w1"))
			close(asked)
			if err == nil {
				server.close()
			}
			if errText(err) != test.wantErr || answer.Exit != test.want.Exit || answer.Text != test.want.Text ||
				string(answer.JSON) != string(test.want.JSON) {
				t.Fatalf("ask = %+v (json %s) err %q, want %+v (json %s) err %q",
					answer, answer.JSON, errText(err), test.want, test.want.JSON, test.wantErr)
			}
		})
	}
}

func TestRunPassesTheTerminalAndTheExitCodeThrough(t *testing.T) {
	for _, code := range []int{0, 3, 4, 9} {
		runner := &deps.FakeRunner{}
		runner.ScriptStartOutput([]string{"/bin/cc", "stream"}, deps.StartOutput{
			Stdout: "out\n", Stderr: "warn\n", ExitCode: code,
		})
		var stdout, stderr bytes.Buffer
		got, err := Router{Bin: "/bin/cc", Runner: runner}.Run(context.Background(),
			newRequest("stream", map[string]any{"margin": "2", "raw": true, "then": []string{"a", "b"}}, "w1"),
			strings.NewReader(""), &stdout, &stderr)
		if err != nil || got != code || stdout.String() != "out\n" || stderr.String() != "warn\n" {
			t.Fatalf("Run = %d, %v, stdout %q, stderr %q; want %d, out, warn", got, err, stdout.String(),
				stderr.String(), code)
		}
		want := []string{"/bin/cc", "stream", "--margin", "2", "--raw", "--then", "a", "--then", "b", "w1"}
		if starts := runner.Starts(); len(starts) != 1 || !slices.Equal(starts[0].Argv, want) {
			t.Fatalf("starts = %+v, want one %q", starts, want)
		}
	}
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// killCancels is a crosschat whose stop is when pfm's own context ends.
type killCancels struct {
	deps.Process
	cancel context.CancelFunc
}

func (process killCancels) Kill() error { process.cancel(); return nil }
func (process killCancels) Wait() error { return nil }

// A step that failed on crosschat's own stays crosschat's, though pfm is cancelled while stopping it; a command
// pfm's cancel killed blames no binary.
func TestOnlyACancelBeforeTheFailureExcusesCrosschat(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	server := &conn{bin: "/bin/cc", errs: &bytes.Buffer{}, process: killCancels{cancel: cancel}}
	err := server.broken(ctx, "tool last", io.ErrUnexpectedEOF)
	if want := "crosschat at /bin/cc is broken: tool last: unexpected EOF — install it with " +
		"`make -C pfm host-install` in the Professor clone"; errText(err) != want {
		t.Errorf("broken = %q, want %q", errText(err), want)
	}

	runner := &deps.FakeRunner{}
	runner.ScriptStart(nil, 0, errors.New("signal: killed"), nil)
	_, err = Router{Bin: "/bin/cc", Runner: runner}.Run(ctx, newRequest("open", nil, "w1"), nil, io.Discard, io.Discard)
	if want := "pfm stopped waiting for crosschat: tool open: context canceled"; errText(err) != want {
		t.Errorf("run = %q, want %q", errText(err), want)
	}
}

// A start pfm cancelled is no broken install either, by the MCP door and by the command line.
func TestACancelledStartBlamesNoBinary(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	runner := &deps.FakeRunner{}
	runner.ScriptStart(nil, 0, nil, context.Canceled)
	router := Router{Bin: "/bin/cc", Runner: runner}
	_, connectErr := router.connect(ctx)
	_, runErr := router.Run(ctx, newRequest("open", nil, "w1"), nil, io.Discard, io.Discard)
	for name, err := range map[string]error{"connect": connectErr, "run": runErr} {
		if want := "pfm stopped waiting for crosschat: start: context canceled"; errText(err) != want {
			t.Errorf("%s = %q, want %q", name, errText(err), want)
		}
	}
}
