package main

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/obs"
)

// TestRunInternalRecordsEveryDispatchUnderTheHooksComponent: the internal
// dispatcher is the hooks door — a dispatched name writes one comp=hooks
// record with the hook, its decision and exit; an unknown name is recorded
// too, as the non-blocking error it exits with.
func TestRunInternalRecordsEveryDispatchUnderTheHooksComponent(t *testing.T) {
	_, recorder := obs.Test(t)
	var stdout, stderr bytes.Buffer
	if code := runInternal([]string{"store-guard"}, &stdout, &stderr, commandRuntime{}); code != 0 {
		t.Fatalf("store-guard exit = %d, stderr=%q", code, stderr.String())
	}
	if code := runInternal([]string{"hook-from-a-newer-pfm"}, &stdout, &stderr, commandRuntime{}); code != 1 {
		t.Fatalf("unknown exit = %d", code)
	}
	records := recorder.Records()
	if len(records) != 2 {
		t.Fatalf("records = %d, want one per dispatch: %s", len(records), recorder.Raw())
	}
	for _, record := range records {
		if record.Message != "hooks.run" {
			t.Fatalf("record = %s, want hooks.run", record.Message)
		}
		if comp, _ := record.Field(obs.FieldComp); comp != "hooks" {
			t.Fatalf("comp = %v, want hooks", comp)
		}
		if _, found := record.Field(obs.FieldDur); !found {
			t.Fatalf("no dur_ms: %v", record.Fields)
		}
	}
	if hook, _ := records[0].Field("hook"); hook != "store-guard" {
		t.Fatalf("hook = %v", hook)
	}
	// With no payload on stdin the fail-open hook answers nothing and exits
	// 0, which the door reads as allow.
	if decision, _ := records[0].Field("decision"); decision != "allow" {
		t.Fatalf("store-guard decision = %v, want allow", decision)
	}
	if decision, _ := records[1].Field("decision"); decision != "error" {
		t.Fatalf("unknown subcommand decision = %v, want error", decision)
	}
	if exit, _ := records[1].Field(obs.FieldExit); exit != float64(1) {
		t.Fatalf("unknown subcommand exit = %v, want 1", exit)
	}
}

// TestHookEventDecidesAsItsSeparateCommands: a Bash call judged by the one
// merged PreToolUse command gets the decision, and every reason, that the two
// commands of a chat opened before it give one by one.
func TestHookEventDecidesAsItsSeparateCommands(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	type answer struct {
		Specific struct {
			Decision string `json:"permissionDecision"`
			Reason   string `json:"permissionDecisionReason"`
		} `json:"hookSpecificOutput"`
	}
	decode := func(raw string) (decoded answer) {
		if raw != "" {
			if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
				t.Fatalf("answer %q: %v", raw, err)
			}
		}
		return decoded
	}
	prompt := filepath.Join(home, ".claude", "agents", "a.md")
	for _, tc := range []struct {
		payload string
		denying int // how many of the separate commands deny
	}{
		{`{"tool_name":"Bash","tool_input":{"command":"ls -la"}}`, 0},
		{`{"tool_name":"Bash","agent_type":"flights:speccer","tool_input":{"command":"echo waiting"}}`, 1},
		{`{"tool_name":"Bash","tool_input":{"command":"CLAUDE_CONFIG_DIR=~/.claude claude plugin list"}}`, 1},
		{`{"tool_name":"Bash","tool_input":{"command":"git commit -m x"}}`, 0},
		{
			`{"tool_name":"Bash","agent_type":"flights:speccer","tool_input":{"command":"until [ -s returns/a ]; ` +
				`do CLAUDE_CONFIG_DIR=~/.claude claude plugin list; done"}}`, 2,
		},
		{`{"tool_name":"Write","tool_input":{"file_path":"` + prompt + `"}}`, 0},
		{`{"tool_name":"Read","tool_input":{"file_path":"` + prompt + `"}}`, 0},
		{`{"tool_name":"Bash","tool_input":`, 0},
	} {
		tool := "Bash"
		if value := strings.Split(tc.payload, `"`); len(value) > 3 {
			tool = value[3]
		}
		var reasons []string
		var separateStderr strings.Builder
		for _, job := range claudelaunch.HookJobs(home) {
			if job.Event != "PreToolUse" || !job.Selects(tool) {
				continue
			}
			var stdout, stderr bytes.Buffer
			if code := internalEntries(commandRuntime{}).Job(
				strings.Fields(job.Command)[1:], strings.NewReader(tc.payload), &stdout, &stderr,
			); code != 0 {
				t.Fatalf("%s: %s exit %d", tc.payload, job.Name, code)
			}
			separateStderr.WriteString(stderr.String())
			if one := decode(stdout.String()); one.Specific.Decision == "deny" {
				reasons = append(reasons, one.Specific.Reason)
			}
		}
		if len(reasons) != tc.denying {
			t.Errorf("%s: %d separate denies, want %d: %q", tc.payload, len(reasons), tc.denying, reasons)
		}
		var stdout, stderr bytes.Buffer
		code := internalEntries(commandRuntime{}).Run(
			clock.NewFake(time.Unix(0, 0)), []string{"hook-event", "PreToolUse"},
			strings.NewReader(tc.payload), &stdout, &stderr,
		)
		want := answer{}
		if tc.denying != 0 {
			want.Specific.Decision, want.Specific.Reason = "deny", strings.Join(reasons, "\n\n")
		}
		if got := decode(stdout.String()); code != 0 || got != want {
			t.Errorf("%s: merged = %d %+v, separate %+v", tc.payload, code, got, want)
		}
		if stderr.String() != separateStderr.String() {
			t.Errorf("%s: merged stderr %q, separate %q", tc.payload, stderr.String(), separateStderr.String())
		}
	}
}
