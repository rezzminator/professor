// Package config owns pfm's versioned configuration, pfm.config.json: the machine file every key may
// set and, at a managed root, a project's, which sets only the scope keys (scope.go).
//
// projects.go: projects.searchDirs, the extra directories pfm install searches for adopted projects.
// name_sync.go: nameSync.interval, the window-name convergence schedule.
// herdr.go: herdr.keys, the user's Herdr keymap pfm install merges over its own.
// herdr_settings.go: herdr.settings, Herdr config.toml values pfm install adds where the file lacks them; the herdr block's marshal and `pfm config show` lines.
// claude_settings.go: claude.settings layering, the machine's under an account's accounts[].claude.settings.
// claude_statusline.go: claude.statusLine, the command a launch's status line runs instead of pfm's own.
// scope_unread.go: the keys a file sets that its scope never reads, retired or machine-only.
// runtime_reload.go: Runtime.Reload, the machine file read again for a long-lived process.
// plugin_rename.go: a renamed plugin's claude.plugins entries and variables, rewritten in the machine file by install.
// plugin_rename_plan.go: the one plan of which claude.plugins entry a rename keeps, renames or drops, shared by the file migration and the install plan.
// doctor_agent_tools.go: doctor.agentTools, the tools agent chats run that pfm doctor checks on a chat's PATH.
// links.go: links and self, the SSH links to other machines' pfm and this machine's name on its own rows.
// plugin_defaults.go: a default plugin added once to an explicit claude.plugins in the machine file by install.
// statusline.go: statusline.sources, the commands the status-line source daemon runs, and its built-in sources' names.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

const (
	Version        = 2
	FileName       = "pfm.config.json"
	DefaultMCPPort = 18377
)

const (
	jsonKeyEnabled  = "enabled"
	engineKeyBinary = "binary"
	engineKeyYolo   = "yolo"
	jsonKeyPort     = "port"
	// defaultAskEffort is the reasoning effort every engine's ask defaults
	// carry until an operator sets one.
	defaultAskEffort = "low"
	// defaultAskEngine is ask.engine's value when the key is absent.
	defaultAskEngine = pfmengine.Codex
)

type Source string

const (
	SourceDefault Source = "default"
	SourceFile    Source = "file"
)

const (
	PermissionBypass = "bypass"
	PermissionPrompt = "prompted"
	// PermissionAuto starts a chat in auto mode (the permission classifier)
	// with bypass reachable through shift+tab.
	PermissionAuto = "auto"

	// claude.systemPrompt values: which system prompt every managed Claude
	// launch carries. Production leaves the CLI's own prompt untouched; lean
	// selects its built-in minimal prompt (CLAUDE_CODE_SIMPLE_SYSTEM_PROMPT=1);
	// professor injects the staged professor prompt via --system-prompt-file.
	SystemPromptProduction = "production"
	SystemPromptLean       = "lean"
	SystemPromptProfessor  = "professor"
)

// Account is one Claude account. ConfigDir is the directory handed to Claude at launch.
type Account struct {
	ID        int
	ConfigDir string
	Emoji     string
	Claude    *ClaudePrefs
	Codex     *CodexPrefs
}

// AccountSkip is a numeric ~/.cc directory discovery inspected and rejected
// as an account. Keeping skips in the materialized runtime config lets visible
// consumers explain why a directory was omitted without fabricating an
// account or retrying a known absence forever.
type AccountSkip struct {
	ID        int
	ConfigDir string
	Reason    string
}

type ClaudePrefs struct {
	PermissionMode        string
	Binary, Theme         string
	RequireManagedCleanup bool
	// SystemPrompt is one of the SystemPrompt* values. Defaults and Load
	// resolve an unset or null claude.systemPrompt to SystemPromptProfessor;
	// a hand-built zero value means SystemPromptProduction.
	SystemPrompt string
	// SystemPromptDefault is true while SystemPrompt is the shipped default:
	// neither the machine file nor the account set claude.systemPrompt.
	// claudelaunch.PromptMode drops a default professor to production on a
	// host with no Professor clone recorded; an explicit one stays.
	SystemPromptDefault bool
	// Cache1H is the main chat's starting prompt-cache TTL: true hands 1h,
	// false 5m, to the cache-live-control plugin as CACHE_LIVE_CONTROL_MAIN_TTL
	// in the launch's process environment; the plugin owns the TTL from then on,
	// and sub-agents are the plugin's (and their frontmatter's) to decide.
	// Defaults true — see decodeClaudePrefs and defaultsWithMCPServers.
	Cache1H bool
	// RemoteControl starts interactive Claude sessions with Remote Control requested.
	// Claude still enforces its login and endpoint eligibility. Defaults true.
	RemoteControl bool
	// PluginCheckoutRoot is claude.pluginCheckoutRoot, an absolute path; empty
	// when unset, and a checkout install (PluginsFromCheckout) then reads the
	// source clone's plugins/. Machine-wide: an account may not set it.
	PluginCheckoutRoot string
	// PluginSource is claude.pluginSource, PluginSourceRelease when unset.
	// Machine-wide: an account may not set it. Read it through PluginsFromCheckout.
	PluginSource string
	// CostLedger is claude.costLedger: the machine-wide per-call cost ledger switch.
	CostLedger bool
	// GptAgents is claude.gptAgents: the machine-wide switch declaring the engine-sync
	// capability gpt-agents (engine-sync installs only agents that require it). Off by
	// default; no agent requires it today.
	GptAgents bool
	// Plugins is claude.plugins: the Claude Code plugins pfm install ensures.
	// Machine-wide: an account may not set it.
	Plugins []ClaudePlugin
	// Env is claude.env: environment variables pfm install writes into the
	// primary seat's settings.json env, owning only those names; nil when
	// unset. Machine-wide: an account may not set it.
	Env map[string]string
	// Settings is claude.settings: a Claude settings object laid over every Claude launch's
	// --settings (scope.go); nil when unset. An account's is its own overlay, which EffectiveClaude
	// lays over the machine's (claude_settings.go).
	Settings map[string]any
	// StatusLine is claude.statusLine: the command the launch's statusLine runs instead of pfm's
	// own, kept verbatim; empty when unset. Machine-wide: an account may not set it.
	StatusLine string
}

// Claude is retained as an alias for callers that used the v1 public shape.
type Claude = ClaudePrefs

type CodexPrefs struct {
	Yolo   bool
	Binary string
}

// Codex is retained as an alias for callers that used the v1 public shape.
type Codex = CodexPrefs

// CodexAccount is one independently authenticated Codex home. Prefs overrides
// the top-level Codex posture for this account only.
type CodexAccount struct {
	ID    int
	Home  string
	Emoji string
	Prefs *CodexPrefs
}

// EngineCounts is the materialized engine roster summary every surface uses.
// OpenCodePrefs is OpenCode's launch posture. There is one fleet-wide
// OpenCode home (its data lives under ~/.local/share/opencode), so unlike
// Codex there are no per-account overrides to resolve.
type OpenCodePrefs struct {
	Binary string
}

