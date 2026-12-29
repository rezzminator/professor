package installer

import (
	"path/filepath"
	"reflect"
	"testing"
)

func TestClaudeStoreEntries(t *testing.T) {
	home := t.TempDir()
	if got := ClaudeStore(home); got != filepath.Join(home, ".claude") {
		t.Fatalf("store=%q", got)
	}
	dirs := []string{
		"agents",
		"commands",
		"skills",
		"rules",
		"scripts",
		"plugins",
		"themes",
		"projects",
		"file-history",
		"tasks",
		"session-env",
		"plans",
		"paste-cache",
		"shell-snapshots",
		"uploads",
		"downloads",
		"teams",
	}
	files := []string{
		"settings.json",
		"CLAUDE.md",
		"history.jsonl",
		".last-cleanup",
		"gh-pr-status-cache.json",
		"tool-visibility-controller.json",
	}
	var want []StoreEntry
	for _, name := range dirs {
		want = append(want, StoreEntry{Name: name, Dir: true})
	}
	for _, name := range files {
		seed := ""
		if name == "settings.json" || name == "tool-visibility-controller.json" {
			seed = "{}\n"
		}
		want = append(want, StoreEntry{Name: name, Seed: seed})
	}
	if !reflect.DeepEqual(StoreEntries, want) {
		t.Fatalf("entries=%v, want %v", StoreEntries, want)
	}
	accounts := []string{
		".credentials.json",
		".claude.json",
		".claude.json.backup",
		"backups",
		"sessions",
		"daemon",
		"daemon.log",
		"daemon-auth-status.json",
		"daemon-auth-cooldown",
		"jobs",
		"cache",
		"state",
		"mcp-needs-auth-cache.json",
		"telemetry",
		"feedback",
		".last-update-result.json", "stats-cache.json", ".pfm-launches",
	}
	if !reflect.DeepEqual(AccountEntries, accounts) {
		t.Fatalf("accounts=%v", AccountEntries)
	}
	ignored := []string{
		"ide",
		".cc-new-children",
		".cc-pane-children",
		"settings.local.json",
		"debug",
		"daemon.lock",
		"daemon.status.json",
		".claude.json.lock",
		"tmp",
		".oauth_refresh.lock",
		".oauth_refresh.lock.owner",
		"chrome",
		"dev-mods",
		"keybindings.json",
		"hooks",
		"engine-sync.json",
		"workflows",
		"rm-guard",
		"policy-limits.json",
		"policy-limits.signature.json",
		"policy-limits.stamp.json",
		"remote-settings.json",
		"remote-settings.signature.json",
		"remote-settings.synced-at",
	}
	if !reflect.DeepEqual(IgnoredEntries, ignored) {
		t.Fatalf("ignored=%v", IgnoredEntries)
	}
	for _, test := range []struct {
		names []string
		class string
	}{
		{append(dirs, files...), "shared"},
		{accounts, "account"},
		{[]string{"cc-plugin-buddy", "cc-plugin-easel"}, "account"},
		{[]string{"cc-plugin", "scratchpad", "future-entry"}, "unclassified"},
		{ignored, "ignored"},
		{[]string{"example-mcp.log", "two-part_name.v2-mcp.log"}, "ignored"},
		{[]string{
			"-mcp.log", "mcp.log", "examplemcp.log", "example.log", "example-mcp.log.1", "example-mcp.logs",
			"policy-limits.stamp", "remote-settings.other.json",
		}, "unclassified"},
	} {
		for _, name := range test.names {
			t.Run(name, func(t *testing.T) {
				if got := EntryClass(name); got != test.class {
					t.Fatalf("class=%q want=%q", got, test.class)
				}
			})
		}
	}
}
