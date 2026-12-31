package installer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/restart"
	"github.com/rezzminator/professor/pfm/internal/retired"
)

// ErrNameSyncRunning refuses a mutating install while the Linux name-sync
// service is executing. A reachable but idle user manager is safe, and a dry
// run never needs this gate because it writes nothing.
var ErrNameSyncRunning = errors.New("the pfm name-sync service is running")

// ErrLaunchAgentRunning is the macOS half of the same narrow refusal: a
// mutating install must not rewrite the agent and its binary mid-execution.
var ErrLaunchAgentRunning = errors.New("the pfm name-sync launch agent is running")

// ErrScheduleRunning refuses a mutating install while the Linux schedule fire
// is executing, for the same reason: its unit and binary must not move under it.
var ErrScheduleRunning = errors.New("the pfm schedule service is running")

// ErrScheduleAgentRunning is the macOS half of the schedule refusal.
var ErrScheduleAgentRunning = errors.New("the pfm schedule launch agent is running")

type Mode uint8

const (
	ModeDryRun Mode = iota
	ModeApply
	ModeUninstall
)

const (
	configTypeKey    = "type"
	configCommandKey = "command"
	configArgsKey    = "args"
	configEnvKey     = "env"
	commandType      = "command"
)

type CommandRunner interface {
	Run(context.Context, string, ...string) error
}

// OutputRunner is the optional half of CommandRunner for probes that need to
// READ a manager's answer rather than just its exit status. launchctl reports a
// job's state in its output and exits zero either way, so the launch-agent gate
// cannot be built on exit codes alone. A runner that does not implement it
// cannot be probed, and the installer says so rather than assuming safety.
type OutputRunner interface {
	Output(context.Context, string, ...string) ([]byte, error)
}

// commandRun is a CommandRunner as the service-manager door's runner: its
// answer is the error alone, so the result carries no output.
type commandRun struct{ runner CommandRunner }

func (adapter commandRun) Run(ctx context.Context, argv []string, _ deps.RunOptions) (deps.RunResult, error) {
	return deps.RunResult{}, adapter.runner.Run(ctx, argv[0], argv[1:]...)
}

// commandOutput is an OutputRunner as the service-manager door's runner, so
// the door reads the command's stdout as well.
type commandOutput struct{ reader OutputRunner }

func (adapter commandOutput) Run(ctx context.Context, argv []string, _ deps.RunOptions) (deps.RunResult, error) {
	stdout, err := adapter.reader.Output(ctx, argv[0], argv[1:]...)
	return deps.RunResult{Stdout: stdout}, err
}