// OpenCode is retained as an alias for callers that used the public shape.
type OpenCode = OpenCodePrefs

// OpenCodeAccount is the implicit single OpenCode seat. It exists only when
// OpenCode's session store is present at load time.
type OpenCodeAccount struct {
	ID   int
	Home string
}

type EngineCounts map[pfmengine.ID]int

type MCPServer struct {
	Enabled bool
}

type MCPHTTP struct {
	Port int
}

type MCPConfig struct {
	Servers      map[string]MCPServer
	OtherServers map[string]json.RawMessage
	HTTP         MCPHTTP
	ThirdParty   map[string]json.RawMessage
}

type EnginePrefs struct {
	Model  string
	Effort string
}

type AskConfig struct {
	Engine pfmengine.ID
	Prefs  map[pfmengine.ID]EnginePrefs
}

func (config AskConfig) PrefsFor(id pfmengine.ID) EnginePrefs {
	return config.Prefs[id]
}

// Config is the fully materialized configuration. Sources records whether
// each effective value came from the machine file or from a default.
type Config struct {
	Chat ChatConfig
	// Herdr is the herdr block (herdr.go).
	Herdr      Herdr
	LinkConfig // links and self (links.go)
	// SeedContent carries the validated seed bytes into installation.
	SeedContent      []byte `json:"-"`
	Version          int
	InputVersion     int
	Theme            string
	State            State
	Accounts         []Account
	AccountSkips     []AccountSkip
	CodexAccounts    []CodexAccount
	OpenCodeAccounts []OpenCodeAccount
	Claude           Claude
	Codex            Codex
	OpenCode         OpenCode
	Tmux             Tmux
	NameSync         NameSync
	Statusline       Statusline
	Doctor           Doctor
	Projects         Projects
	Log              Log
	MCPServers       map[string]MCPServer
	MCP              MCPConfig
	Ask              AskConfig

	// InstallPing is installPing, true when unset: false turns off both of pfm's install pings
	// (internal/installping). Machine-only: a project file's installPing is warned about, never read.
	InstallPing bool

	// Envs and HarnessPrompt are the machine file's envs and harnessPrompt (scope.go), nil when unset.
	Envs          map[string]string
	HarnessPrompt *HarnessPrompt
	// Retired is each retired key the file sets, accepted and never read (scope_unread.go).
	Retired []RetiredKey

	Path    string
	Exists  bool
	Sources map[string]Source
}

func productionMCPServers() map[string]MCPServer {
	return map[string]MCPServer{
		"chat": {Enabled: false},
	}
}

type State struct {
	DB      string
	CacheDB string
}

type rawState struct {
	DB      *string `json:"db,omitempty"`
	CacheDB *string `json:"cacheDb,omitempty"`
}

type rawConfig struct {
	Chat     *rawChat      `json:"chat,omitempty"`
	Version  *int          `json:"version"`
	Theme    *string       `json:"theme,omitempty"`
	State    *rawState     `json:"state,omitempty"`
	Accounts *[]rawAccount `json:"accounts,omitempty"`
	Claude   *rawClaude    `json:"claude,omitempty"`
	Codex    *rawCodex     `json:"codex,omitempty"`
	OpenCode *rawOpenCode  `json:"opencode,omitempty"`
	Tmux     *rawTmux      `json:"tmux,omitempty"`
	NameSync *rawNameSync  `json:"nameSync,omitempty"`
	// Statusline is the statusline block (statusline.go).
	Statusline *rawStatusline `json:"statusline,omitempty"`
	Doctor     *rawDoctor     `json:"doctor,omitempty"`
	Projects   *rawProjects   `json:"projects,omitempty"`
	MCP        *rawMCP        `json:"mcp,omitempty"`
	Log        *rawLog        `json:"log,omitempty"`
	Ask        *rawAsk        `json:"ask,omitempty"`
	Herdr      *rawHerdr      `json:"herdr,omitempty"`
	rawLinkKeys
	// InstallPing is installPing, held raw so a non-boolean is refused with its value.
	InstallPing json.RawMessage `json:"installPing,omitempty"`
	// Envs and HarnessPrompt are scope keys (scope.go), read at both scopes.
	Envs          json.RawMessage   `json:"envs,omitempty"`
	HarnessPrompt *rawHarnessPrompt `json:"harnessPrompt,omitempty"`
	// RetiredExtensions accepts the block the previous release wrote for an enabled extension; it
	// is never read or written.
	RetiredExtensions json.RawMessage `json:"extensions,omitempty"`
}

type rawTmux struct {
	Titles *rawTmuxTitles `json:"titles,omitempty"`
}

type rawTmuxTitles struct {
	Enabled *bool `json:"enabled,omitempty"`
}

type rawAccount struct {
	ID        int        `json:"id"`
	ConfigDir string     `json:"configDir"`
	Emoji     string     `json:"emoji,omitempty"`
	Claude    *rawClaude `json:"claude,omitempty"`
	Codex     *rawCodex  `json:"codex,omitempty"`
}

type rawClaude struct {
	PermissionMode        *string `json:"permissionMode,omitempty"`
	RequireManagedCleanup *bool   `json:"requireManagedCleanup,omitempty"`
	Binary                *string `json:"binary,omitempty"`
	Theme                 *string `json:"theme,omitempty"`
	Cache1H               *bool   `json:"cache1h,omitempty"`
	RemoteControl         *bool   `json:"remoteControl,omitempty"`
	SystemPrompt          *string `json:"systemPrompt,omitempty"`
	// RetiredCompactNudge and RetiredSubagentStatuslineTrace accept old config files; they are
	// never read or written.
	RetiredCompactNudge            json.RawMessage `json:"compactNudge,omitempty"`
	RetiredSubagentStatuslineTrace json.RawMessage `json:"subagentStatuslineTrace,omitempty"`
	// The retired launch keys (scope_unread.go retiredClaudeKeys): accepted, never read.
	RetiredWebSearchesPerSession  json.RawMessage `json:"webSearchesPerSession,omitempty"`
	RetiredAutoCompactWindow      json.RawMessage `json:"autoCompactWindow,omitempty"`
	RetiredHelperModel            json.RawMessage `json:"helperModel,omitempty"`
	RetiredTmuxTruecolor          json.RawMessage `json:"tmuxTruecolor,omitempty"`
	RetiredCleanupPeriodDays      json.RawMessage `json:"cleanupPeriodDays,omitempty"`
	RetiredNativeCursor           json.RawMessage `json:"nativeCursor,omitempty"`
	RetiredMaxSubagentSpawnDepth  json.RawMessage `json:"maxSubagentSpawnDepth,omitempty"`
	RetiredMaxConcurrentSubagents json.RawMessage `json:"maxConcurrentSubagents,omitempty"`
	PluginCheckoutRoot            *string         `json:"pluginCheckoutRoot,omitempty"`
	PluginSource                  *string         `json:"pluginSource,omitempty"`
	CostLedger                    *bool           `json:"costLedger,omitempty"`
	GptAgents                     *bool           `json:"gptAgents,omitempty"`
	StatusLine                    *string         `json:"statusLine,omitempty"`
	// Settings is claude.settings, a scope key (scope.go).
	Settings json.RawMessage `json:"settings,omitempty"`
	// Plugins is claude.plugins; each entry is decoded by decodeClaudePlugins.
	Plugins *[]json.RawMessage `json:"plugins,omitempty"`
	// Env is claude.env; DecodeEnv validates each name and value.
	Env json.RawMessage `json:"env,omitempty"`
}

