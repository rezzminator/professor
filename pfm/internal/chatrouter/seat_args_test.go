package chatrouter

import (
	"reflect"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/action"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// The words crosschat and a caller spell for an engine are read apart: the last of a repeated flag counts, and one
// with no value after it is left to the engine.
func TestTakeFlag(t *testing.T) {
	for _, test := range []struct {
		args, rest []string
		value      string
	}{
		{args: []string{"a", "--model", "x", "b"}, rest: []string{"a", "b"}, value: "x"},
		{args: []string{"--model=x", "-m", "y"}, value: "y"},
		{args: []string{"--model"}, rest: []string{"--model"}},
		{args: []string{"--models", "x"}, rest: []string{"--models", "x"}},
		{},
	} {
		if rest, value := takeFlag(
			test.args,
			"--model",
			"-m",
		); !reflect.DeepEqual(rest, test.rest) ||
			value != test.value {
			t.Errorf("takeFlag(%q) = %q, %q; want %q, %q", test.args, rest, value, test.rest, test.value)
		}
	}
}

func TestTakeEffort(t *testing.T) {
	for _, test := range []struct {
		engine     pfmengine.ID
		args, rest []string
		effort     string
	}{
		{engine: pfmengine.Claude, args: []string{"--effort", "high", "x"}, rest: []string{"x"}, effort: "high"},
		{
			engine: pfmengine.Codex, args: []string{"-c", `model_reasoning_effort="low"`, "-c", "k=v", "-c"},
			rest: []string{"-c", "k=v", "-c"}, effort: "low",
		},
		{engine: pfmengine.OpenCode, args: []string{"--variant", "high"}, rest: []string{"--variant", "high"}},
		{engine: pfmengine.OMP, args: []string{"-e", "x", "--thinking=max"}, rest: []string{"-e", "x"}, effort: "max"},
		{engine: pfmengine.OMP, args: []string{"--effort", "high"}, rest: []string{"--effort", "high"}},
	} {
		if rest, effort := takeEffort(
			test.engine,
			test.args,
		); !reflect.DeepEqual(rest, test.rest) ||
			effort != test.effort {
			t.Errorf(
				"takeEffort(%s, %q) = %q, %q; want %q, %q",
				test.engine,
				test.args,
				rest,
				effort,
				test.rest,
				test.effort,
			)
		}
	}
}

func TestCodexSeatArgs(t *testing.T) {
	own := []string{action.CodexBypassFlag, pfmengine.CodexNoDaemon, "-c", "k=v"}
	for _, test := range []struct{ args, want []string }{
		{args: []string{"hi"}, want: []string{action.CodexBypassFlag, "-c", "k=v"}},
		{args: []string{"--sandbox=read-only"}, want: []string{"-c", "k=v"}},
		{args: []string{"-a", "never"}, want: []string{"-c", "k=v"}},
	} {
		if got := codexSeatArgs(own, test.args); !reflect.DeepEqual(got, test.want) {
			t.Errorf("codexSeatArgs beside %q = %q, want %q", test.args, got, test.want)
		}
	}
}

func TestLeadingWords(t *testing.T) {
	for _, test := range []struct {
		engine pfmengine.ID
		args   []string
		want   int
	}{
		{pfmengine.Claude, []string{"word"}, 0},
		{pfmengine.Codex, []string{"exec", "resume", "id", "--json"}, 3},
		{pfmengine.Codex, []string{"resume", "id"}, 2},
		{pfmengine.OpenCode, nil, 0},
		{pfmengine.OMP, []string{"-p", "--mode", "json"}, 1},
		{pfmengine.OMP, []string{"--resume", "id"}, 0},
		{pfmengine.OMP, nil, 0},
	} {
		if got := leadingWords(test.engine, test.args); got != test.want {
			t.Errorf("leadingWords(%s, %q) = %d, want %d", test.engine, test.args, got, test.want)
		}
	}
}