type Options struct {
	Mode Mode
	// retired stands in for the clone's retired lists in tests; nil reads the
	// clone (retiredLists).
	retired *retired.Lists
	// herdrIndicatorDeps replaces the process-table, signal and start doors in tests.
	herdrIndicatorDeps *restart.Deps
	// LeaveVSCodeColors permits uninstall to leave known extension-owned keys;
	// their recovery records remain on disk. Other restore failures still stop it.
	LeaveVSCodeColors     bool
	ManagedSettingsDir    string
	ClaudeSettings        map[string]any // machine claude.settings: the drop-in's cleanupPeriodDays source
	RequireManagedCleanup bool
	// themeFollowerRefresh re-applies the theme follower's launch agent for
	// home while the theme sync is on; nil uses themesync.Sync.
	themeFollowerRefresh func(ctx context.Context, home string) error
	// writeManaged is the atomic managed-drop-in writer; nil uses atomicfile.Write.
	writeManaged func(string, []byte) error
	// themeOff runs `pfm theme off` for home before an uninstall while the
	// theme sync is on; nil uses themesync.Off over the real runner and tmux.
	themeOff                                                          func(ctx context.Context, home string) error
	Home, StateDB, ConfigDir, PrimaryConfigDir, VSCodeClaudeConfigDir string
	// AdoptedProjects is what the adopted-projects rule is computed from.
	AdoptedProjects AdoptedProjectsInput
	// CodexHomes is the config-driven hooks.json fanout. A nil value retains
	// the historical single ~/.codex target for direct legacy callers; an
	// explicitly empty roster installs no Codex hook.
	CodexHomes []string
	// ClaudeAccounts is the configured Claude account roster whose registries
	// (ClaudeUserRegistries) the fullscreen canary clear visits; nil visits none.
	ClaudeAccounts []pfmconfig.Account
	// ClaudeRosterHost is set when the config lists Claude accounts, with or
	// without --config-dir, which leaves ClaudeAccounts nil; the plugin step
	// reads it to refuse a dir that resolves to the store, and the login default
	// reads it to leave itself as it is on a --config-dir install.
	ClaudeRosterHost bool
	// CodexBinary enables native hook trust registration for command callers.
	CodexBinary string
	// ConfigSeed is the example.pfm.config.json path a first install seeds
	// ConfigPath from; empty means nothing is seeded.
	ConfigSeed        string
	ConfigSeedContent []byte
	// RosterConfigDirs lists every roster Claude account's config dir, whether
	// or not --config-dir is given; nil on a host with no roster. Live-chat
	// guards are its only readers.
	RosterConfigDirs []string
	Clock            clock.Clock
	Env              paths.Env
	// SourceRepo is the clone whose templates and binary are being installed.
	// Empty preserves an existing marker when install is invoked elsewhere.
	SourceRepo string
	Now        func() time.Time
	// Sleep paces the installer's own waits (the poll for a launchd teardown
	// before a re-bootstrap); tests supply a no-op.
	Sleep  func(time.Duration)
	Stdout io.Writer
	Runner CommandRunner
	// ProcessRunner owns installer commands whose output and exit code are part
	// of the result (rumdl, uv); Runner stays the seam for simple status probes.
	ProcessRunner deps.Runner
	// EngineSyncRunner runs every engine-sync child (engine_sync_global.go);
	// nil is the real process table.
	EngineSyncRunner deps.Runner
	// ReleaseNativeClaudeReports hands a Claude pane's Herdr state to Herdr's own
	// Claude integration once the install step made it present (herdr_claude.go):
	// called once per apply on a Herdr host with Home; nil skips it.
	ReleaseNativeClaudeReports func(ctx context.Context, home string) error

	cgroups           gather.Cgroups   // stands in for the kernel's in tests
	ChatMemoryLimitGB int              // chat.memoryLimitGB; 0 installs no service for it
	ConfigPath        string           // the machine config this install reads, seeds and names
	Crosschat         *CrosschatWiring // what crosschat's settings name; nil on a --config-dir run keeps them
	// OpenCodeConfigPath is the machine-scope JSONC registry OpenCode reads.
	// Command callers always resolve it from the effective home; direct legacy
	// callers may leave it empty to opt out of OpenCode wiring.
	OpenCodeConfigPath string
	// OMPHomes are the agent directories of the omp accounts, account 1's first; none wires nothing.
	OMPHomes     []string
	OMPBinary    string
	OMPSettings  map[string]any // omp.settings, laid over pfm's own by wireOMPSettings; nil unset
	ClaudeBinary string
	// ClaudePluginsFromCheckout is claude.pluginSource checkout (pfmconfig.ClaudePrefs.PluginsFromCheckout):
	// the Claude plugins of ours install from their local checkouts (ClaudePluginTargets).
	ClaudePluginsFromCheckout bool
	// ClaudePluginCheckoutRoot is claude.pluginCheckoutRoot; empty when unset.
	ClaudePluginCheckoutRoot string
	// GptAgents is claude.gptAgents: the machine-wide switch declaring the engine-sync
	// capability gpt-agents (engine-sync installs only agents that require it). Off by
	// default; no agent requires it today.
	GptAgents bool
	// AdoptAgents is pfm install --adopt-agents: engine-sync global adopts an
	// unowned regular file sitting at a declared agent's path.
	AdoptAgents bool
	// ClaudePlugins is claude.plugins: the plugins the Claude plugin step ensures.
	ClaudePlugins []pfmconfig.ClaudePlugin
	// ClaudeEnv is claude.env: the plugin options as environment variables
	// pfm writes into the primary seat's settings.json env (ensureClaudeEnv).
	ClaudeEnv map[string]string
	// HerdrKeys, HerdrSettings: herdr.keys, herdr.settings, laid over pfm's own by their Herdr steps; nil unset.
	HerdrKeys     *pfmconfig.HerdrKeys
	HerdrSettings map[string]any
	// NameSyncInterval is the machine config's nameSync.interval. It renders
	// into BOTH schedulers — the launchd job's StartInterval and the systemd
	// timer's OnUnitInactiveSec — from this ONE value, so a host that switches
	// managers cannot find two different polls. Zero means the shipped
	// default (config.DefaultNameSyncInterval).
	NameSyncInterval time.Duration
	// VSCode explicitly opts the first install into installing the Professor
	// VS Code extension (Professor's assistant in VS Code) and making the PFM
	// settings terminal profile the platform default. Once written, the
	// ownership ledger keeps later ordinary installs and updates reconciled
	// without requiring the flag again.
	VSCode bool

	// Test seams for platform/path discovery. Production callers leave these
	// empty so the installer discovers the current host's VS Code settings.
	vscodePlatform      string
	vscodeSettingsPaths []string
	// vscodeExtensionRoots overrides the VS Code product roots the installer
	// checks for an extensions/ directory to link into. Nil means discover
	// the real ~/.vscode* family under Options.Home; tests set it so they
	// never touch a real home.
	vscodeExtensionRoots []string

	// SkillSourcesOffline skips fetching source-fetched global skills.
	SkillSourcesOffline bool
	Offline             bool

	// ProcRoot is the process table pruneClaudeVersions reads to tell a
	// version a live chat is executing from one it is safe to remove. Empty
	// resolves to PFM_PROC_ROOT-or-/proc in normalizeInstallerOptions, same as the rest of
	// the fleet; jail tests set it directly so the probe never touches a
	// real /proc.
	ProcRoot string

	// InstallThemes enables the optional Professor themes, the profiles in
	// templates/themes/.
	// Command callers set it by default; unit callers opt in explicitly so a
	// test can never acquire network access by accident.
	InstallThemes bool
	// ThemesOffline skips downloading the release profiles while allowing the
	// profiles in SourceRepo to install.
	ThemesOffline bool
	// ThemeReleaseURL is the release-matched templates/themes/ URL the profiles
	// are downloaded from when SourceRepo holds none (a binary install).
	ThemeReleaseURL string
	ThemeHTTPClient *http.Client

	// scheduler is the service manager the scheduled jobs run under; nil is
	// this host's (jobScheduler). A test sets either kind.
	scheduler scheduler
	// schedulerGateUnprobed records that the scheduler gate could not ask its
	// question (launchctl print or systemctl show never answered, as opposed
	// to answering that no job runs). It is set by Run, never by a caller.
	schedulerGateUnprobed bool
}