type rawOpenCode struct {
	Binary *string `json:"binary,omitempty"`
}

type rawCodex struct {
	Yolo   *bool           `json:"yolo,omitempty"`
	Binary *string         `json:"binary,omitempty"`
	Homes  *[]rawCodexHome `json:"homes,omitempty"`
}

type rawCodexHome struct {
	ID    int            `json:"id"`
	Home  string         `json:"home"`
	Emoji string         `json:"emoji,omitempty"`
	Prefs *rawCodexPrefs `json:"prefs,omitempty"`
}

type rawCodexPrefs struct {
	Yolo   *bool   `json:"yolo,omitempty"`
	Binary *string `json:"binary,omitempty"`
}

type rawMCP struct {
	ThirdParty map[string]json.RawMessage `json:"thirdParty,omitempty"`
	Servers    map[string]json.RawMessage `json:"servers,omitempty"`
	HTTP       *rawMCPHTTP                `json:"http,omitempty"`
}

type rawMCPServer struct {
	Enabled *bool `json:"enabled,omitempty"`
}

type rawMCPHTTP struct {
	Port int `json:"port"`
}

type rawAsk struct {
	Engine *string
	Prefs  map[pfmengine.ID]rawEngine
}

type rawEngine struct {
	Model  *string `json:"model,omitempty"`
	Effort *string `json:"effort,omitempty"`
}

func (raw *rawAsk) UnmarshalJSON(content []byte) error {
	var values map[string]json.RawMessage
	if err := json.Unmarshal(content, &values); err != nil {
		return err
	}
	raw.Prefs = make(map[pfmengine.ID]rawEngine)
	for key, value := range values {
		if key == "engine" {
			var selected string
			if err := json.Unmarshal(value, &selected); err != nil {
				return fmt.Errorf("ask.engine: %w", err)
			}
			raw.Engine = &selected
			continue
		}
		id, err := pfmengine.Parse(key)
		if err != nil {
			return fmt.Errorf("ask.%s: %w", key, err)
		}
		var prefs rawEngine
		if err := DecodeStrict(value, &prefs, multipleJSONValues); err != nil {
			return fmt.Errorf("ask.%s: %w", key, err)
		}
		raw.Prefs[id] = prefs
	}
	return nil
}

// Defaults returns today's effective behavior over the supplied discovery
// roots. The roots are preserved byte-for-byte as discovery inputs; only the
// corresponding launch directory is derived.
func Defaults(home string, projectRoots []string, codexHomes ...string) Config {
	return defaultsWithMCPServers(home, projectRoots, productionMCPServers(), codexHomes...)
}

func engineConfigKey(id pfmengine.ID, field string) string {
	return pfmengine.MustLookup(id).LongName + "." + field
}

func defaultsWithMCPServers(
	home string,
	projectRoots []string,
	registered map[string]MCPServer,
	codexHomes ...string,
) Config {
	accounts := make([]Account, 0, len(projectRoots))
	var accountSkips []AccountSkip
	if len(projectRoots) == 0 ||
		(len(projectRoots) == 1 && projectRoots[0] == filepath.Join(home, ".claude", "projects")) {
		accounts = append(accounts, Account{ID: 1, ConfigDir: DefaultAccountDir(home, 1), Emoji: DefaultEmoji(1)})
		discovered, skips := discoverAccounts(home)
		accounts, accountSkips = append(accounts, discovered...), skips
	} else {
		for index, projectRoot := range projectRoots {
			accounts = append(
				accounts,
				Account{
					ID:        index + 1,
					ConfigDir: filepath.Clean(filepath.Dir(projectRoot)),
					Emoji:     DefaultEmoji(index + 1),
				},
			)
		}
	}
	codexHome := pfmengine.MustLookup(pfmengine.Codex).DefaultRoots(home)[0]
	if len(codexHomes) != 0 && strings.TrimSpace(codexHomes[0]) != "" {
		codexHome = filepath.Clean(codexHomes[0])
	}
	var codexAccounts []CodexAccount
	codexValid, codexErr := hasValidCodexCredentials(codexHome)
	if codexErr != nil {
		accountSkips = append(accountSkips, AccountSkip{
			ConfigDir: codexHome, Reason: fmt.Sprintf("codex discovery failed: %v", codexErr),
		})
	} else if codexValid {
		codexAccounts = []CodexAccount{{ID: 1, Home: codexHome, Emoji: DefaultEmoji(1)}}
	}
	var openCodeAccounts []OpenCodeAccount
	openCodeHome := openCodeAccountHome(home)
	if exists, openCodeErr := openCodeStoreExists(openCodeHome); openCodeErr != nil {
		accountSkips = append(accountSkips, AccountSkip{
			ConfigDir: openCodeHome,
			Reason:    fmt.Sprintf("OpenCode discovery failed: %v", openCodeErr),
		})
	} else if exists {
		openCodeAccounts = []OpenCodeAccount{{ID: 1, Home: openCodeHome}}
	}
	sources := map[string]Source{
		keyVersion:      SourceDefault,
		keyTheme:        SourceDefault,
		keyStateDB:      SourceDefault,
		keyStateCacheDB: SourceDefault,
		"accounts":      SourceDefault,
		engineConfigKey(pfmengine.Claude, "permissionMode"):  SourceDefault,
		engineConfigKey(pfmengine.Claude, engineKeyBinary):   SourceDefault,
		engineConfigKey(pfmengine.Claude, keyTheme):          SourceDefault,
		engineConfigKey(pfmengine.Claude, "cache1h"):         SourceDefault,
		engineConfigKey(pfmengine.Claude, "remoteControl"):   SourceDefault,
		"claude.requireManagedCleanup":                       SourceDefault,
		KeyClaudePluginCheckoutRoot:                          SourceDefault,
		KeyClaudePluginSource:                                SourceDefault,
		KeyClaudePlugins:                                     SourceDefault,
		KeyClaudeCostLedger:                                  SourceDefault,
		KeyClaudeGptAgents:                                   SourceDefault,
		KeyClaudeStatusLine:                                  SourceDefault,
		KeyClaudeSettings:                                    SourceDefault,
		KeyInstallPing:                                       SourceDefault,
		KeyEnvs:                                              SourceDefault,
		KeyHarnessPrompt:                                     SourceDefault,
		engineConfigKey(pfmengine.Codex, engineKeyYolo):      SourceDefault,
		engineConfigKey(pfmengine.Codex, engineKeyBinary):    SourceDefault,
		engineConfigKey(pfmengine.Codex, "homes"):            SourceDefault,
		engineConfigKey(pfmengine.OpenCode, engineKeyBinary): SourceDefault,
		"mcp.http.port":                                      SourceDefault,
		"ask.engine":                                         SourceDefault,
		"chat.backend":                                       SourceDefault,
		"chat.herdrTabStatus":                                SourceDefault,
		"chat.router":                                        SourceDefault,
		"chat.crosschat_bin":                                 SourceDefault,
		KeyHerdrKeys:                                         SourceDefault,
		KeyHerdrSettings:                                     SourceDefault,
		"tmux.titles.enabled":                                SourceDefault,
		"nameSync.interval":                                  SourceDefault,
		keyDoctorIgnoreWarnings:                              SourceDefault,
		keyDoctorAcceptedMCP:                                 SourceDefault,
	}
	for _, id := range pfmengine.All() {
		name := pfmengine.MustLookup(id).LongName
		sources["ask."+name+".model"] = SourceDefault
		sources["ask."+name+".effort"] = SourceDefault
	}
	servers := make(map[string]MCPServer, len(registered))
	for name, server := range registered {
		servers[name] = server
		sources["mcp.servers."+name+".enabled"] = SourceDefault
	}
	return Config{
		Chat:             defaultChatConfig(),
		Version:          Version,
		InputVersion:     Version,
		Theme:            "default",
		InstallPing:      true,
		State:            State{DB: paths.DefaultStateDB(home), CacheDB: paths.DefaultCacheDB(home)},
		Accounts:         accounts,
		AccountSkips:     accountSkips,
		CodexAccounts:    codexAccounts,
		OpenCodeAccounts: openCodeAccounts,
		Claude: Claude{
			PermissionMode:        PermissionBypass,
			Binary:                pfmengine.MustLookup(pfmengine.Claude).Binary,
			RequireManagedCleanup: true,
			SystemPrompt:          SystemPromptProfessor,
			SystemPromptDefault:   true,
			Cache1H:               true,
			RemoteControl:         true,
			CostLedger:            true,
			Plugins:               DefaultClaudePlugins(),
			PluginSource:          PluginSourceRelease,
		},
		Codex:      Codex{Yolo: true, Binary: pfmengine.MustLookup(pfmengine.Codex).Binary},
		OpenCode:   OpenCode{Binary: pfmengine.MustLookup(pfmengine.OpenCode).Binary},
		Tmux:       Tmux{Titles: DefaultTmuxTitles()},
		NameSync:   DefaultNameSync(),
		Log:        DefaultLog(),
		MCPServers: servers,
		MCP:        MCPConfig{Servers: cloneMCPServers(servers), HTTP: MCPHTTP{Port: DefaultMCPPort}},
		Ask: AskConfig{
			Engine: defaultAskEngine,
			Prefs: map[pfmengine.ID]EnginePrefs{
				pfmengine.Codex:    {Model: defaultAskLunaModel, Effort: defaultAskEffort},
				pfmengine.OpenCode: {Model: defaultAskLunaModel, Effort: defaultAskEffort},
				pfmengine.Claude:   {Model: "claude-haiku-4-5", Effort: defaultAskEffort},
			},
		},
		Sources: sources,
	}
}

