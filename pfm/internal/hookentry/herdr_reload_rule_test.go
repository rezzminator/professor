package hookentry

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
)

func TestHerdrStateSyncsTheReloadRuleOnClaudeSessionStartOnly(t *testing.T) {
	const payload = `{"session_id":"6b1a2c3d-0000-4000-8000-000000000001","hook_event_name":"SessionStart","source":"startup"}`
	for _, test := range []struct {
		name      string
		args      []string
		onHerdr   bool
		syncErr   error
		wantCalls int
		wantErr   string
	}{
		{"claude start", []string{"--engine", "claude", "start"}, true, nil, 1, ""},
		{
			"claude start fails open",
			[]string{"--engine", "claude", "start"},
			true, errors.New("boom"),
			1, "pfm internal herdr-state start: herdr plugin-reload rule: boom (fail-open)\n",
		},
		{"claude idle", []string{"--engine", "claude", "idle"}, true, nil, 0, ""},
		{
			"codex start",
			[]string{"--engine", "codex", "start"},
			true, nil, 0,
			"pfm internal herdr-state start: read the command line of pid 50, the Codex process of session " +
				"6b1a2c3d-0000-4000-8000-000000000001 (unmapped, skipped): fake process table has no command line for pid 50 (fail-open)\n",
		},
		{"claude start without herdr", []string{"--engine", "claude", "start"}, false, nil, 0, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			jail := newHerdrJail(t)
			clock := int64(1_000_000)
			env := map[string]string{}
			if test.onHerdr {
				env["HERDR_BIN_PATH"] = "/usr/bin/herdr"
			}
			deps := jail.deps(env, &clock)
			calls := 0
			deps.syncReloadRule = func(context.Context) error {
				calls++
				return test.syncErr
			}
			var stderr bytes.Buffer
			if rc := reportToHerdr(test.args, strings.NewReader(payload), &stderr, deps); rc != 0 {
				t.Fatalf("rc = %d, want 0 (stderr %q)", rc, stderr.String())
			}
			if calls != test.wantCalls {
				t.Fatalf("reload-rule syncs = %d, want %d", calls, test.wantCalls)
			}
			if stderr.String() != test.wantErr {
				t.Fatalf("stderr = %q, want %q", stderr.String(), test.wantErr)
			}
		})
	}
}
