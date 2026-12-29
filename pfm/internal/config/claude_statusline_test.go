package config

import "testing"

// claude.statusLine is a command loaded trimmed; empty, blank and null are unset.
func TestClaudeStatusLine(t *testing.T) {
	line := func(value string) string { return `{"version":2,"claude":{"statusLine":` + value + `}}` }
	testClaudeKey(t, KeyClaudeStatusLine, "statusLine",
		func(c Claude) any { return c.StatusLine }, []claudeKeyRow{
			{"absent", `{"version":2}`, "", SourceDefault, ""},
			{"null", line(`null`), "", SourceDefault, ""},
			{"empty", line(`""`), "", SourceDefault, ""},
			{"blank", line(`"  "`), "", SourceDefault, ""},
			{
				"a command with arguments", line(`"~/.local/bin/quota-statusline --rows 2"`),
				"~/.local/bin/quota-statusline --rows 2", SourceFile, "",
			},
			{"surrounding blanks trimmed", line(`" /opt/bin/status "`), "/opt/bin/status", SourceFile, ""},
			{"NUL byte", line(`"/opt/bin/status\u0000x"`), "", "", "claude.statusLine must not contain NUL"},
			{
				"account value", accountClaude(`"statusLine":"/opt/bin/status"`), "", "",
				"accounts[0].statusLine is machine-wide: set claude.statusLine",
			},
		})
	for _, def := range Keys() {
		if def.Key == KeyClaudeStatusLine && def.Default != nil {
			t.Fatalf("Keys() lists %s default %v, want nil", def.Key, def.Default)
		}
	}
}