func cloneMCPServers(values map[string]MCPServer) map[string]MCPServer {
	cloned := make(map[string]MCPServer, len(values))
	for name, server := range values {
		cloned[name] = server
	}
	return cloned
}

// DefaultEmoji is the config-owned conventional badge for an account id.
// Consumers with an explicit roster must still fail closed when an id is
// absent from that roster instead of treating this convention as discovery.
func DefaultEmoji(id int) string {
	switch id {
	case 1:
		return "🥇"
	case 2:
		return "🥈"
	case 3:
		return "🥉"
	case 4:
		return "🍀"
	default:
		return "·"
	}
}

// DefaultAccountDir is the config-owned conventional directory for a numeric
// account. Consumers must not reconstruct this filesystem policy.
func DefaultAccountDir(home string, id int) string {
	return filepath.Join(home, ".cc", strconv.Itoa(id))
}

// DisplayAccountDir names a conventional account without exposing a full home
// path, while preserving custom configured directories verbatim.
func DisplayAccountDir(home string, id int, configDir string) string {
	clean := filepath.Clean(configDir)
	if clean == filepath.Clean(DefaultAccountDir(home, id)) {
		return filepath.Join(".cc", strconv.Itoa(id))
	}
	if clean == filepath.Join(filepath.Clean(home), ".cc") {
		return ".cc"
	}
	return fmt.Sprintf("account %d", id)
}

func discoverAccounts(home string) ([]Account, []AccountSkip) {
	root := filepath.Join(home, ".cc")
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, []AccountSkip{{ConfigDir: root, Reason: fmt.Sprintf("discovery failed: %v", err)}}
	}
	type candidate struct {
		id   int
		path string
	}
	candidates := make([]candidate, 0, len(entries))
	for _, entry := range entries {
		id, parseErr := strconv.Atoi(entry.Name())
		if parseErr != nil || id < 2 {
			continue
		}
		configDir := filepath.Join(root, entry.Name())
		candidates = append(candidates, candidate{id: id, path: configDir})
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].id < candidates[j].id })
	accounts := make([]Account, 0, len(candidates))
	skips := make([]AccountSkip, 0)
	for _, candidate := range candidates {
		if !hasAccountCredentials(candidate.path) {
			skips = append(skips, AccountSkip{
				ID: candidate.id, ConfigDir: candidate.path, Reason: "no valid credentials",
			})
			continue
		}
		accounts = append(accounts, Account{
			ID: candidate.id, ConfigDir: candidate.path,
			Emoji: DefaultEmoji(candidate.id),
		})
	}
	return accounts, skips
}

// hasAccountCredentials is false only for an absent file or one with no access
// token: an unreadable or torn one (mid OAuth rotation) keeps its account.
func hasAccountCredentials(configDir string) bool {
	body, err := os.ReadFile(filepath.Join(configDir, ".credentials.json"))
	if err != nil {
		return !errors.Is(err, os.ErrNotExist)
	}
	var marker struct {
		OAuth struct {
			AccessToken string `json:"accessToken"`
		} `json:"claudeAiOauth"`
	}
	return json.Unmarshal(body, &marker) != nil || strings.TrimSpace(marker.OAuth.AccessToken) != ""
}

func skipsOutsideDir(skips []AccountSkip, root string) []AccountSkip {
	filtered := make([]AccountSkip, 0, len(skips))
	for _, skip := range skips {
		relative, err := filepath.Rel(root, skip.ConfigDir)
		inside := err == nil && relative != ".." &&
			!strings.HasPrefix(relative, ".."+string(os.PathSeparator))
		if !inside {
			filtered = append(filtered, skip)
		}
	}
	return filtered
}

// Load reads a machine config over defaults. An absent file returns defaults;
// an unusable marker returns defaults and its error, and present-file errors carry the path.
func Load(path, home string, projectRoots []string, codexHomes ...string) (Config, error) {
	return loadWithMCPServers(path, home, projectRoots, productionMCPServers(), codexHomes...)
}

