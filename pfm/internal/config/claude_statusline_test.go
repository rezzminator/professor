package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// claude.statusLine loads verbatim at the machine scope, reaches every account through EffectiveClaude,
// and is written back only when set; empty, blank and null are unset, an account value and a NUL byte
// fail the load.
func TestClaudeStatusLine(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(t.TempDir(), FileName)
	for _, tc := range []struct {
		name, content, err, want string
		source                   Source
	}{
		{name: "absent", content: `{"version":2}`, source: SourceDefault},
		{name: "null", content: `{"version":2,"claude":{"statusLine":null}}`, source: SourceDefault},
		{name: "empty", content: `{"version":2,"claude":{"statusLine":""}}`, source: SourceDefault},
		{name: "blank", content: `{"version":2,"claude":{"statusLine":"  "}}`, source: SourceDefault},
		{
			name:    "a command with arguments",
			content: `{"version":2,"claude":{"statusLine":"~/.local/bin/quota-statusline --rows 2"}}`,
			want:    "~/.local/bin/quota-statusline --rows 2", source: SourceFile,
		},
		{
			name:    "surrounding blanks trimmed",
			content: `{"version":2,"claude":{"statusLine":" /opt/bin/status "}}`,
			want:    "/opt/bin/status", source: SourceFile,
		},
		{
			name:    "NUL byte",
			content: `{"version":2,"claude":{"statusLine":"/opt/bin/status\u0000x"}}`,
			err:     "claude.statusLine must not contain NUL",
		},
		{
			name:    "account value",
			content: `{"version":2,"accounts":[{"id":1,"configDir":"~/one","claude":{"statusLine":"/opt/bin/status"}}]}`,
			err:     "accounts[0].statusLine is machine-wide: set claude.statusLine",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(path, []byte(tc.content), 0o600); err != nil {
				t.Fatal(err)
			}
			loaded, err := Load(path, home, nil)
			if tc.err != "" {
				if err == nil || err.Error() != "config "+path+": "+tc.err {
					t.Fatalf("error = %v, want %q", err, "config "+path+": "+tc.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if loaded.Claude.StatusLine != tc.want || loaded.Source(KeyClaudeStatusLine) != tc.source ||
				loaded.EffectiveClaude(1).StatusLine != tc.want {
				t.Fatalf("statusLine=%q source=%q account 1=%q, want %q %q", loaded.Claude.StatusLine,
					loaded.Source(KeyClaudeStatusLine), loaded.EffectiveClaude(1).StatusLine, tc.want, tc.source)
			}
			encoded, err := Marshal(loaded, false)
			if err != nil {
				t.Fatal(err)
			}
			var value struct {
				Claude map[string]any `json:"claude"`
			}
			if err := json.Unmarshal(encoded, &value); err != nil {
				t.Fatal(err)
			}
			got, written := value.Claude["statusLine"]
			if wantWritten := tc.want != ""; written != wantWritten || (written && got != tc.want) {
				t.Fatalf(
					"marshals statusLine=%v (written %v), want %q (written %v)",
					got,
					written,
					tc.want,
					wantWritten,
				)
			}
		})
	}
	for _, def := range Keys() {
		if def.Key == KeyClaudeStatusLine && def.Default != nil {
			t.Fatalf("Keys() lists %s default %v, want nil", def.Key, def.Default)
		}
	}
}
