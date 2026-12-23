package statusline

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/statusline/source"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

var weatherSpec = pfmconfig.StatuslineSource{
	Name: "weather", Argv: []string{"weather-now", "--short"}, TTL: 5 * time.Minute, Timeout: 3 * time.Second,
}

func TestCommandSourceReadsTheFirstLineWithoutAShell(t *testing.T) {
	for _, tc := range []struct {
		name      string
		result    deps.RunResult
		failed    error
		want, err string
	}{
		{name: "first line", result: deps.RunResult{Stdout: []byte("12C rain\r\nmore\n")}, want: "12C rain"},
		{name: "no output", want: ""},
		{name: "empty first line", result: deps.RunResult{Stdout: []byte("\nmore\n")}, want: ""},
		{name: "exit status", result: deps.RunResult{ExitCode: 3, Stderr: []byte("no network\nmore")}, err: "exit status 3: no network"},
		{name: "not started", failed: errors.New("executable file not found"), err: "executable file not found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runner := &deps.FakeRunner{}
			runner.Script(weatherSpec.Argv, tc.result, tc.failed)
			value, err := commandSource(runner, "/home/x", weatherSpec).Fetch(context.Background(), "weather")
			calls := runner.Calls()
			if len(calls) != 1 || !slices.Equal(calls[0].Argv, weatherSpec.Argv) || calls[0].Opts.Dir != "/home/x" {
				t.Fatalf("ran %+v, want %q once in /home/x", calls, weatherSpec.Argv)
			}
			if tc.err != "" {
				if err == nil || err.Error() != tc.err {
					t.Fatalf("err %v, want %q", err, tc.err)
				}
				return
			}
			if err != nil || value != tc.want {
				t.Fatalf("value %q (%v), want %q", value, err, tc.want)
			}
		})
	}
}

func TestFifteenChatsRunAConfiguredSourceOncePerTTL(t *testing.T) {
	fake := clock.NewFake(time.Unix(1_786_838_400, 0))
	runner := &deps.FakeRunner{}
	runner.Script(weatherSpec.Argv, deps.RunResult{Stdout: []byte("12C\n")}, nil)
	daemon := source.NewDaemon([]source.Source{commandSource(runner, "/", weatherSpec)}, fake, &bytes.Buffer{})
	defer daemon.Close()
	ask := func() (held source.Answer) {
		for range 15 {
			held = daemon.Answer(source.Request{Source: "weather", Key: "weather"})
		}
		return held
	}
	for run := 1; run <= 2; run++ {
		ask()
		testwait.Until(t, "the run recorded", func() (bool, string) {
			held := ask()
			return held.FetchedAt.Equal(fake.Now()), string(held.Value)
		})
		fake.Advance(weatherSpec.TTL - time.Second)
		ask()
		fake.Advance(time.Second)
	}
	daemon.Close()
	if ran := len(runner.Calls()); ran != 2 {
		t.Fatalf("15 chats over two TTLs ran the command %d times, want 2", ran)
	}
}

func TestCommandRowMarksWhatTheDaemonHolds(t *testing.T) {
	value := func(line string) json.RawMessage {
		body, err := json.Marshal(line)
		if err != nil {
			t.Fatal(err)
		}
		return body
	}
	for _, tc := range []struct {
		name    string
		answer  source.Answer
		down    error
		columns int
		want    string
	}{
		{name: "good", answer: source.Answer{Value: value("12C")}, want: "12C" + reset},
		{name: "colour kept, cursor moves and controls dropped", answer: source.Answer{Value: value("\x1b[32mok\x1b[0m\x1b[2J\a\tb")}, want: "\x1b[32mok\x1b[0m b" + reset},
		{name: "stale", answer: source.Answer{Value: value("12C"), Error: "weather: exit status 1"}, want: "12C" + reset + " " + cWarn + "stale" + reset},
		{name: "stale and empty", answer: source.Answer{Value: value(""), Error: "x"}, want: "weather" + reset + " " + cWarn + "stale" + reset},
		{name: "empty", answer: source.Answer{Value: value("")}},
		{name: "never good", answer: source.Answer{Error: "x"}, want: cWarn + "weather!" + reset},
		{name: "first run", want: dim + "weather …" + reset},
		{name: "daemon down", down: errors.New("refused"), want: cWarn + "weather source daemon down" + reset},
		{name: "not a line", answer: source.Answer{Value: json.RawMessage(`{}`)}, want: cWarn + "weather!" + reset},
		{name: "fits", columns: 10, answer: source.Answer{Value: value("123456")}, want: "123456" + reset},
		{name: "cut", columns: 10, answer: source.Answer{Value: value("1234567")}, want: "12345…" + reset},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runtime := Runtime{
				Columns: tc.columns,
				Warn:    &bytes.Buffer{},
				Source: func(string, string) (source.Answer, error) {
					return tc.answer, tc.down
				},
			}
			if got := commandRow(runtime, "weather"); got != tc.want {
				t.Fatalf("row %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRenderDrawsEachConfiguredSourceInFileOrder(t *testing.T) {
	runtime := weeklyRuntime(t)
	runtime.CommandSources = []string{"weather", "queue"}
	runtime.Source = func(name, _ string) (source.Answer, error) {
		if name == pfmconfig.StatuslineSourceCodexQuota {
			return source.Answer{Value: json.RawMessage(`{}`)}, nil
		}
		return source.Answer{Value: json.RawMessage(`"` + name + ` ok"`)}, nil
	}
	lines := weeklyLines(t, runtime, `{}`)
	got := []string{stripANSICodes(lines[len(lines)-2]), stripANSICodes(lines[len(lines)-1])}
	if want := []string{"weather ok", "queue ok"}; !slices.Equal(got, want) {
		t.Fatalf("rows %q, want %q", lines, want)
	}
}