func loadWithMCPServers(
	path, home string,
	projectRoots []string,
	registered map[string]MCPServer,
	codexHomes ...string,
) (Config, error) {
	result := defaultsWithMCPServers(home, projectRoots, registered, codexHomes...)
	if path == "" {
		var err error
		path, err = ResolvePath(home)
		if err != nil {
			if configOverridden(paths.OSEnv{}) {
				return Config{}, err
			}
			return result, configMarkerError(err)
		}
	} else if !filepath.IsAbs(path) {
		absolute, err := filepath.Abs(path)
		if err != nil {
			return Config{}, fmt.Errorf("resolve config path %q: %w", path, err)
		}
		path = absolute
	}
	result.Path = filepath.Clean(path)

	content, err := os.ReadFile(result.Path)
	if errors.Is(err, os.ErrNotExist) {
		return result, nil
	}
	if err != nil {
		return Config{}, fmt.Errorf("read config %s: %w", result.Path, err)
	}
	result.Exists = true

	raw, err := decodeVersioned(result.Path, content)
	if err != nil {
		return Config{}, err
	}
	if raw.Version != nil { // an absent version reads as the current one, its source left default
		result.Sources[keyVersion] = SourceFile
		result.InputVersion = *raw.Version
	}
	// Version 1 is accepted as a compatibility input, but callers always see
	// the current materialized schema version.
	result.Version = Version
	if raw.Theme != nil {
		if strings.TrimSpace(*raw.Theme) == "" {
			return Config{}, fmt.Errorf("config %s: theme must be non-empty", result.Path)
		}
		result.Theme = *raw.Theme
		result.Sources[keyTheme] = SourceFile
	}

	if err := applyStateKeys(&result, raw.State, home); err != nil {
		return Config{}, err
	}

	// The top-level claude posture resolves before accounts so an unset
	// per-account cache1h can inherit the FILE-resolved default (not the
	// pre-file default) below — cache1h has no empty-value sentinel the way
	// PermissionMode/Binary do, so "unset at this account" is decided here,
	// once, instead of guessed from a materialized zero value later.
	if raw.Claude != nil {
		name := pfmengine.MustLookup(pfmengine.Claude).LongName
		prefs, err := decodeClaudePrefs(*raw.Claude, result.Path, name, -1)
		if err != nil {
			return Config{}, err
		}
		if raw.Claude.PermissionMode != nil {
			result.Sources[engineConfigKey(pfmengine.Claude, "permissionMode")] = SourceFile
			result.Claude.PermissionMode = prefs.PermissionMode
		}
		if raw.Claude.Binary != nil {
			result.Sources[engineConfigKey(pfmengine.Claude, engineKeyBinary)] = SourceFile
			result.Claude.Binary = prefs.Binary
		}
		if raw.Claude.Cache1H != nil {
			result.Sources[engineConfigKey(pfmengine.Claude, "cache1h")] = SourceFile
			result.Claude.Cache1H = prefs.Cache1H
		}
		applyClaudeLaunchPrefs(&result.Claude, *raw.Claude, result.Sources, name, -1)
		if err := applyTheme(&result.Claude, raw.Claude.Theme, name, -1, result.Sources); err != nil {
			return Config{}, fmt.Errorf("config %s: %w", result.Path, err)
		}
		applyRemoteControl(&result.Claude, raw.Claude.RemoteControl, true, result.Sources, -1)
		if raw.Claude.SystemPrompt != nil {
			result.Claude.SystemPrompt = prefs.SystemPrompt
			result.Claude.SystemPromptDefault = false
			result.Sources[engineConfigKey(pfmengine.Claude, "systemPrompt")] = SourceFile
		}
		if err := applyClaudeMachinePrefs(&result.Claude, *raw.Claude, home, result.Path, result.Sources); err != nil {
			return Config{}, err
		}
	}
	if err := applyScope(&result, raw); err != nil {
		return Config{}, err
	}
	if err := applyHerdr(&result, raw.Herdr); err != nil {
		return Config{}, err
	}
	if raw.Accounts != nil {
		accounts, err := validateAccounts(*raw.Accounts, home)
		if err != nil {
			return Config{}, fmt.Errorf("config %s: accounts: %w", result.Path, err)
		}
		result.Accounts = accounts
		// An explicit Claude roster is authoritative. Diagnostics from default
		// ~/.cc discovery must not re-enter observers as phantom skipped
		// accounts; unrelated discovery failures remain visible.
		result.AccountSkips = skipsOutsideDir(result.AccountSkips, filepath.Join(home, ".cc"))
		result.Sources["accounts"] = SourceFile
		for index, value := range *raw.Accounts {
			if value.Emoji != "" {
				result.Accounts[index].Emoji = value.Emoji
				result.Sources[fmt.Sprintf("accounts[%d].emoji", index)] = SourceFile
			}
			if value.Claude != nil {
				prefs, err := decodeClaudePrefs(*value.Claude, result.Path, "accounts", index)
				if err != nil {
					return Config{}, err
				}
				copyClaudeLaunchPrefs(&prefs, result.Claude)
				applyClaudeLaunchPrefs(&prefs, *value.Claude, result.Sources, "accounts", index)
				if value.Claude.Cache1H == nil {
					// No account-level override: inherit the already-resolved
					// top-level value rather than the type's false zero value,
					// so EffectiveClaude can apply Cache1H unconditionally
					// (like EffectiveCodex does for Yolo) without silently
					// forcing 1h caching off for an account that only touched
					// permissionMode or binary.
					prefs.Cache1H = result.Claude.Cache1H
				} else {
					result.Sources[fmt.Sprintf("accounts[%d].claude.cache1h", index)] = SourceFile
				}
				if err := applyTheme(&prefs, value.Claude.Theme, "accounts", index, result.Sources); err != nil {
					return Config{}, fmt.Errorf("config %s: %w", result.Path, err)
				}
				applyRemoteControl(
					&prefs,
					value.Claude.RemoteControl,
					result.Claude.RemoteControl,
					result.Sources,
					index,
				)
				result.Accounts[index].Claude = &prefs
			}
			if value.Codex != nil {
				prefs, err := decodeCodexPrefs(*value.Codex, result.Path, "accounts", index)
				if err != nil {
					return Config{}, err
				}
				result.Accounts[index].Codex = &prefs
			}
		}
	}
	if raw.Codex != nil {
		prefs, err := decodeCodexPrefs(*raw.Codex, result.Path, pfmengine.MustLookup(pfmengine.Codex).LongName, -1)
		if err != nil {
			return Config{}, err
		}
		if raw.Codex.Yolo != nil {
			result.Codex.Yolo = prefs.Yolo
			result.Sources[engineConfigKey(pfmengine.Codex, engineKeyYolo)] = SourceFile
		}
		if raw.Codex.Binary != nil {
			result.Codex.Binary = prefs.Binary
			result.Sources[engineConfigKey(pfmengine.Codex, engineKeyBinary)] = SourceFile
		}
		if raw.Codex.Homes != nil {
			accounts, err := validateCodexHomes(*raw.Codex.Homes, home, result.CodexAccounts, result.Path)
			if err != nil {
				return Config{}, err
			}
			result.CodexAccounts = accounts
			result.Sources[engineConfigKey(pfmengine.Codex, "homes")] = SourceFile
		}
	}
	if raw.OpenCode != nil {
		if raw.OpenCode.Binary != nil {
			binary := strings.TrimSpace(*raw.OpenCode.Binary)
			if binary == "" || strings.ContainsRune(binary, '\x00') {
				return Config{}, fmt.Errorf("config %s: opencode.binary must be a non-empty command", result.Path)
			}
			result.OpenCode.Binary = binary
			result.Sources[engineConfigKey(pfmengine.OpenCode, engineKeyBinary)] = SourceFile
		}
	}

	if raw.Tmux != nil && raw.Tmux.Titles != nil && raw.Tmux.Titles.Enabled != nil {
		result.Tmux.Titles.Enabled = *raw.Tmux.Titles.Enabled
		result.Sources["tmux.titles.enabled"] = SourceFile
	}
	if raw.NameSync != nil && raw.NameSync.Interval != nil {
		interval, err := parseNameSyncInterval(*raw.NameSync.Interval, result.Path)
		if err != nil {
			return Config{}, err
		}
		result.NameSync.Interval = interval
		result.Sources["nameSync.interval"] = SourceFile
	}
	if err := applyStatusline(&result, raw.Statusline); err != nil {
		return Config{}, err
	}
	if len(raw.InstallPing) != 0 {
		var enabled bool
		if jsonNull(raw.InstallPing) || json.Unmarshal(raw.InstallPing, &enabled) != nil {
			return Config{}, fmt.Errorf(
				"config %s: %s must be true or false, got %s",
				result.Path,
				KeyInstallPing,
				raw.InstallPing,
			)
		}
		result.InstallPing = enabled
		result.Sources[KeyInstallPing] = SourceFile
	}
	if err := errors.Join(applyDoctor(&result, raw.Doctor), applyProjects(&result, raw.Projects)); err != nil {
		return Config{}, err
	}
	if err := applyLog(&result, raw.Log); err != nil {
		return Config{}, err
	}
	if err := applyLinks(&result, raw.rawLinkKeys); err != nil {
		return Config{}, err
	}

	if raw.MCP != nil {
		if err := validateThirdParty(result.Path, raw.MCP.ThirdParty); err != nil {
			return Config{}, err
		}
		result.MCP.ThirdParty = raw.MCP.ThirdParty
		if raw.MCP.ThirdParty != nil {
			result.Sources["mcp.thirdParty"] = SourceFile
		}
		result.MCP.OtherServers = make(map[string]json.RawMessage)
		for name, rawServer := range raw.MCP.Servers {
			if _, known := registered[name]; !known {
				result.MCP.OtherServers[name] = rawServer
				continue
			}
			var server rawMCPServer
			if err := DecodeStrict(rawServer, &server, multipleJSONValues); err != nil {
				return Config{}, fmt.Errorf("config %s: mcp.servers.%s: %w", result.Path, name, err)
			}
			if server.Enabled == nil {
				return Config{}, fmt.Errorf(
					"config %s: required key %q is missing",
					result.Path,
					"mcp.servers."+name+".enabled",
				)
			}
			result.MCPServers[name] = MCPServer{Enabled: *server.Enabled}
			result.MCP.Servers[name] = MCPServer{Enabled: *server.Enabled}
			result.Sources["mcp.servers."+name+".enabled"] = SourceFile
		}
		if raw.MCP.HTTP != nil {
			if raw.MCP.HTTP.Port < 1 || raw.MCP.HTTP.Port > 65535 {
				return Config{}, fmt.Errorf("config %s: mcp.http.port must be between 1 and 65535", result.Path)
			}
			result.MCP.HTTP.Port = raw.MCP.HTTP.Port
			result.Sources["mcp.http.port"] = SourceFile
		}
	}
	if err := applyChatAndAsk(&result, raw); err != nil {
		return Config{}, err
	}
	// An explicit engine with an empty roster is refused. An absent key
	// resolves through DefaultEngine, which falls back to an engine with accounts.
	if raw.Ask != nil && raw.Ask.Engine != nil {
		if err := validateAskEngine(result, home); err != nil {
			return Config{}, err
		}
	}
	return result, nil
}

