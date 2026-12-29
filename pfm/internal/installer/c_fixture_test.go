package installer

// What the Claude account, plugin and launcher tests share beyond harness_test.go.

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

// stagePlugins is the plugin host most tests start from: two roster accounts,
// the first primary, and an applying engine over a recording claude.
func stagePlugins(t *testing.T) (inst *engine, runner *pluginRunner, out *bytes.Buffer, home, first string) {
	t.Helper()
	home, binary, first, second := pluginFixture(t)
	runner, out = &pluginRunner{}, &bytes.Buffer{}
	return pluginEngine(home, binary, first, second, runner, out, true), runner, out, home, first
}

// mustEnsure runs the plugin step for an install that has to succeed.
func mustEnsure(t *testing.T, inst *engine) {
	t.Helper()
	if err := inst.ensureClaudePlugins(context.Background()); err != nil {
		t.Fatalf("ensureClaudePlugins: %v\n%s", err, inst.options.Stdout)
	}
}

// wantIn fails unless out holds every one of wants.
func wantIn(t *testing.T, out string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(out, want) {
			t.Fatalf("output lacks %q:\n%s", want, out)
		}
	}
}

// wantNotIn fails when out holds any of unwanted.
func wantNotIn(t *testing.T, out string, unwanted ...string) {
	t.Helper()
	for _, text := range unwanted {
		if strings.Contains(out, text) {
			t.Fatalf("output holds %q:\n%s", text, out)
		}
	}
}