type Report struct {
	Changed int
	OK      int
	Skipped int
	// Failed counts the FAIL lines printed.
	Failed int
}

// execCommandRunner runs a command through runner, the installer's process
// seam; the zero value runs through the observed real runner.
type execCommandRunner struct{ runner deps.Runner }

// NewCommandRunner is the CommandRunner that starts its commands through runner; nil is the real one.
func NewCommandRunner(runner deps.Runner) CommandRunner { return execCommandRunner{runner: runner} }

func (runner execCommandRunner) process() deps.Runner {
	if runner.runner != nil {
		return runner.runner
	}
	return obs.Runner(deps.RealRunner{})
}

type commandExitError struct {
	name string
	code int
	text string
}

func (err commandExitError) Error() string {
	return fmt.Sprintf("%s exited %d: %s", err.name, err.code, err.text)
}

func (err commandExitError) ExitCode() int { return err.code }

func (installer *engine) env() paths.Env {
	if installer.options.Env != nil {
		return installer.options.Env
	}
	return paths.OSEnv{}
}

func (installer *engine) now() time.Time {
	if installer.options.Now != nil {
		return installer.options.Now()
	}
	if installer.options.Clock != nil {
		return installer.options.Clock.Now()
	}
	return clock.Real.Now()
}

func (installer *engine) processRunner() deps.Runner {
	if installer.options.ProcessRunner != nil {
		return installer.options.ProcessRunner
	}
	return obs.Runner(deps.RealRunner{})
}

func (runner execCommandRunner) Run(ctx context.Context, name string, args ...string) error {
	_, err := runner.Output(ctx, name, args...)
	return err
}

func (runner execCommandRunner) Output(ctx context.Context, name string, args ...string) ([]byte, error) {
	if _, lookErr := runner.process().LookPath(name); lookErr != nil {
		return nil, fmt.Errorf("run %q: %w", name, lookErr)
	}
	result, err := runner.process().Run(
		ctx, append([]string{name}, args...), deps.RunOptions{},
	)
	if err != nil {
		return nil, err
	}
	if result.ExitCode != 0 {
		return result.Stdout, commandExitError{name: name, code: result.ExitCode, text: string(result.Stderr)}
	}
	return result.Stdout, nil
}

// defaultProcRoot is the process table an install reads when neither
// Options.ProcRoot nor its Env names one: "", gather's own kernel table. The
// package's TestMain points it at an empty jail, so a test whose fake Env
// omits PFM_PROC_ROOT never reads, or signals, the processes of a suite
// running beside it.
var defaultProcRoot = ""

func normalizeInstallerOptions(options Options) (Options, error) {
	if options.SourceRepo != "" {
		abs, err := filepath.Abs(options.SourceRepo)
		if err != nil {
			return options, fmt.Errorf("resolve source repository %q: %w", options.SourceRepo, err)
		}
		options.SourceRepo = paths.PhysicalPath(abs)
	}
	if options.Clock == nil {
		options.Clock = clock.Real
	}
	if options.Env == nil {
		options.Env = paths.OSEnv{}
	}
	if options.Home == "" {
		var err error
		options.Home, err = options.Env.Home()
		if err != nil {
			return options, err
		}
	}
	if options.StateDB == "" {
		var err error
		options.StateDB, _, err = pfmconfig.StatePathsFrom(options.Env, options.Home)
		if err != nil {
			return options, fmt.Errorf("resolve state database: %w", err)
		}
	}
	if options.ConfigDir == "" {
		options.ConfigDir = options.Home + "/.claude"
	}
	if options.ProcRoot == "" {
		options.ProcRoot = options.Env.Get(paths.EnvProcRoot)
		if options.ProcRoot == "" {
			options.ProcRoot = defaultProcRoot
		}
	}
	if options.Now == nil {
		options.Now = options.Clock.Now
	}
	if options.Stdout == nil {
		options.Stdout = io.Discard
	}
	if options.ProcessRunner == nil {
		options.ProcessRunner = obs.Runner(deps.RealRunner{})
	}
	if options.Runner == nil {
		options.Runner = execCommandRunner{runner: options.ProcessRunner}
	}
	return options, nil
}