// multipleJSONValues is the machine config's refusal of a second value.
const multipleJSONValues = "multiple JSON values"

// DecodeStrict decodes one JSON value into target, refusing an unknown field
// and, under the trailing message, anything after the value.
func DecodeStrict(content []byte, target any, trailing string) error {
	decoder := json.NewDecoder(bytes.NewReader(content))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New(trailing)
		}
		return err
	}
	return nil
}

func configJSONError(path string, err error, contentSize ...int64) error {
	var syntax *json.SyntaxError
	if errors.As(err, &syntax) {
		return fmt.Errorf("parse config %s at byte %d: %w", path, syntax.Offset, err)
	}
	var kind *json.UnmarshalTypeError
	if errors.As(err, &kind) {
		return fmt.Errorf("parse config %s at byte %d: %w", path, kind.Offset, err)
	}
	if errors.Is(err, io.ErrUnexpectedEOF) && len(contentSize) > 0 {
		return fmt.Errorf("parse config %s at byte %d: %w", path, contentSize[0], err)
	}
	return fmt.Errorf("parse config %s: %w", path, err)
}

func decodeCodexPrefs(raw rawCodex, path, scope string, index int) (CodexPrefs, error) {
	return decodeCodexPrefValues(raw.Yolo, raw.Binary, path, scope, index)
}

func decodeCodexHomePrefs(raw rawCodexPrefs, path, scope string, index int) (CodexPrefs, error) {
	return decodeCodexPrefValues(raw.Yolo, raw.Binary, path, scope, index)
}

func decodeCodexPrefValues(yolo *bool, binary *string, path, scope string, index int) (CodexPrefs, error) {
	prefs := CodexPrefs{}
	if yolo != nil {
		prefs.Yolo = *yolo
	}
	if binary != nil {
		if strings.TrimSpace(*binary) == "" || strings.ContainsRune(*binary, '\x00') {
			return CodexPrefs{}, fmt.Errorf(
				"config %s: %s.binary must be a non-empty command",
				path,
				configScope(scope, index),
			)
		}
		prefs.Binary = *binary
	}
	return prefs, nil
}

func configScope(scope string, index int) string {
	if index >= 0 {
		return fmt.Sprintf("%s[%d]", scope, index)
	}
	return scope
}

func applyEnginePrefs(target *EnginePrefs, raw rawEngine) {
	if raw.Model != nil {
		target.Model = *raw.Model
	}
	if raw.Effort != nil {
		target.Effort = *raw.Effort
	}
}

