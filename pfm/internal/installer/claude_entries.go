package installer

import (
	"strings"

	"github.com/rezzminator/professor/pfm/internal/gather"
)

// StoreEntry is one shared entry linked from every Claude account.
type StoreEntry struct {
	Name string
	Dir  bool
	Seed string
}

var StoreEntries = []StoreEntry{
	{Name: "agents", Dir: true},
	{Name: "commands", Dir: true},
	{Name: "skills", Dir: true},
	{Name: globalRulesRegistry, Dir: true},
	{Name: globalScriptsRegistry, Dir: true},
	{Name: "plugins", Dir: true},
	{Name: "themes", Dir: true},
	{Name: "projects", Dir: true},
	{Name: "file-history", Dir: true},
	{Name: "tasks", Dir: true},
	{Name: "session-env", Dir: true},
	{Name: "plans", Dir: true},
	{Name: "paste-cache", Dir: true},
	{Name: "shell-snapshots", Dir: true},
	{Name: "uploads", Dir: true},
	{Name: "downloads", Dir: true},
	{Name: "teams", Dir: true},
	{Name: claudeSettingsName, Seed: "{}\n"},
	{Name: "CLAUDE.md"},
	{Name: "history.jsonl"},
	{Name: ".last-cleanup"},
	{Name: "gh-pr-status-cache.json"},
	// The professor plugin's tool-visibility scope file; a missing file is no rule, so an
	// install without one seeds the empty object, never an empty file, which is not valid JSON.
	{Name: "tool-visibility-controller.json", Seed: "{}\n"},
}

var AccountEntries = []string{
	".credentials.json", ".claude.json", ".claude.json.backup", "backups",
	"sessions", "daemon", "daemon.log", "daemon-auth-status.json",
	"daemon-auth-cooldown", "jobs", "cache", "state", "mcp-needs-auth-cache.json",
	"telemetry", "feedback", ".last-update-result.json", "stats-cache.json", gather.AccountLaunchClaimsName,
}

// IgnoredEntries are neither shared nor per-account identity: IDE locks, pfm's
// pane bookkeeping, a project settings name, Claude Code's own runtime scratch
// (debug logs, the daemon's lock and status, the state file's write lock, the
// OAuth refresh lock and its owner record, temp files) and the native runtime
// and user customization paths it keeps in place (chrome, dev-mods,
// keybindings, workflows: the Workflow tool's saved scripts; rm-guard: the stand-in rm it puts first on
// its shell commands' PATH), and engine-sync's machine policy
// (engine-sync.json), which pfm install renders into the store itself and no
// account directory carries: engine-sync reads it from $HOME/.claude whatever
// CLAUDE_CONFIG_DIR says. Also the signed caches Claude Code keeps for an
// organization's policy limits and remote managed settings.
var IgnoredEntries = []string{
	"ide", ".cc-new-children", ".cc-pane-children", claudeLocalSettingsName,
	"debug", "daemon.lock", "daemon.status.json", ".claude.json.lock", "tmp",
	".oauth_refresh.lock", ".oauth_refresh.lock.owner",
	"chrome", "dev-mods", "keybindings.json", "hooks", "engine-sync.json", "workflows", "rm-guard",
	"policy-limits.json", "policy-limits.signature.json", "policy-limits.stamp.json",
	"remote-settings.json", "remote-settings.signature.json", "remote-settings.synced-at",
}

// builtinPluginPrefix heads the data directory of a plugin built into Claude
// Code, written into the config dir it runs in: cc-plugin-buddy holds
// buddies.json, keyed by account id. Per account, matched by prefix.
const builtinPluginPrefix = "cc-plugin-"

// mcpLogSuffix ends an MCP server's log in the config dir, {server}-mcp.log,
// ignored for any non-empty server name.
const mcpLogSuffix = "-mcp.log"

// EntryClass classifies a top-level Claude entry.
func EntryClass(name string) string {
	for _, entry := range StoreEntries {
		if name == entry.Name {
			return "shared"
		}
	}
	for _, entry := range AccountEntries {
		if name == entry {
			return "account"
		}
	}
	if strings.HasPrefix(name, builtinPluginPrefix) {
		return "account"
	}
	for _, entry := range IgnoredEntries {
		if name == entry {
			return "ignored"
		}
	}
	if server, isLog := strings.CutSuffix(name, mcpLogSuffix); isLog && server != "" {
		return "ignored"
	}
	return "unclassified"
}
