package installer

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/deps"
)

// TestSyncVSCodeClaudeConfigDir points an installed VS Code settings file at
// the decided account: a different account rewrites it and the ledger, the
// same one leaves its bytes alone, an operator's edit is relinquished and
// kept, a concurrent sync's write of the same account stays owned, a closed
// commit gate (the prompt hook's deadline passed) writes nothing, and a host
// with no owned file never asks for the decision.
func TestSyncVSCodeClaudeConfigDir(t *testing.T) {
	for _, tc := range []struct {
		name          string
		install       bool
		edit          string
		gateClosed    bool
		want          string
		wantErr       string
		wantRewritten bool
		wantValue     string
		wantAsked     bool
		wantOwned     bool
	}{
		{name: "another account rewrites", install: true, want: "next", wantRewritten: true, wantValue: "next", wantAsked: true, wantOwned: true},
		{name: "the same account keeps the file", install: true, want: "primary", wantValue: "primary", wantAsked: true, wantOwned: true},
		{name: "an operator edit is left alone", install: true, edit: "operator", want: "next", wantValue: "operator", wantAsked: true},
		{name: "a concurrent sync's write stays owned", install: true, edit: "next", want: "next", wantValue: "next", wantAsked: true, wantOwned: true},
		{name: "a closed commit gate writes nothing", install: true, gateClosed: true, want: "next", wantValue: "primary", wantAsked: true, wantOwned: true},
		{name: "no install asks nothing", want: "next", wantValue: ""},
		{name: "a failed decision is an error", install: true, wantErr: "decide VS Code's Claude account: boom", wantValue: "primary", wantAsked: true, wantOwned: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			settings := filepath.Join(home, "User", "settings.json")
			writeFixture(t, settings, `{}`)
			inst := newVSCodeExtensionEngine(t, home, nil, true)
			if tc.install {
				inst.options.PrimaryConfigDir = filepath.Join(home, "primary")
				inst.options.vscodeSettingsPaths = []string{settings}
				if err := inst.wireVSCode(); err != nil {
					t.Fatal(err)
				}
			}
			if tc.edit != "" {
				env, err := json.Marshal(
					[]map[string]string{{"name": "CLAUDE_CONFIG_DIR", "value": valueUnder(home, tc.edit)}},
				)
				if err != nil {
					t.Fatal(err)
				}
				raw, err := setJSONCProperty([]byte(readFixture(t, settings)), 0, vscodeEnvironmentKey, env)
				if err != nil {
					t.Fatal(err)
				}
				writeFixture(t, settings, string(raw))
			}
			before := readFixture(t, settings)
			asked := false
			ctx := context.Background()
			if tc.gateClosed {
				ctx = deps.WithCommitGate(ctx, func() (func(), bool) { return func() {}, false })
			}
			rewritten, err := SyncVSCodeClaudeConfigDir(ctx, home, func() (string, error) {
				asked = true
				if tc.wantErr != "" {
					return "", errors.New("boom")
				}
				return filepath.Join(home, tc.want), nil
			})
			if gotErr := errString(err); gotErr != tc.wantErr || asked != tc.wantAsked {
				t.Fatalf("err=%q asked=%v, want %q asked=%v", gotErr, asked, tc.wantErr, tc.wantAsked)
			}
			var wantRewritten []string
			if tc.wantRewritten {
				wantRewritten = []string{settings}
			}
			if !reflect.DeepEqual(rewritten, wantRewritten) {
				t.Fatalf("rewritten=%v, want %v", rewritten, wantRewritten)
			}
			if !tc.wantRewritten && readFixture(t, settings) != before {
				t.Fatalf("%s changed:\n%s\nwas:\n%s", settings, readFixture(t, settings), before)
			}
			if got := settingsClaudeConfigDir(t, settings); got != valueUnder(home, tc.wantValue) {
				t.Fatalf("%s CLAUDE_CONFIG_DIR=%q, want %q", settings, got, valueUnder(home, tc.wantValue))
			}
			if !tc.install {
				return
			}
			ledger := readVSCodeLedgerFixture(t, inst.managedRoot)
			if len(ledger.Files) != 1 || ledger.Files[0].EnvOwned != tc.wantOwned ||
				tc.wantOwned && ledger.Files[0].EnvValue != valueUnder(home, tc.wantValue) {
				t.Fatalf("ledger=%+v, want owned=%v envValue %q", ledger, tc.wantOwned, valueUnder(home, tc.wantValue))
			}
		})
	}
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// valueUnder is the fixture's account directory for a name ("" none, the
// operator's literal value as written).
func valueUnder(home, name string) string {
	if name == "" || name == "operator" {
		return name
	}
	return filepath.Join(home, name)
}

func settingsClaudeConfigDir(t *testing.T, path string) string {
	t.Helper()
	document, err := decodeJSONCObject([]byte(readFixture(t, path)))
	if err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
	entries, _ := document[vscodeEnvironmentKey].([]any)
	for _, entry := range entries {
		if fields, ok := entry.(map[string]any); ok && fields["name"] == "CLAUDE_CONFIG_DIR" {
			value, _ := fields["value"].(string)
			return value
		}
	}
	return ""
}