func validateCodexHomes(
	values []rawCodexHome,
	home string,
	existing []CodexAccount,
	path string,
) ([]CodexAccount, error) {
	if len(values) == 0 {
		return nil, nil
	}
	accounts := append([]CodexAccount(nil), existing...)
	ids := make(map[int]int, len(accounts)+len(values))
	homes := make(map[string]int, len(accounts)+len(values))
	configuredIDs := make(map[int]bool, len(values))
	for index, account := range accounts {
		ids[account.ID] = index
		homes[filepath.Clean(account.Home)] = index
	}
	homesScope := engineConfigKey(pfmengine.Codex, "homes")
	for index, value := range values {
		scope := fmt.Sprintf("%s[%d]", homesScope, index)
		if value.ID < 1 {
			return nil, fmt.Errorf("config %s: %s.id must be positive", path, scope)
		}
		if configuredIDs[value.ID] {
			return nil, fmt.Errorf("config %s: %s duplicates id %d", path, scope, value.ID)
		}
		configuredIDs[value.ID] = true
		codexHome, err := expandHomePath(value.Home, home)
		if err != nil {
			return nil, fmt.Errorf("config %s: %s.home: %w", path, scope, err)
		}
		emoji := value.Emoji
		if emoji == "" {
			emoji = DefaultEmoji(value.ID)
		}
		var prefs *CodexPrefs
		if value.Prefs != nil {
			decoded, err := decodeCodexHomePrefs(*value.Prefs, path, homesScope, index)
			if err != nil {
				return nil, err
			}
			prefs = &decoded
		}
		cleanHome := filepath.Clean(codexHome)
		if existingIndex, found := homes[cleanHome]; found {
			if accounts[existingIndex].ID != value.ID {
				return nil, fmt.Errorf(
					"config %s: %s home duplicates Codex account %d",
					path,
					scope,
					accounts[existingIndex].ID,
				)
			}
			accounts[existingIndex].Emoji = emoji
			accounts[existingIndex].Prefs = prefs
			continue
		}
		if existingIndex, found := ids[value.ID]; found {
			delete(homes, filepath.Clean(accounts[existingIndex].Home))
			accounts[existingIndex] = CodexAccount{ID: value.ID, Home: cleanHome, Emoji: emoji, Prefs: prefs}
			homes[cleanHome] = existingIndex
			continue
		}
		ids[value.ID] = len(accounts)
		homes[cleanHome] = len(accounts)
		accounts = append(accounts, CodexAccount{ID: value.ID, Home: cleanHome, Emoji: emoji, Prefs: prefs})
	}
	sort.SliceStable(accounts, func(left, right int) bool { return accounts[left].ID < accounts[right].ID })
	return accounts, nil
}

func expandHomePath(value, home string) (string, error) {
	if strings.ContainsRune(value, '\x00') {
		return "", errors.New("must not contain NUL")
	}
	switch {
	case value == "~":
		value = home
	case strings.HasPrefix(value, "~/"):
		value = filepath.Join(home, strings.TrimPrefix(value, "~/"))
	case value == "$HOME":
		value = home
	case strings.HasPrefix(value, "$HOME/"):
		value = filepath.Join(home, strings.TrimPrefix(value, "$HOME/"))
	}
	if !filepath.IsAbs(value) {
		return "", fmt.Errorf("must be absolute or start with ~/ or $HOME/, got %q", value)
	}
	return filepath.Clean(value), nil
}

func (config Config) Source(key string) Source {
	if source, found := config.Sources[key]; found {
		return source
	}
	return SourceDefault
}

func (config Config) Account(id int) (Account, bool) {
	return config.AccountByID(id)
}

// AccountByID returns the configured account with the requested id.
func (config Config) AccountByID(id int) (Account, bool) {
	for _, account := range config.Accounts {
		if account.ID == id {
			return account, true
		}
	}
	return Account{}, false
}

// EffectiveClaude resolves an account override over the top-level Claude posture, binary, and theme; unknown accounts receive the top-level posture.
func (config Config) EffectiveClaude(id int) ClaudePrefs {
	result := config.Claude
	if account, ok := config.AccountByID(id); ok && account.Claude != nil {
		if account.Claude.PermissionMode != "" {
			result.PermissionMode = account.Claude.PermissionMode
		}
		if account.Claude.Binary != "" {
			result.Binary = account.Claude.Binary
		}
		if account.Claude.Theme != "" {
			result.Theme = account.Claude.Theme
		}
		// Unconditional, like EffectiveCodex's Yolo: Load already seeded an
		// unset account-level Cache1H with the resolved top-level value, so
		// there is no false-zero ambiguity left to guard against here.
		result.Cache1H = account.Claude.Cache1H
		result.RemoteControl = account.Claude.RemoteControl
		copyClaudeLaunchPrefs(&result, *account.Claude)
		if account.Claude.SystemPrompt != "" {
			result.SystemPrompt = account.Claude.SystemPrompt
			result.SystemPromptDefault = false
		}
	}
	result.Settings = config.layerAccountClaudeSettings(id, result.Settings)
	return result
}

// CodexAccountByID returns one independently authenticated Codex home.
func (config Config) CodexAccountByID(id int) (CodexAccount, bool) {
	for _, account := range config.CodexAccounts {
		if account.ID == id {
			return account, true
		}
	}
	return CodexAccount{}, false
}

// OpenCodeAccountByID returns the implicit OpenCode seat when its store exists.
func (config Config) OpenCodeAccountByID(id int) (OpenCodeAccount, bool) {
	for _, account := range config.OpenCodeAccounts {
		if account.ID == id {
			return account, true
		}
	}
	return OpenCodeAccount{}, false
}

// EffectiveCodex resolves a Codex-account override over the top-level posture
// and binary. The Claude-account lookup is retained only as v2 input
// compatibility for configs that predate independent Codex homes.
func (config Config) EffectiveCodex(id int) CodexPrefs {
	result := config.Codex
	if account, ok := config.CodexAccountByID(id); ok && account.Prefs != nil {
		result.Yolo = account.Prefs.Yolo
		if account.Prefs.Binary != "" {
			result.Binary = account.Prefs.Binary
		}
		return result
	}
	if legacy, ok := config.AccountByID(id); ok && legacy.Codex != nil {
		result.Yolo = legacy.Codex.Yolo
		if legacy.Codex.Binary != "" {
			result.Binary = legacy.Codex.Binary
		}
	}
	return result
}

// EmojiFor returns the configured account badge or the honest unknown marker.
func (config Config) EmojiFor(id int) string {
	if account, ok := config.AccountByID(id); ok && account.Emoji != "" {
		return account.Emoji
	}
	return "·"
}

func (config Config) AccountIDs() []int {
	ids := make([]int, 0, len(config.Accounts))
	for _, account := range config.Accounts {
		ids = append(ids, account.ID)
	}
	return ids
}

func (config Config) CodexAccountIDs() []int {
	ids := make([]int, 0, len(config.CodexAccounts))
	for _, account := range config.CodexAccounts {
		ids = append(ids, account.ID)
	}
	return ids
}

func (config Config) CodexEmojiFor(id int) string {
	if account, ok := config.CodexAccountByID(id); ok && account.Emoji != "" {
		return account.Emoji
	}
	return "·"
}

