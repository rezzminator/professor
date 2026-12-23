//go:build jail

// Subject: thinking-harder's keeper as a real process (kill 0, /proc argv) behind the effort segment.

package statusline

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// While thinking-harder's live keeper holds a level, the line shows that
// level marked "requested", the same in every mode: the plugin rewrites each
// request's effort, so the payload's session level is not what is sent. Off, no
// level, no file or no live keeper reads exactly as without the plugin; only a
// broken state file adds ERR. Thinking is separate.
func TestModelSegmentCarriesEffort(t *testing.T) {
	withSession := strings.Replace(styledPayload, `"session_name"`, `"session_id":"sess-1","session_name"`, 1)
	withoutEffort := strings.Replace(withSession, `"effort":{"level":"high"},`, "", 1)
	thinkingOff := strings.Replace(withSession, `"enabled":true`, `"enabled":false`, 1)
	atLevel := func(level string) string {
		return strings.Replace(withSession, `"effort":{"level":"high"}`, `"effort":{"level":"`+level+`"}`, 1)
	}
	byTranscript := strings.Replace(
		styledPayload,
		`"session_name"`,
		`"transcript_path":"/work/projects/sess-2.jsonl","session_name"`,
		1,
	)
	keeper := startKeeper(t)
	live := strconv.Itoa(keeper)
	dead := strconv.Itoa(reapedPID(t))
	self := strconv.Itoa(os.Getpid())
	// line is the plugin's state line with its keeper ("" leaves the key out).
	line := func(mode, level, keeper string) string {
		keeperField := ""
		if keeper != "" {
			keeperField = `,"keeper":` + keeper
		}
		return `{"version":4,"mode":"` + mode + `","level":` + level + `,"reason":"a lookup over logs"` +
			keeperField + `,"updatedAt":"2026-10-17T09:30:00.000Z"}` + "\n"
	}
	state := func(mode, level string) string { return line(mode, level, live) }
	const sess1 = ".local/state/thinking-harder/state.sess-1.json"
	for _, testcase := range []struct {
		name, payload, file, content, want, colour, frame, warn string
		// barColour is the level's own colour on the bar of a segment in the
		// effort colour; ERR, STALE and a level-less segment leave it "": their
		// bar wears the segment's colour.
		barColour                       string
		directory, fifo, unreadableArgs bool
	}{
		{name: "auto at medium", payload: atLevel("medium"), file: sess1, content: state("auto", `"medium"`), want: "◆ Opus 4·▰▰ medium · requested │ ", colour: cEffort, barColour: cGood},
		{name: "auto at low", payload: atLevel("low"), file: sess1, content: state("auto", `"low"`), want: "◆ Opus 4·▰ low · requested │ ", colour: cEffort, barColour: cWindow},
		{name: "auto before the first request shows the session's level", payload: withSession, file: sess1, content: state("auto", "null"), want: "◆ Opus 4·▰▰▰ high │ ", colour: cEffort, barColour: cWarn},
		{name: "auto before the first request with no session level", payload: withoutEffort, file: sess1, content: state("auto", "null"), want: "◆ Opus 4·effort unknown │ ", colour: cEffort},
		{name: "the main chat's own level", payload: withSession, file: sess1, content: state("model", `"high"`), want: "◆ Opus 4·▰▰▰ high · requested │ ", colour: cEffort, barColour: cWarn},
		{name: "the main chat at max", payload: atLevel("max"), file: sess1, content: state("model", `"max"`), want: "◆ Opus 4·▰▰▰▰▰ max · requested │ ", colour: cEffort, barColour: cBad},
		{name: "the user's pin", payload: atLevel("xhigh"), file: sess1, content: state("pin", `"xhigh"`), want: "◆ Opus 4·▰▰▰▰ xhigh · requested │ ", colour: cEffort, barColour: cElapsed},
		{name: "off at the payload level", payload: withSession, file: sess1, content: state("off", "null"), want: "◆ Opus 4·▰▰▰ high │ ", colour: cEffort, barColour: cWarn},
		{name: "off ignores a held level", payload: atLevel("medium"), file: sess1, content: state("off", `"xhigh"`), want: "◆ Opus 4·▰▰ medium │ ", colour: cEffort, barColour: cGood},
		{name: "off without a payload level", payload: withoutEffort, file: sess1, content: state("off", "null"), want: "◆ Opus 4·effort unknown │ ", colour: cEffort},
		{name: "auto's level replaces the session's", payload: withSession, file: sess1, content: state("auto", `"medium"`), want: "◆ Opus 4·▰▰ medium · requested │ ", colour: cEffort, barColour: cGood},
		{name: "the pin's level replaces the session's", payload: withSession, file: sess1, content: state("pin", `"xhigh"`), want: "◆ Opus 4·▰▰▰▰ xhigh · requested │ ", colour: cEffort, barColour: cElapsed},
		{name: "the model's level shows without a session level", payload: withoutEffort, file: sess1, content: state("model", `"high"`), want: "◆ Opus 4·▰▰▰ high · requested │ ", colour: cEffort, barColour: cWarn},
		{name: "session from the transcript name", payload: byTranscript, file: ".local/state/thinking-harder/state.sess-2.json", content: state("auto", `"high"`), want: "◆ Opus 4·▰▰▰ high · requested │ ", colour: cEffort, barColour: cWarn},
		{name: "unreadable", payload: withSession, file: sess1, directory: true, want: "◆ Opus 4·▰▰▰ high · ERR │ ", colour: cBad, warn: "statusline: thinking-harder state {home}/.local/state/thinking-harder/state.sess-1.json (effort shows ERR): read: not a regular file (d---------)\n"},
		{name: "a pipe, never waited on", payload: withSession, file: sess1, fifo: true, want: "◆ Opus 4·▰▰▰ high · ERR │ ", colour: cBad, warn: "statusline: thinking-harder state {home}/.local/state/thinking-harder/state.sess-1.json (effort shows ERR): read: not a regular file (p---------)\n"},
		{name: "garbage", payload: withSession, file: sess1, content: "not json\n", want: "◆ Opus 4·▰▰▰ high · ERR │ ", colour: cBad, warn: "statusline: thinking-harder state {home}/.local/state/thinking-harder/state.sess-1.json (effort shows ERR): parse \"not json\": invalid character 'o' in literal null (expecting 'u')\n"},
		{name: "empty file", payload: withSession, file: sess1, content: "", want: "◆ Opus 4·▰▰▰ high · ERR │ ", colour: cBad, warn: "statusline: thinking-harder state {home}/.local/state/thinking-harder/state.sess-1.json (effort shows ERR): parse \"\": unexpected end of JSON input\n"},
		{name: "unknown version", payload: withSession, file: sess1, content: strings.Replace(state("auto", `"medium"`), `"version":4`, `"version":5`, 1), want: "◆ Opus 4·▰▰▰ high · ERR │ ", colour: cBad, warn: "statusline: thinking-harder state {home}/.local/state/thinking-harder/state.sess-1.json (effort shows ERR): version 5, want 4\n"},
		{name: "version 3", payload: withSession, file: sess1, content: strings.Replace(state("auto", `"medium"`), `"version":4`, `"version":3`, 1), want: "◆ Opus 4·▰▰▰ high · ERR │ ", colour: cBad, warn: "statusline: thinking-harder state {home}/.local/state/thinking-harder/state.sess-1.json (effort shows ERR): version 3, want 4\n"},
		{name: "version 3 the retired plugin's keeper holds: as without the plugin", payload: withSession, file: sess1, content: strings.Replace(line("model", `"high"`, self), `"version":4`, `"version":3`, 1), want: "◆ Opus 4·▰▰▰ high │ ", colour: cEffort, barColour: cWarn},
		{name: "version 3 left by a gone keeper: as without the plugin", payload: withSession, file: sess1, content: strings.Replace(line("model", `"high"`, dead), `"version":4`, `"version":3`, 1), want: "◆ Opus 4·▰▰▰ high │ ", colour: cEffort, barColour: cWarn},
		{name: "no keeper: a retired producer's line reads as without the plugin", payload: withSession, file: sess1, content: line("auto", `"medium"`, ""), want: "◆ Opus 4·▰▰▰ high │ ", colour: cEffort, barColour: cWarn},
		{name: "keeper not an integer", payload: withSession, file: sess1, content: line("auto", `"medium"`, "1.5"), want: "◆ Opus 4·▰▰▰ high · ERR │ ", colour: cBad, warn: "statusline: thinking-harder state {home}/.local/state/thinking-harder/state.sess-1.json (effort shows ERR): keeper \"1.5\" is no pid\n"},
		{name: "keeper a string", payload: withSession, file: sess1, content: line("auto", `"medium"`, `"`+live+`"`), want: "◆ Opus 4·▰▰▰ high · ERR │ ", colour: cBad, warn: "statusline: thinking-harder state {home}/.local/state/thinking-harder/state.sess-1.json (effort shows ERR): keeper \"\\\"{live}\\\"\" is no pid\n"},
		{name: "keeper negative", payload: withSession, file: sess1, content: line("auto", `"medium"`, "-3"), want: "◆ Opus 4·▰▰▰ high · ERR │ ", colour: cBad, warn: "statusline: thinking-harder state {home}/.local/state/thinking-harder/state.sess-1.json (effort shows ERR): keeper \"-3\" is no pid\n"},
		{name: "keeper null", payload: withSession, file: sess1, content: line("auto", `"medium"`, "null"), want: "◆ Opus 4·▰▰▰ high │ ", colour: cEffort, barColour: cWarn},
		{name: "no keeper vouches: as without the plugin", payload: withSession, file: sess1, content: line("model", `"high"`, "0"), want: "◆ Opus 4·▰▰▰ high │ ", colour: cEffort, barColour: cWarn},
		{name: "stale without a payload level: as without the plugin", payload: withoutEffort, file: sess1, content: line("auto", `"medium"`, "0"), want: "◆ Opus 4·effort unknown │ ", colour: cEffort},
		{name: "the keeper is gone", payload: withSession, file: sess1, content: line("pin", `"xhigh"`, dead), want: "◆ Opus 4·▰▰▰ high │ ", colour: cEffort, barColour: cWarn},
		{name: "the pid is no keeper", payload: withSession, file: sess1, content: line("auto", `"medium"`, self), want: "◆ Opus 4·▰▰▰ high │ ", colour: cEffort, barColour: cWarn},
		{name: "the keeper's argv unreadable", payload: withSession, file: sess1, content: line("auto", `"medium"`, self), unreadableArgs: true, want: "◆ Opus 4·▰▰▰ high · ERR │ ", colour: cBad, warn: "statusline: thinking-harder state {home}/.local/state/thinking-harder/state.sess-1.json (effort shows ERR): read keeper {self} argv: read {home}/proc/{self}/cmdline: is a directory\n"},
		{name: "unknown mode", payload: withSession, file: sess1, content: state("turbo", `"medium"`), want: "◆ Opus 4·▰▰▰ high · ERR │ ", colour: cBad, warn: "statusline: thinking-harder state {home}/.local/state/thinking-harder/state.sess-1.json (effort shows ERR): unknown mode \"turbo\"\n"},
		{name: "level not in the five shows its word as requested", payload: withSession, file: sess1, content: state("auto", `"ultra"`), want: "◆ Opus 4·effort ultra (unknown) · requested │ ", colour: cEffort},
		{name: "the main chat's level missing", payload: withSession, file: sess1, content: state("model", "null"), want: "◆ Opus 4·▰▰▰ high · ERR │ ", colour: cBad, warn: "statusline: thinking-harder state {home}/.local/state/thinking-harder/state.sess-1.json (effort shows ERR): mode model without a level\n"},
		{name: "the pin's level missing", payload: withSession, file: sess1, content: state("pin", "null"), want: "◆ Opus 4·▰▰▰ high · ERR │ ", colour: cBad, warn: "statusline: thinking-harder state {home}/.local/state/thinking-harder/state.sess-1.json (effort shows ERR): mode pin without a level\n"},
		{name: "error without a payload level", payload: withoutEffort, file: sess1, content: "{", want: "◆ Opus 4·effort unknown · ERR │ ", colour: cBad, warn: "statusline: thinking-harder state {home}/.local/state/thinking-harder/state.sess-1.json (effort shows ERR): parse \"{\": unexpected end of JSON input\n"},
		{name: "no state file", payload: withSession, want: "◆ Opus 4·▰▰▰ high │ ", colour: cEffort, barColour: cWarn},
		{name: "no session to name a file", payload: styledPayload, file: ".local/state/thinking-harder/state.json", content: state("auto", `"medium"`), want: "◆ Opus 4·▰▰▰ high │ ", colour: cEffort, barColour: cWarn},
		{name: "thinking off keeps the requested level", payload: thinkingOff, file: sess1, content: state("auto", `"high"`), want: "◆ Opus 4·▰▰▰ high · requested │ ", colour: cEffort, barColour: cWarn},
		{name: "thinking absent keeps effort", payload: strings.Replace(withSession, `"thinking":{"enabled":true},`, "", 1), want: "◆ Opus 4·▰▰▰ high │ ", colour: cEffort, barColour: cWarn},
		{name: "thinking off still reports state errors", payload: thinkingOff, file: sess1, content: "{", want: "◆ Opus 4·▰▰▰ high · ERR │ ", colour: cBad, warn: "statusline: thinking-harder state {home}/.local/state/thinking-harder/state.sess-1.json (effort shows ERR): parse \"{\": unexpected end of JSON input\n"},
		{name: "without effort", payload: withoutEffort, want: "◆ Opus 4·effort unknown │ ", colour: cEffort},
		{name: "gpt without thinking keeps reported effort", payload: strings.Replace(strings.Replace(withSession, "Opus 4", "gpt-6-Astra", 1), `"thinking":{"enabled":true},`, "", 1), file: sess1, content: state("off", "null"), want: "·▰▰▰ high │ ", colour: cEffort, barColour: cWarn, frame: "\x1b[0m\x1b[38;5;51m● gpt-6-Astra\x1b[0m\x1b[38;5;245m·\x1b[0m{effort} \x1b[2m│\x1b[0m \x1b[1;34msample\x1b[0m \x1b[2m│\x1b[0m \x1b[97m🔖 BUILDER:1\x1b[0m \x1b[2m│\x1b[0m \x1b[2;90m·\x1b[m \x1b[2;90m·\x1b[m"},
		{name: "gpt effort unproved remains unknown", payload: strings.Replace(strings.Replace(withoutEffort, "Opus 4", "gpt-6-Astra", 1), `"enabled":true`, `"enabled":false`, 1), file: sess1, content: state("off", "null"), want: "·effort unknown │ ", colour: cEffort, frame: "\x1b[0m\x1b[38;5;51m● gpt-6-Astra\x1b[0m\x1b[38;5;245m·\x1b[0m{effort} \x1b[2m│\x1b[0m \x1b[1;34msample\x1b[0m \x1b[2m│\x1b[0m \x1b[97m🔖 BUILDER:1\x1b[0m \x1b[2m│\x1b[0m \x1b[2;90m·\x1b[m \x1b[2;90m·\x1b[m"},
	} {
		t.Run(testcase.name, func(t *testing.T) {
			home := t.TempDir()
			if err := os.MkdirAll(filepath.Join(home, "tmux"), 0o700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(home, testcase.file)
			if testcase.file != "" {
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if testcase.directory {
					if err := os.Mkdir(path, 0o700); err != nil {
						t.Fatal(err)
					}
				} else if testcase.fifo {
					if err := syscall.Mkfifo(path, 0o600); err != nil {
						t.Fatal(err)
					}
				} else if err := os.WriteFile(path, []byte(testcase.content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if testcase.unreadableArgs {
				// A proc tree at the runtime's root whose argv entry for the pid
				// cannot be read: the process is alive, its argv unknown.
				if err := os.MkdirAll(filepath.Join(home, "proc", self, "cmdline"), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			l1, warn := renderEffort(t, home, testcase.payload)
			{
				effort := testcase.want[strings.Index(testcase.want, "·")+len("·") : strings.Index(testcase.want, " │ ")]
				// A painted bar opens the segment in its own colour; the level word
				// and what follows wear the effort colour.
				open := testcase.colour
				if testcase.barColour != "" {
					bar, rest, _ := strings.Cut(effort, " ")
					open, effort = testcase.barColour, bar+reset+testcase.colour+" "+rest
				}
				// line 1 is one frame around the segment, painted as the case says
				frame := testcase.frame
				if frame == "" {
					frame = "\x1b[0m\x1b[38;5;51m◆ Opus 4\x1b[0m\x1b[38;5;245m·\x1b[0m{effort} \x1b[2m│\x1b[0m \x1b[1;34msample\x1b[0m \x1b[2m│\x1b[0m \x1b[97m🔖 BUILDER:1\x1b[0m \x1b[2m│\x1b[0m \x1b[2;90m·\x1b[m \x1b[2;90m·\x1b[m"
				}
				if got := strings.Replace(l1, open+effort+reset, "{effort}", 1); got != frame {
					t.Errorf("line 1 frame = %q, want %q", got, frame)
				}
			}
			if got := strings.NewReplacer(home, "{home}", live, "{live}", self, "{self}").
				Replace(warn); got != testcase.warn {
				t.Errorf("warn = %q, want %q", got, testcase.warn)
			}
		})
	}
}

// startKeeper starts a process with thinking-harder's keeper argv (its src/state.ts
// KEEPER_ARGV, last element KEEPER_MARK) for the test's life and returns its pid.
func startKeeper(t *testing.T) int {
	t.Helper()
	// The keeper blocks reading its stdin, which the test holds open: it ends
	// when the test kills it or the test process goes (the pipe closes).
	keeper := exec.Command("/bin/sh", "-c", `read -r _`, "thinking-harder-keeper")
	hold, err := keeper.StdinPipe()
	if err != nil {
		t.Fatalf("hold the keeper's stdin: %v", err)
	}
	if err := keeper.Start(); err != nil {
		t.Fatalf("start the keeper: %v", err)
	}
	t.Cleanup(func() {
		_ = hold.Close()
		if err := keeper.Process.Kill(); err != nil {
			t.Errorf("kill the keeper %d: %v", keeper.Process.Pid, err)
		}
		_ = keeper.Wait() // killed: its exit status is the signal
	})
	// The cases read the keeper through the status line's own probe: wait until
	// it vouches, so a keeper not yet visible as one never reads as "no plugin".
	isKeeper := keeperProbe(gather.NewProcFS(""), gather.ProcessAlive)
	testwait.Until(t, "the keeper to read as a live keeper", func() (bool, string) {
		live, err := isKeeper(keeper.Process.Pid)
		return live, fmt.Sprintf("keeper %d: live=%t err=%v", keeper.Process.Pid, live, err)
	})
	return keeper.Process.Pid
}

// reapedPID is the pid of a child that ran, exited and was reaped: no process.
func reapedPID(t *testing.T) int {
	t.Helper()
	child := exec.Command("/bin/sh", "-c", "exit 0")
	if err := child.Run(); err != nil {
		t.Fatalf("run a child to reap: %v", err)
	}
	return child.Process.Pid
}

// renderEffort renders one main statusline over a throwaway runtime rooted at
// home and returns the raw first line and the render's warn output.
func renderEffort(t *testing.T, home, payload string) (string, string) {
	t.Helper()
	var warn bytes.Buffer
	type rendered struct {
		text string
		err  error
	}
	done := make(chan rendered, 1)
	go func() {
		text, err := Render(context.Background(), []byte(payload), Runtime{
			Now:      func() time.Time { return time.Unix(1_786_838_400, 0) },
			Home:     home,
			CacheDir: filepath.Join(home, "cache"),
			TmuxDir:  filepath.Join(home, "tmux"),
			ProcRoot: filepath.Join(home, "proc"),
			Columns:  120,
			UID:      1000,
			Env:      map[string]string{},
			Warn:     &warn,
		})
		done <- rendered{text, err}
	}()
	// A render that waits on what sits at the state path fails here, never
	// hangs the suite.
	got, _ := testwait.Receive(t, "the render to return under "+home, done)
	if got.err != nil {
		t.Fatal(got.err)
	}
	return strings.Split(got.text, "\n")[0], warn.String()
}
