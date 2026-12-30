package transcript

import (
	"strings"
	"testing"
)

func TestCondensedIsOneLinePerEntry(t *testing.T) {
	long := strings.Repeat("é", TextCap)
	for _, row := range []struct {
		entry Entry
		want  string
	}{
		{Entry{Role: RoleTool, Tool: "bash", Input: "cut\n  the\troses"}, "T bash|cut the roses"},
		{Entry{Role: RoleTool, Tool: "bash", Input: long}, "T bash|" + strings.Repeat("é", ToolInputCap/2)},
		{Entry{Role: RoleAssistant, Text: "cut\nthree"}, "A cut three"},
		{Entry{Role: RoleAssistant, Text: "overloaded", Error: "server_error"}, "E server_error: overloaded"},
		{Entry{Role: RoleUser, Text: long}, "U " + strings.Repeat("é", TextCap/2)},
		{Entry{Role: RoleSummary, Text: "pruned"}, "S pruned"},
		{Entry{Role: "system", Text: "hidden"}, ""},
	} {
		if got := Condensed(row.entry); got != row.want {
			t.Errorf("Condensed(%+v) = %q, want %q", row.entry, got, row.want)
		}
	}
	if got := Truncate("aé", 2); got != "a" {
		t.Errorf("Truncate cut a rune: %q", got)
	}
}