func (config Config) Engines() EngineCounts {
	counts := EngineCounts{}
	if count := len(config.Accounts); count != 0 {
		counts[pfmengine.Claude] = count
	}
	if count := len(config.CodexAccounts); count != 0 {
		counts[pfmengine.Codex] = count
	}
	if count := len(config.OpenCodeAccounts); count != 0 {
		counts[pfmengine.OpenCode] = count
	}
	return counts
}

func (config Config) DefaultEngine() (pfmengine.ID, error) {
	counts := config.Engines()
	preferred := config.Ask.Engine
	if preferred == "" {
		preferred = defaultAskEngine
	}
	id := preferred
	switch id {
	case pfmengine.Claude:
		if counts[pfmengine.Claude] > 0 {
			return pfmengine.Claude, nil
		}
	case pfmengine.Codex:
		if counts[pfmengine.Codex] > 0 {
			return pfmengine.Codex, nil
		}
	case pfmengine.OpenCode:
		if counts[pfmengine.OpenCode] > 0 {
			return pfmengine.OpenCode, nil
		}
	}
	if counts[pfmengine.Claude] > 0 {
		return pfmengine.Claude, nil
	}
	if counts[pfmengine.Codex] > 0 {
		return pfmengine.Codex, nil
	}
	if counts[pfmengine.OpenCode] > 0 {
		return pfmengine.OpenCode, nil
	}
	return "", errors.New("no engines configured: Claude roster empty; Codex roster empty; OpenCode store absent")
}

// MarshalDefault returns the strict, comment-free JSON used by `pfm config
// init`. It deliberately emits resolved defaults so the file is useful as a
// documented starting point while the loader remains backward compatible; the
// claude keys added since v0.79.0 stay out at their defaults (marshalClaude).
func MarshalDefault(home string, projectRoots []string) ([]byte, error) {
	defaults := Defaults(home, projectRoots)
	defaults.Log.Level = InstallLogLevel
	return Marshal(defaults, false)
}

// WriteDefault installs the default machine file atomically. Existing files
// are protected unless force is explicitly requested.
func WriteDefault(path, home string, projectRoots []string, force bool) error {
	if path == "" {
		var err error
		path, err = ResolvePath(home)
		if err != nil {
			return NoConfigPathError(err)
		}
	}
	if _, err := os.Stat(path); err == nil && !force {
		return fmt.Errorf("config %s already exists; use --force to overwrite", path)
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect config %s: %w", path, err)
	}
	content, err := MarshalDefault(home, projectRoots)
	if err != nil {
		return fmt.Errorf("encode defaults: %w", err)
	}
	return atomicfile.Write(path, content, 0o600)
}

// Marshal encodes a resolved config as strict JSON. The redaction option is
// intended for human-facing output only.
func Marshal(config Config, redact bool) ([]byte, error) {
	claudeName := pfmengine.MustLookup(pfmengine.Claude).LongName
	codexName := pfmengine.MustLookup(pfmengine.Codex).LongName
	accounts := make([]map[string]any, 0, len(config.Accounts))
	for index, account := range config.Accounts {
		value := map[string]any{
			"id":        account.ID,
			"configDir": account.ConfigDir,
			"emoji":     account.Emoji,
		}
		if account.Claude != nil {
			claude := marshalClaudeAccount(config, account, index)
			value[claudeName] = claude
		}
		if account.Codex != nil {
			value[codexName] = map[string]any{
				engineKeyYolo:   account.Codex.Yolo,
				engineKeyBinary: account.Codex.Binary,
			}
		}
		accounts = append(accounts, value)
	}
	codexHomes := make([]map[string]any, 0, len(config.CodexAccounts))
	for _, account := range config.CodexAccounts {
		value := map[string]any{
			"id": account.ID, "home": account.Home, "emoji": account.Emoji,
		}
		if account.Prefs != nil {
			value["prefs"] = map[string]any{engineKeyYolo: account.Prefs.Yolo, engineKeyBinary: account.Prefs.Binary}
		}
		codexHomes = append(codexHomes, value)
	}
	servers := make(map[string]json.RawMessage, len(config.MCP.Servers)+len(config.MCP.OtherServers))
	for name, raw := range config.MCP.OtherServers {
		servers[name] = raw
	}
	for name, server := range config.MCP.Servers {
		encoded, err := json.Marshal(map[string]any{jsonKeyEnabled: server.Enabled})
		if err != nil {
			return nil, fmt.Errorf("encode MCP server %s: %w", name, err)
		}
		servers[name] = encoded
	}
	codexValue := map[string]any{
		engineKeyYolo:   config.Codex.Yolo,
		engineKeyBinary: config.Codex.Binary,
	}
	if len(codexHomes) != 0 || config.Source(engineConfigKey(pfmengine.Codex, "homes")) == SourceFile {
		codexValue["homes"] = codexHomes
	}
	askValue := make(map[string]any, len(config.Ask.Prefs)+1)
	for _, id := range pfmengine.All() {
		prefs, found := config.Ask.Prefs[id]
		if !found {
			continue
		}
		askValue[pfmengine.MustLookup(id).LongName] = map[string]any{
			"model": prefs.Model, "effort": prefs.Effort,
		}
	}
	if engine, err := config.DefaultEngine(); err == nil {
		askValue["engine"] = pfmengine.MustLookup(engine).LongName
	}
	value := map[string]any{
		keyVersion: config.Version,
		keyTheme:   config.Theme,
		"state":    map[string]any{"db": config.State.DB, "cacheDb": config.State.CacheDB},
		"accounts": accounts,
		claudeName: marshalClaude(config),
		codexName:  codexValue,
		"tmux": map[string]any{
			"titles": map[string]any{jsonKeyEnabled: config.Tmux.Titles.Enabled},
		},
		"nameSync": map[string]any{"interval": config.NameSync.Interval.String()},
		"mcp": map[string]any{
			"servers": servers,
			"http":    map[string]any{jsonKeyPort: config.MCP.HTTP.Port},
		},
		"ask": askValue,
		"log": MarshalLog(config.Log),
	}
	if len(config.MCP.ThirdParty) != 0 {
		value["mcp"].(map[string]any)["thirdParty"] = config.MCP.ThirdParty
	}
	// installPing is written only when the file set it or it is off, so `pfm config init` writes a
	// file a pfm that predates the key still decodes: its loader refuses an unknown key.
	if config.Source(KeyInstallPing) == SourceFile || !config.InstallPing {
		value[KeyInstallPing] = config.InstallPing
	}
	if chat := marshalChat(config); len(chat) != 0 {
		value["chat"] = chat
	}
	if herdr := marshalHerdr(config); herdr != nil {
		value[KeyHerdr] = herdr
	}
	if doctor := marshalDoctor(config); len(doctor) != 0 {
		value["doctor"] = doctor
	}
	marshalProjects(config, value)
	marshalStatusline(config, value)
	marshalLinks(config, value)
	marshalScope(config, value, value[claudeName].(map[string]any))
	content, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return nil, err
	}
	if redact {
		return RedactSecrets(append(content, '\n')), nil
	}
	return append(content, '\n'), nil
}
