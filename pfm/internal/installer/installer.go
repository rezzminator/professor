// Package installer owns the host-level pfm command, hook, launcher, and unit
// wiring. Its assets are embedded so one pfm binary is a complete installer.
//
// codex_hook_trust.go: Codex's trust of pfm's hooks and of engine-sync's rule-delivery hooks.
// claude_entries.go: which top-level Claude entries are shared, per account or ignored (EntryClass).
// codex_servers.go: what pfm writes under each of its [mcp_servers] tables of a Codex home.
// statusline_service.go: the status-line source daemon's service, restarted when the pfm binary changed.
// herdr_claude.go: Herdr's own Claude integration, once per Claude settings store.
// claude_plugins_command.go: one `claude plugin` command: its environment, its process group and its deadline; the per-scope plugin update.
// claude_plugins_gobinary.go: a plugin's Go binary built from its checkout before its copy is refreshed.
// claude_plugins_gobinary_place.go: that binary put in place under its wrapper's lock, and its stable link.
// claude_plugins_release.go: an enabled plugin a release build takes from a marketplace brought to its current version.
// claude_plugins_harvester.go: where harvester's launcher keeps its binary and its lock.
// claude_plugins_service.go: a plugin's running service replaced by the build just installed, read back.
// claude_plugins_service_command.go: the commands of the installed binary that swap and report the service.
// claude_plugins_unwire.go: uninstall takes back what install wrote into the Claude settings and plugin records.
// claude_plugins_take.go: the take-back of plugin keys and copies from one Claude config dir, uninstall's and retirement's.
// claude_plugins_retire.go: install removes every trace of a retired plugin it does not keep; doctor names one left.
// claude_plugins_retire_kept.go: the retired ids install keeps: still planned, or their successor cannot be installed.
// claude_plugins_retire_dev.go: a retired plugin's entry and copy in the local professor marketplace.
// claude_plugins_retire_logs.go: the plugin log folder of a retired plugin, and whether it is still held.
// claude_plugins_settle.go: a retired id set off in settings.json, its options moved to the successor.
// claude_plugins_reload.go: a refreshed plugin copy reaches the chats already open, through the reload signal.
// plugin_rename.go: a renamed plugin's config entries, variables, state and log folders carried to its successor.
// plugin_defaults.go: a new default plugin added once to an explicit claude.plugins, and the per-host record of each offered.
// plugin_rename_merge.go: a renamed plugin's old folder merged into its successor's, what a running chat holds left in place.
// plugin_rename_gaps.go: what pfm doctor warns of while a renamed plugin's traces remain.
// log_root.go: install moves the logs pfm wrote before the log root into it, once.
// claude_registry_defaults.go: install sets the launch defaults' registry values in each account's .claude.json.
// claude_user_settings.go: install adds the launch defaults' user settings to each account's settings.json.
// claude_registry_keys.go: byte-preserving splices of one top-level key in a .claude.json.
// install_config_seed.go: the config a first install seeds, less the new keys an older pfm refuses.
// claude_plugins_submodule.go: whether a plugin's checkout is a submodule the source clone never initialised.
// prepush_plugins.go: the pfm-owned pre-push leak gate in each plugin checkout of the clone, install's step and doctor's read.
// claude_plugins_marketplace_entry.go: the professor marketplace's settings entry pointed at the configured source before an add.
// optional_deps.go: the record of the optional dependencies the last install found, which pfm doctor compares.
// herdr_keys.go: pfm's Herdr keymap block (space walk, new chat in this space), adopting an identical hand-written table.
// herdr_keymap.go: pfm's Herdr keymap, herdr.keys merged over it, and its one TOML render.
// herdr_keys_status.go: the Herdr config's keymap as read from disk, each pfm mapping it lacks.
// herdr_settings.go: pfm's shipped Herdr settings, herdr.settings over them, each added where config.toml lacks it.
// herdr_config_insert.go: the one door adding keys to a Herdr config.toml as text, every other byte kept.
// themes_unowned.go: shipped themes install left alone as the user's, and the stale copies it adopts instead.
// skill_sources_claude.go: a source-fetched skill withheld from a Claude config dir whose installed and enabled plugin carries its name.
// vscode_account.go: VS Code's CLAUDE_CONFIG_DIR kept on the best account, by install and on every prompt.
// global_files.go: the store registries linked file by file, rules and scripts: their source, links and doctor rows.
// claude_records.go: the one reader of each settings and plugin record, a file read again only once it changed.
// adopted_projects.go: the always-on rule listing this host's Professor-adopted projects, which engine-sync carries.
// vscode_presence.go: the VS Code product roots present on the host, and the window-reload line install --vscode ends on.
package installer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
	"github.com/rezzminator/professor/pfm/internal/claudeplugin"
	"github.com/rezzminator/professor/pfm/internal/clock"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/globallink"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/retired"
	"github.com/rezzminator/professor/pfm/internal/themesync"
)

type engine struct {
	options     Options
	report      Report
	apply       bool
	stamp       string
	managedRoot string
	outputErr   error
	planErrors  []error
	// failedPrompts names each engine whose harness prompt failed to
	// generate this run; that prompt's consumers skip.
	failedPrompts map[pfmengine.ID]bool
	deferred      []error
	// engineSyncAbsent is set when an uninstall found no engine-sync binary:
	// the global file then stays with the Codex roles, holding their targets.
	engineSyncAbsent bool
	// plannedPluginLogDir is the PLUGIN_LOG_DIR a dry run's claude.env step
	// would set, "" when it sets none; the OpenCode plugin step lists by it.
	plannedPluginLogDir string
	// engineSyncDeadline is the test seam of the deadline of `engine-sync
	// global`; zero is engineSyncGlobalTimeout.
	engineSyncDeadline time.Duration
	// engineSyncTimer is the test seam of the clock that deadline runs on; nil is
	// the real clock.
	engineSyncTimer clock.Clock
	// claudePluginTimer is the test seam of the clock every `claude plugin`
	// command's deadline runs on; nil is the real context timeout.
	claudePluginTimer clock.Clock
	// retiredPluginIDs holds true for each retired plugin id the plugin step
	// found on the host: open chats still run it.
	retiredPluginIDs map[string]bool
	// pluginsEnsured is set once the plugin step ran: from then on a retired id
	// goes only when its successor runs.
	pluginsEnsured bool
	// removedPaths are the paths this pass removed, or — in a dry run, where
	// nothing is removed at all — planned to remove. retireEmptyDir discounts
	// them before refusing a non-empty directory (retire_empty_dir.go).
	removedPaths map[string]bool
	// agentLauncherStaged is set once ensureAgentLauncher has staged (or
	// planned) the launcher this pass, so three agents report it once.
	agentLauncherStaged bool
	// vscodeThemes are the VS Code color themes this pass wrote into the
	// staged extension, one per installed theme (vscode_themes.go); stageAssets
	// lists them in its package.json.
	vscodeThemes []themesync.VSCodeThemeFile
	// retired, retiredErr and retiredRead hold the clone's retired lists, read
	// once per run by retiredLists.
	retired     retired.Lists
	retiredErr  error
	retiredRead bool
}

func Run(ctx context.Context, options Options) (report Report, err error) {
	endRun := runSpan(ctx, options.Mode)
	defer func() { endRun(err) }()
	options, err = normalizeInstallerOptions(options)
	if err != nil {
		return Report{}, fmt.Errorf("resolve installer options: %w", err)
	}
	if options.Mode > ModeUninstall {
		return Report{}, fmt.Errorf("unknown installer mode %d", options.Mode)
	}
	if options.Mode != ModeDryRun {
		// A job running now refuses before the installer writes.
		probed, gateErr := awaitSchedulerGate(ctx, options)
		if gateErr != nil {
			return Report{}, gateErr
		}
		options.schedulerGateUnprobed = !probed
	}

	installer := &engine{
		options:     options,
		apply:       options.Mode != ModeDryRun,
		stamp:       options.Now().Format("20060102-150405"),
		managedRoot: managedRootForHome(options.Home),
	}
	if installer.apply {
		unlock, lockErr := lockInstaller(installer.managedRoot)
		if lockErr != nil {
			return Report{}, lockErr
		}
		defer func() { err = errors.Join(err, unlock()) }()
	}
	installer.say("pfm install: home=%s config=%s", options.Home, options.ConfigDir)
	switch options.Mode {
	case ModeDryRun:
		installer.say("MODE: dry run — nothing will change")
	case ModeApply:
		installer.say("MODE: apply")
	case ModeUninstall:
		installer.say("MODE: uninstall")
	}
	installer.say("")
	if options.Mode != ModeDryRun {
		if err := installer.preflight(ctx, options.Mode); err != nil {
			return installer.report, err
		}
	}

	installer.deferRetiredListsFailure()
	if options.Mode == ModeUninstall {
		err = installer.uninstall(ctx)
	} else {
		err = installer.install(ctx)
	}
	return installer.finish(err)
}

// deferRetiredListsFailure reads the clone's retired lists once for the run.
// Every retirement step runs on empty lists without them: a clone without the
// file is a skip, like every other absent clone source; a file that cannot be
// read or parsed fails the run. Run and Generate call it before any step, so a
// step reading the lists may ignore their error.
func (installer *engine) deferRetiredListsFailure() {
	if _, listsErr := installer.retiredLists(); errors.Is(listsErr, fs.ErrNotExist) {
		installer.skip("every retirement step: " + listsErr.Error())
	} else if listsErr != nil {
		installer.deferFailure(installer.fail(listsErr))
	}
}

// finish joins the run's error with every plan error and deferred step
// failure, prints the summary line, and returns the report.
func (installer *engine) finish(err error) (Report, error) {
	if len(installer.planErrors) != 0 {
		err = errors.Join(append([]error{err}, installer.planErrors...)...)
	}
	if len(installer.deferred) != 0 {
		err = errors.Join(append([]error{err}, installer.deferred...)...)
	}
	installer.say("")
	installer.say("%s", installer.report.summary())
	if installer.outputErr != nil {
		err = errors.Join(err, installer.outputErr)
	}
	return installer.report, err
}

// summary is the run's last line: what changed, what was already right, what
// was skipped, and — when any step failed — how many FAIL lines name a failure.
func (report Report) summary() string {
	line := fmt.Sprintf("summary changed=%d ok=%d skipped=%d", report.Changed, report.OK, report.Skipped)
	if report.Failed != 0 {
		line += fmt.Sprintf(" failed=%d (each FAIL line above)", report.Failed)
	}
	return line
}

// fail prints and records a step failure and returns it.
func (installer *engine) fail(err error) error {
	installer.say("  FAIL    %s", err)
	installer.report.Failed++
	installer.record("fail", err.Error(), err)
	return err
}

func (installer *engine) deferFailure(err error) {
	if err != nil {
		installer.deferred = append(installer.deferred, err)
	}
}

// preflight executes the selected complete planner against the same host
// snapshot immediately before mutation. Every planner stays read-only, but all
// conflicts and future paths are computed before install or uninstall can
// mutate the machine.
func (installer *engine) preflight(ctx context.Context, mode Mode) error {
	if _, err := managedConfigOwnershipRoot(installer.options.Home); err != nil {
		return fmt.Errorf("preflight managed ownership: %w", err)
	}
	options := installer.options
	options.Stdout = io.Discard
	preview := &engine{
		options: options, apply: false, stamp: installer.stamp, managedRoot: installer.managedRoot,
	}
	var (
		planErr error
		label   string
	)
	switch mode {
	case ModeApply:
		preview.options.Mode = ModeDryRun
		planErr = preview.install(ctx)
		label = "preflight apply plan"
	case ModeUninstall:
		preview.options.Mode = ModeUninstall
		planErr = preview.uninstall(ctx)
		label = "preflight uninstall plan"
	default:
		return fmt.Errorf("preflight unknown installer mode %d", mode)
	}
	// An apply refuses only a planned conflict or a plan that could not run: a
	// step whose plan failed fails again in the apply, which lands every other
	// step and names that one FAIL. An uninstall stays whole, since its teardown
	// drops the ownership records a failed step's rerun needs.
	if mode == ModeUninstall && len(preview.deferred) != 0 {
		planErr = errors.Join(append([]error{planErr}, preview.deferred...)...)
	}
	if len(preview.planErrors) != 0 {
		planErr = errors.Join(append([]error{planErr}, preview.planErrors...)...)
	}
	if planErr != nil {
		return fmt.Errorf("%s: %w", label, planErr)
	}
	if preview.outputErr != nil {
		return fmt.Errorf("%s output: %w", label, preview.outputErr)
	}
	return nil
}

func (installer *engine) install(ctx context.Context) error {
	if err := installer.seedConfig(); err != nil {
		return err
	}
	// Before any step reads the plugin list or claude.env: a renamed plugin's
	// entries take the successor's names first.
	installer.deferFailure(installer.migrateRenamedPlugins())
	installer.deferFailure(installer.offerDefaultPlugins())
	if err := installer.generateHarnessPrompts(); err != nil {
		return fmt.Errorf("generate harness prompts: %w", err)
	}
	installer.deferFailure(installer.installMarkdownTool(ctx))
	installer.installThemes(ctx)
	vscodeThemes, err := installer.writeVSCodeThemes(installer.renderVSCodeThemes())
	installer.deferFailure(err)
	installer.vscodeThemes = vscodeThemes
	assets, err := assetFiles(installer.options.jobScheduler())
	if err != nil {
		return fmt.Errorf("enumerate embedded install assets: %w", err)
	}
	systemdAssetChanged, err := installer.stageAssets(assets)
	installer.deferFailure(err)
	if err == nil {
		installer.deferFailure(installer.pruneVSCodeThemes(installer.vscodeThemes, false))
	}
	installer.deferFailure(installer.installManagedCleanup(ctx))
	installer.deferFailure(installer.wireClaudeLauncher())
	installer.deferFailure(installer.pruneClaudeVersions())
	installer.deferFailure(installer.wireHostOverlays())
	installer.deferFailure(installer.wireClaudeStore())
	installer.deferFailure(installer.retireStoreEntries())
	installer.deferFailure(installer.retirePredecessors())
	installer.deferFailure(installer.retireRenamedGlobalAgents())
	installer.deferFailure(installer.wireGlobalCommands())
	for _, files := range globalFileRegistries {
		installer.deferFailure(installer.wireGlobalFiles(files))
	}
	installer.deferFailure(installer.retireDeadRegistryLinks())
	// A failed plugin install is reported at once and fails the run only
	// after every later step has landed. It runs before engine-sync global,
	// which builds the plugin agents' Codex and OpenCode twins from the plugin
	// copies this step refreshes, and before the global skills, which withhold
	// a source-fetched skill from a Claude dir by the plugin state this step
	// leaves, so one install converges.
	installer.deferFailure(installer.ensureClaudePlugins(ctx))
	// After the plugin step: an old plugin, its state folder included, goes
	// only once its successor runs.
	installer.deferFailure(installer.mergeRenamedStates())
	installer.deferFailure(installer.retireClaudePlugins())
	installer.deferFailure(installer.wirePluginPrePushGates(ctx))
	installer.deferFailure(installer.wireGlobalSkills())
	installer.deferFailure(installer.retireStaleLinkStages())
	// The periodic name-sync has one job and two schedulers: systemd units or
	// a launchd agent that carries both triggers. Staging the other
	// scheduler's files would leave an operator with a ~/.config/systemd/user
	// full of units nothing will ever read.
	installer.options.jobScheduler().wire(ctx, installer, systemdAssetChanged)
	installer.deferFailure(installer.wireAdoptedProjects())
	// The global file first: engine-sync global unions its targets'
	// capabilities with the flags, so a stale list would keep an opted-out
	// agent linked, and without it engine-sync refuses to start beside the
	// old config files.
	installer.deferFailure(installer.wireEngineSyncConfig())
	installer.deferFailure(installer.wireEngineSyncPathLink())
	installer.deferFailure(installer.wireEngineSyncGlobal())
	if len(installer.codexHomes()) != 0 {
		installer.deferFailure(installer.wireCodexDefaults())
	}
	installer.deferFailure(installer.ensureClaudeEnv(false))
	installer.deferFailure(installer.clearFullscreenAutoDisable())
	installer.deferFailure(installer.wireClaudeRegistryDefaults())
	installer.deferFailure(installer.wireClaudeUserSettings())
	installer.deferFailure(installer.wireCodexHooks())
	installer.retireStateDirs()
	installer.expireStateBackups()
	mcpErr := installer.wireMCP()
	installer.options.jobScheduler().refreshMCPDaemon(ctx, installer)
	installer.deferFailure(mcpErr)
	installer.deferFailure(installer.wireOpenCodeInstructions())
	installer.deferFailure(installer.wireOpenCodePlugins())
	installer.deferFailure(installer.wireLogDefault())
	installer.deferFailure(installer.wireShell(false))
	installer.deferFailure(installer.wireHerdrShell(false))
	installer.deferFailure(installer.wireHerdrKeys(false))
	installer.deferFailure(installer.wireHerdrSettings())
	installer.deferFailure(installer.wireHerdrClaudeIntegration(ctx))
	installer.wireHerdrReloadRule(ctx)
	installer.deferFailure(installer.retireHerdrShieldPlugin(ctx))
	installer.deferFailure(installer.convergeHerdrIndicators(ctx))
	installer.deferFailure(installer.wireVSCode())
	installer.deferFailure(errors.Join(installer.writeUpdateMetadata(), installer.moveLogsToRoot()))
	installer.deferFailure(installer.writeOptionalDepsRecord())
	// Like a failed plugin install, a refused login default is reported at
	// once and fails the run after every other step has landed.
	installer.deferFailure(installer.wireLoginDefault(false))
	return nil
}

// globalSourceRepoRoot resolves the clone every global agent/command/skill
// symlink target and conflict check is anchored on: this run's explicit
// --source-repo when set, else the marker a prior install recorded, else the
// documented default clone location (INSTALL.md's $HOME/.professor) so a
// first-ever install with neither still resolves to something concrete
// rather than refusing to plan at all.
func (installer *engine) globalSourceRepoRoot() (string, error) {
	if repo := strings.TrimSpace(installer.options.SourceRepo); repo != "" {
		abs, err := filepath.Abs(repo)
		if err != nil {
			return "", fmt.Errorf("resolve source repository %q: %w", repo, err)
		}
		return filepath.Clean(abs), nil
	}
	repo, err := paths.GlobalSourceRepo(installer.options.Home)
	if installer.options.Mode == ModeUninstall && errors.Is(err, paths.ErrSourceRepoUnusable) {
		repos, historyErr := installer.engineSyncPolicySourceRepos()
		if historyErr != nil {
			return "", fmt.Errorf("resolve recorded uninstall ownership: %w", historyErr)
		}
		if len(repos) != 0 {
			installer.say("  source clone unavailable at %s; using recorded ownership for uninstall", repos[0])
			return repos[0], nil
		}
	}
	return repo, err
}

// wireGlobalCommands links each top-level clone command into the store commands registry.
// Dead links are pruned separately by retireDeadRegistryLinks.
func (installer *engine) wireGlobalCommands() error {
	sourceRepo, err := installer.globalSourceRepoRoot()
	if err != nil {
		return fmt.Errorf("resolve global commands source repository: %w", err)
	}
	source := filepath.Join(sourceRepo, "templates", "global", "commands")
	entries, err := os.ReadDir(source)
	if errors.Is(err, fs.ErrNotExist) {
		installer.skip("global commands source absent at " + source + " (0 entries)")
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect global commands source %s: %w", source, err)
	}
	if len(entries) == 0 {
		installer.skip("global commands source empty at " + source + " (0 entries)")
		return nil
	}
	config := installer.options.ConfigDir
	target := filepath.Join(config, "commands")
	var failed error // one entry's failure costs only that entry's link
	for _, entry := range entries {
		failed = errors.Join(failed, installer.wireGlobalLink(
			filepath.Join(source, entry.Name()),
			filepath.Join(target, entry.Name()),
			sourceRepo,
			entry.IsDir(),
		))
	}
	return failed
}

// wireGlobalLink classifies target against source with the shared
// global-link machinery and reports/fixes it through this installer's own
// change/ok/skip transcript — the same ensureLink pattern (correct link is a
// no-op, anything else routed through installer.change so apply/dry-run
// agree), extended with the one rule ensureLink never needed: a target that
// is neither ours nor a link into the source repo is a conflict this
// installer refuses to touch.
func (installer *engine) wireGlobalLink(source, target, sourceRepoRoot string, isDir bool) error {
	kind := globallink.File
	if isDir {
		kind = globallink.Dir
	}
	state, found, err := globallink.ClassifyLink(target, source, sourceRepoRoot, kind)
	if err != nil {
		return fmt.Errorf("inspect global link %s: %w", target, err)
	}
	if state == globallink.Correct {
		installer.ok(target)
		return nil
	}
	message := globallink.DescribeState(state, target, source, found)
	if state == globallink.Conflict {
		if found == "" {
			message += "; a real entry that is not a copy of " + source
		}
		installer.skip(message + "; preserved")
		return nil
	}
	return installer.change(message, func() error {
		return globallink.Apply(target, source, state)
	})
}

func (installer *engine) futureCommandSource() (string, func() error, error) {
	temporary, err := paths.MkdirTemp("install-command-plan", "plan-")
	if err != nil {
		return "", func() error { return nil }, fmt.Errorf("create Codex command plan root: %w", err)
	}
	cleanup := func() error {
		if err := os.RemoveAll(temporary); err != nil {
			return fmt.Errorf("remove Codex command plan root %s: %w", temporary, err)
		}
		return nil
	}
	fail := func(cause error) (string, func() error, error) {
		return "", func() error { return nil }, errors.Join(cause, cleanup())
	}
	source := filepath.Join(installer.options.Home, ".claude", "commands")
	target := filepath.Join(temporary, ".claude", "commands")
	if _, err := os.Lstat(source); err == nil {
		if err := copyCommandPlanTree(source, target); err != nil {
			return fail(fmt.Errorf("stage current Claude commands for preview: %w", err))
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fail(fmt.Errorf("inspect Claude commands for preview: %w", err))
	}
	if err := installer.stageGlobalCommandPlan(target); err != nil {
		return fail(err)
	}
	// A command the retired lists' configFiles name is gone before engine-sync
	// applies (retirePredecessors); a failed read is deferred once by Run and
	// Generate (deferRetiredListsFailure).
	lists, _ := installer.retiredLists()
	for _, file := range lists.ConfigFiles {
		name, isCommand := strings.CutPrefix(file.Path, "commands/")
		if !isCommand {
			continue
		}
		matches, err := filepath.Glob(filepath.Join(target, filepath.FromSlash(name)))
		if err != nil {
			return fail(fmt.Errorf("match retired command %s in the command preview: %w", file.Path, err))
		}
		for _, match := range matches {
			if err := os.RemoveAll(match); err != nil {
				return fail(fmt.Errorf("retire %s from command preview: %w", match, err))
			}
		}
	}
	if err := os.RemoveAll(filepath.Join(target, "swap.md")); err != nil {
		return fail(fmt.Errorf("retire swap.md from command preview: %w", err))
	}
	return temporary, cleanup, nil
}

// stageGlobalCommandPlan snapshots the clone entries wireGlobalCommands would
// link, preserving the registry entries that its shared classifier refuses.
func (installer *engine) stageGlobalCommandPlan(target string) error {
	sourceRepo, err := installer.globalSourceRepoRoot()
	if err != nil {
		return fmt.Errorf("resolve global commands source repository for preview: %w", err)
	}
	source := filepath.Join(sourceRepo, "templates", "global", "commands")
	entries, err := os.ReadDir(source)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect global commands source for preview %s: %w", source, err)
	}
	for _, entry := range entries {
		kind := globallink.File
		if entry.IsDir() {
			kind = globallink.Dir
		}
		commandSource := filepath.Join(source, entry.Name())
		commandTarget := filepath.Join(installer.options.ConfigDir, "commands", entry.Name())
		state, _, err := globallink.ClassifyLink(commandTarget, commandSource, sourceRepo, kind)
		if err != nil {
			return fmt.Errorf("inspect global command for preview %s: %w", commandTarget, err)
		}
		if state == globallink.Conflict {
			continue
		}
		staged := filepath.Join(target, entry.Name())
		if err := os.RemoveAll(staged); err != nil {
			return fmt.Errorf("replace global command in preview %s: %w", staged, err)
		}
		if err := copyPlanTree(commandSource, staged); err != nil {
			return fmt.Errorf("stage global command for preview %s: %w", commandSource, err)
		}
	}
	return nil
}

// copyCommandPlanTree snapshots the current command source while omitting the
// retired top-level swap command (swap.md) and a link stage an interrupted
// install left behind (atomicfile.LinkStagePrefix: after a crash mid-swap it
// is the displaced directory copy); copyPlanTree skips any dangling link, so a
// link the install is about to prune never fails the preview.
func copyCommandPlanTree(source, target string) error {
	if err := os.MkdirAll(target, 0o700); err != nil {
		return err
	}
	entries, err := os.ReadDir(source)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Name() == "swap.md" || strings.HasPrefix(entry.Name(), atomicfile.LinkStagePrefix) {
			continue
		}
		if err := copyPlanTree(filepath.Join(source, entry.Name()), filepath.Join(target, entry.Name())); err != nil {
			return err
		}
	}
	return nil
}

func copyPlanTree(source, target string) error {
	info, err := os.Lstat(source)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		resolved, err := filepath.EvalSymlinks(source)
		if err != nil {
			// A dangling link is exactly what this install is about to prune, so
			// the preview must skip it rather than abort before the prune runs.
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		return copyPlanTree(resolved, target)
	}
	if info.IsDir() {
		if err := os.MkdirAll(target, 0o700); err != nil {
			return err
		}
		entries, err := os.ReadDir(source)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if err := copyPlanTree(
				filepath.Join(source, entry.Name()),
				filepath.Join(target, entry.Name()),
			); err != nil {
				return err
			}
		}
		return nil
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("unsupported command source mode %s", info.Mode())
	}
	content, err := os.ReadFile(source)
	if err != nil {
		return err
	}
	return atomicfile.Write(target, content, info.Mode().Perm())
}

func (installer *engine) uninstall(ctx context.Context) error {
	// Recover instruction ownership before MCP edits the shared config.
	if err := installer.wireOpenCodeInstructions(); err != nil {
		return err
	}
	if err := installer.wireOpenCodePlugins(); err != nil {
		return err
	}
	if err := installer.themeSyncOff(ctx); err != nil {
		return err
	}
	installer.uninstallThemes()
	if err := installer.uninstallVSCodeThemes(); err != nil {
		return err
	}
	if err := installer.removeRumdlUserConfig(); err != nil {
		return err
	}
	assets, err := assetFiles(installer.options.jobScheduler())
	if err != nil {
		return fmt.Errorf("enumerate embedded install assets: %w", err)
	}
	if err := installer.unwireClaudeLauncher(); err != nil {
		return err
	}
	if err := installer.ensureClaudeEnv(true); err != nil {
		return err
	}
	installer.deferFailure(installer.unwireClaudeSettings(ctx))
	installer.deferFailure(installer.wireAdoptedProjects())
	if err := installer.unwireHostOverlays(); err != nil {
		return err
	}
	if err := installer.retireEmbeddedAssets(); err != nil {
		return err
	}
	// Before engine-sync retires the Codex mirror: unwiring the Claude registries first means no
	// global is recompiled for an install that is going away.
	if err := installer.unwireGlobalRegistries(); err != nil {
		return err
	}
	if err := installer.retireDeadRegistryLinks(); err != nil {
		return err
	}
	// Deferred, as install defers them: a failing engine-sync step must not
	// leave the launch agent loaded and the machine targets wired.
	installer.deferFailure(installer.wireEngineSyncGlobal())
	installer.deferFailure(installer.retireEngineSyncFile())
	installer.deferFailure(installer.unwireEngineSyncPathLink())
	if err := installer.options.jobScheduler().unwireAgents(ctx, installer); err != nil {
		return err
	}
	// Last, on every OS: the theme follower's agent went with `pfm theme off`
	// above, and `pfm theme` stages the launcher wherever it runs.
	if err := installer.unwireAgentLauncher(); err != nil {
		return err
	}
	// Deferred: a record left behind must not leave the service running.
	installer.deferFailure(installer.removeStatuslineStamp())
	managerAvailable := installer.options.jobScheduler().managerAvailable(ctx, installer)
	if managerAvailable && installer.apply {
		// systemctl disables none of the units it is named when one has no unit file, and the chat MCP unit
		// exists only where the chat server is enabled. The units stop before they are disabled: disabling
		// a linked timer reloads the manager while it still runs, it loses its service and stays failed.
		units := []string{nameSyncPathUnit, nameSyncTimerUnit, scheduleTimerUnit}
		for _, name := range []string{mcpUnitName, statuslineUnitName} {
			if _, err := os.Lstat(filepath.Join(paths.SystemdUserDir(installer.options.Home), name)); err == nil {
				units = append(units, name)
			}
		}
		installer.runSystemctl(ctx, append([]string{"stop"}, units...)...)
		installer.runSystemctl(ctx, append([]string{"disable"}, units...)...)
	}
	if _, err := installer.retireUnitEnablements(
		paths.SystemdUserDir(installer.options.Home),
		installer.retiredUnitNames(),
	); err != nil {
		return err
	}
	if _, err := installer.retireRenamedUnits(
		ctx, paths.SystemdUserDir(installer.options.Home), managerAvailable,
	); err != nil {
		return err
	}
	for _, enablement := range unitEnablements {
		target := filepath.Join(paths.SystemdUserDir(installer.options.Home), enablement.wants, enablement.unit)
		if err := installer.unlinkOne(target); err != nil {
			return err
		}
	}
	for _, name := range append(append([]string(nil), unitNames...), mcpUnitName) {
		if err := installer.unlinkOne(
			filepath.Join(paths.SystemdUserDir(installer.options.Home), name),
		); err != nil {
			return err
		}
	}
	if managerAvailable && installer.apply {
		installer.runSystemctl(ctx, "daemon-reload")
	}
	installer.deferFailure(installer.wireCodexHooks())
	if err := installer.wireMCP(); err != nil {
		return err
	}
	if err := installer.removeCodexDeveloperInstructions(); err != nil {
		return err
	}
	if err := installer.wireShell(true); err != nil {
		return err
	}
	if err := installer.wireHerdrShell(true); err != nil {
		return err
	}
	if err := installer.wireHerdrKeys(true); err != nil {
		return err
	}
	installer.deferFailure(installer.wireLoginDefault(true))
	if err := installer.wireVSCode(); err != nil {
		return err
	}
	if err := installer.removeManagedAssets(assets); err != nil {
		return err
	}
	if installer.apply {
		if err := installer.removeUpdateMetadata(); err != nil {
			return err
		}
	}
	return nil
}

func (installer *engine) say(format string, arguments ...any) {
	if installer.outputErr != nil {
		return
	}
	_, installer.outputErr = fmt.Fprintf(installer.options.Stdout, format+"\n", arguments...)
}

func (installer *engine) change(message string, action func() error) error {
	installer.say("  change  %s", message)
	installer.report.Changed++
	if !installer.apply || action == nil {
		installer.record("change", message, nil)
		return nil
	}
	err := action()
	installer.record("change", message, err)
	return err
}

// changeDescription selects the message installer.change reports for a
// conditional rewrite: "create" when nothing existed to back up, and
// "rewrite ... (backup preserved)" only when a backup will actually be
// written. Callers must pass the SAME existed value that gates the backup —
// deriving it a second, independent way is how the message and the write it
// describes drift apart.
func changeDescription(path string, existed bool) string {
	if !existed {
		return "create " + path
	}
	return "rewrite " + path + " (backup preserved)"
}

func (installer *engine) ok(message string) {
	installer.say("  ok      %s", message)
	installer.report.OK++
	installer.record("ok", message, nil)
}

// warn reports a step pfm carried on past, with the error behind it when there is one.
func (installer *engine) warn(message string, err error) {
	installer.say("  warn    %s", message)
	installer.record("warn", message, err)
}

func (installer *engine) skip(message string) {
	installer.say("  skip    %s", message)
	installer.report.Skipped++
	installer.record("skip", message, nil)
}

func (installer *engine) stageAssets(assets []assetFile) (bool, error) {
	installer.say("embedded assets -> %s", installer.managedRoot)
	systemdChanged := false
	for _, asset := range assets {
		if mcpSchedulerAsset(asset.path) && !installer.options.MCPEnabled[chatName] {
			continue
		}
		content, err := readAsset(asset.path)
		if err != nil {
			return false, fmt.Errorf("read embedded asset %s: %w", asset.path, err)
		}
		switch {
		case asset.path == vscodeExtensionSource+"/package.json":
			content, err = renderVSCodeExtensionManifest(content, installer.vscodeThemes)
		case asset.path == "systemd/"+nameSyncTimerUnit:
			content, err = renderNameSyncTimerAsset(content, installer.options)
		case strings.HasPrefix(asset.path, "systemd/"):
			content, err = renderServiceEnv(content, installer.options.Home)
		}
		if err != nil {
			return false, fmt.Errorf("render embedded asset %s: %w", asset.path, err)
		}
		target := filepath.Join(installer.managedRoot, filepath.FromSlash(asset.path))
		if sameFile(target, content, asset.mode) {
			installer.ok(target)
			continue
		}
		if strings.HasPrefix(asset.path, "systemd/") {
			systemdChanged = true
		}
		if err := installer.change("write "+target, func() error {
			return atomicfile.Write(target, content, asset.mode)
		}); err != nil {
			return false, err
		}
	}
	if !installer.options.MCPEnabled[chatName] {
		for _, relative := range []string{"systemd/pfm-mcp.service", "launchd/com.professor.pfm.mcp.plist"} {
			mcpAsset := filepath.Join(installer.managedRoot, filepath.FromSlash(relative))
			if _, err := os.Lstat(mcpAsset); err == nil {
				message := fmt.Sprintf(
					"remove %s (chat MCP server is disabled in %s)",
					mcpAsset,
					installer.options.MCPConfigPath,
				)
				if err := installer.change(message, func() error {
					return os.Remove(mcpAsset)
				}); err != nil {
					return false, err
				}
				systemdChanged = systemdChanged || strings.HasPrefix(relative, "systemd/")
			} else if !errors.Is(err, fs.ErrNotExist) {
				return false, err
			}
		}
	}
	installer.say("")
	return systemdChanged, nil
}

func (installer *engine) removeManagedAssets(assets []assetFile) error {
	installer.say("managed assets -> %s", installer.managedRoot)
	for _, asset := range assets {
		target := filepath.Join(installer.managedRoot, filepath.FromSlash(asset.path))
		if _, err := os.Lstat(target); errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			return err
		}
		if err := installer.change("remove "+target, func() error { return os.Remove(target) }); err != nil {
			return err
		}
	}
	if installer.apply {
		directories := make(map[string]bool)
		for _, asset := range assets {
			for directory := filepath.Dir(filepath.Join(installer.managedRoot, filepath.FromSlash(asset.path))); strings.HasPrefix(directory, installer.managedRoot); directory = filepath.Dir(directory) {
				if directory == installer.managedRoot {
					break
				}
				directories[directory] = true
			}
		}
		ordered := make([]string, 0, len(directories))
		for directory := range directories {
			ordered = append(ordered, directory)
		}
		sort.Slice(ordered, func(left, right int) bool {
			return strings.Count(ordered[left], string(filepath.Separator)) >
				strings.Count(ordered[right], string(filepath.Separator))
		})
		for _, directory := range ordered {
			if err := os.Remove(
				directory,
			); err != nil && !errors.Is(err, fs.ErrNotExist) &&
				!errors.Is(err, fs.ErrInvalid) {
				installer.skip("leave non-empty managed directory " + directory + ": " + err.Error())
			}
		}
	}
	return nil
}

func (installer *engine) ensureLink(source, target string) (bool, error) {
	if installer.apply && installer.managedRoot != "" && withinGlobalSource(source, installer.managedRoot) {
		if _, err := os.Stat(source); err != nil {
			return false, fmt.Errorf("managed source not published %s: %w", source, err)
		}
	}
	if current, linked := resolvedLink(target); linked && current == filepath.Clean(source) {
		installer.ok(target)
		return false, nil
	}
	info, err := os.Lstat(target)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	description := "link " + target + " -> " + source
	backup := ""
	if info != nil && info.Mode()&os.ModeSymlink == 0 {
		backup = availableBackup(target, installer.stamp)
	}
	return true, installer.change(description, func() error {
		if installer.managedRoot != "" && withinGlobalSource(source, installer.managedRoot) {
			if _, err := os.Stat(source); err != nil {
				return fmt.Errorf("managed source not published %s: %w", source, err)
			}
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return err
		}
		if info != nil {
			if backup == "" {
				if err := os.Remove(target); err != nil {
					return err
				}
			} else {
				if err := os.Rename(target, backup); err != nil {
					return fmt.Errorf("backup %s to %s: %w", target, backup, err)
				}
			}
		}
		return os.Symlink(source, target)
	})
}

func (installer *engine) unlinkOne(target string) error {
	_, linked := resolvedLink(target)
	if !linked {
		installer.skip(target + " is not an installed link")
		return nil
	}
	backup := newestBackup(target)
	if backup == "" {
		return installer.change("remove "+target, func() error { return os.Remove(target) })
	}
	message := "restore " + target + " from " + filepath.Base(backup)
	return installer.change(message, func() error {
		if err := os.Remove(target); err != nil {
			return err
		}
		return os.Rename(backup, target)
	})
}

func (installer *engine) retire(path, reason string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.IsDir() && info.Mode()&os.ModeSymlink == 0 {
		return fmt.Errorf("refuse to retire directory %s", path)
	}
	installer.markRemoved(path)
	return installer.change("retire "+path+" ("+reason+")", func() error {
		return os.Remove(path)
	})
}

// hostOverlayScripts names the assets/bin/* scripts pfm install owns end to
// end as HOST overlays — materialized like every other embedded asset by
// stageAssets, then symlinked at their contracted ~/.local/bin/NAME so a
// human or a cron unit can invoke them by that one name:
//   - pfm-statusline: the context-gauge overlay over `pfm statusline`.
//   - tmux-title-renudge: the OSC-title re-emitter the pfm-name-sync
//     systemd/launchd trio fires on a timer.
//
// Unlike the Claude launcher, an overlay has no displaced native binary to
// record and restore — the previous destination (a wrong symlink or a stale
// regular file) is simply superseded, the same idempotent replace-or-leave
// ensureLink already gives every command and skill link.
var hostOverlayScripts = []string{"pfm-statusline", "tmux-title-renudge"}

func managedHostOverlay(home, name string) string {
	return filepath.Join(home, ".local", "share", "pfm", "install", "bin", name)
}

func canonicalHostOverlay(home, name string) string {
	return filepath.Join(home, ".local", "bin", name)
}

// HostOverlayState mirrors LauncherState for the two host-overlay scripts.
type HostOverlayState string

const (
	HostOverlayOK        HostOverlayState = "ok"
	HostOverlayMissing   HostOverlayState = "missing"
	HostOverlayDisplaced HostOverlayState = "displaced"
)

// HostOverlayStatus is one contracted overlay's canonical-symlink state.
type HostOverlayStatus struct {
	Name   string
	State  HostOverlayState
	Target string
}

// InspectHostOverlays reports the canonical ~/.local/bin/NAME symlink state
// of every installer-owned host overlay script, in the OK/missing/displaced
// vocabulary inspectClaudeLauncher uses: an absent link is missing; a link
// (or a non-symlink file) that does not resolve to the managed copy is
// displaced; only a link that resolves to exactly the managed copy is ok.
func InspectHostOverlays(home string) []HostOverlayStatus {
	statuses := make([]HostOverlayStatus, 0, len(hostOverlayScripts))
	for _, name := range hostOverlayScripts {
		canonical := canonicalHostOverlay(home, name)
		managed := managedHostOverlay(home, name)
		target, linked := resolvedLink(canonical)
		switch {
		case !linked:
			state := HostOverlayMissing
			if _, err := os.Lstat(canonical); err == nil {
				state = HostOverlayDisplaced
			}
			statuses = append(statuses, HostOverlayStatus{Name: name, State: state, Target: canonical})
		case target != filepath.Clean(managed):
			statuses = append(statuses, HostOverlayStatus{Name: name, State: HostOverlayDisplaced, Target: target})
		default:
			statuses = append(statuses, HostOverlayStatus{Name: name, State: HostOverlayOK, Target: target})
		}
	}
	return statuses
}

// wireHostOverlays links the two contracted ~/.local/bin overlay scripts to
// their managed copies. stageAssets already wrote the managed copies
// themselves (they are ordinary embedded assets); this is the one step
// stageAssets does not do on its own, same division of labor as
// wireClaudeLauncher over the managed Claude binary.
func (installer *engine) wireHostOverlays() error {
	installer.say("host overlays -> %s", filepath.Join(installer.options.Home, ".local", "bin"))
	for _, name := range hostOverlayScripts {
		if _, err := installer.ensureLink(
			managedHostOverlay(installer.options.Home, name),
			canonicalHostOverlay(installer.options.Home, name),
		); err != nil {
			return err
		}
	}
	installer.say("")
	return nil
}

func (installer *engine) unwireHostOverlays() error {
	installer.say("host overlays -> %s", filepath.Join(installer.options.Home, ".local", "bin"))
	for _, name := range hostOverlayScripts {
		if err := installer.unlinkOne(canonicalHostOverlay(installer.options.Home, name)); err != nil {
			return err
		}
	}
	installer.say("")
	return nil
}

func (installer *engine) recordedProfessorSourceRepos() ([]string, error) {
	repos := make([]string, 0, 2)
	seen := map[string]bool{}
	add := func(repo string) {
		repo = paths.PhysicalPath(filepath.Clean(strings.TrimSpace(repo)))
		if repo != "." && !seen[repo] {
			seen[repo] = true
			repos = append(repos, repo)
		}
	}
	add(installer.options.SourceRepo)
	marker := paths.SourceRepoPath(installer.options.Home)
	if _, err := os.Lstat(marker); errors.Is(err, fs.ErrNotExist) {
		return repos, nil
	} else if err != nil {
		return nil, fmt.Errorf("inspect source repository marker for registry-ownership check: %w", err)
	}
	repo, err := paths.ReadSourceRepoMarker(installer.options.Home)
	if err != nil {
		return nil, fmt.Errorf("read source repository marker for registry-ownership check: %w", err)
	}
	add(repo)
	return repos, nil
}

// retireEmptyDirTolerant removes path only once it has actually turned out
// empty. Unlike retireEmptyDir, a directory left non-empty is a
// routine, visible skip rather than a hard failure — the same tolerant
// os.Remove-and-skip idiom removeManagedAssets uses for its own directory
// sweep, appropriate wherever content the operator (not this installer)
// controls can legitimately remain.
func (installer *engine) retireEmptyDirTolerant(path string) error {
	if !installer.apply {
		return nil
	}
	if err := os.Remove(path); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		installer.skip("leave non-empty directory " + path + ": " + err.Error())
		return nil
	}
	installer.ok("removed empty " + path)
	return nil
}

var unitNames = []string{
	nameSyncPathUnit,
	"pfm-name-sync.service",
	nameSyncTimerUnit,
	scheduleServiceUnit,
	scheduleTimerUnit,
	statuslineUnitName,
}

const (
	mcpUnitName         = "pfm-mcp.service"
	systemdDefaultWants = "default.target.wants"
)

// retiredUnitNames are the units pfm renamed away from (the retired lists'
// units). A failed read is deferred once by Run.
func (installer *engine) retiredUnitNames() []string {
	lists, _ := installer.retiredLists()
	return lists.Units
}

var unitEnablements = []struct {
	unit  string
	wants string
}{
	{unit: nameSyncPathUnit, wants: systemdDefaultWants},
	{unit: nameSyncTimerUnit, wants: "timers.target.wants"},
	{unit: scheduleTimerUnit, wants: "timers.target.wants"},
	{unit: mcpUnitName, wants: systemdDefaultWants},
	{unit: statuslineUnitName, wants: systemdDefaultWants},
}

// retireRenamedUnits disables each unit pfm renamed away from (a unit file in
// directory or one the manager still knows) and unlinks its file, reporting
// whether a file was removed. Install and uninstall both retire them.
func (installer *engine) retireRenamedUnits(
	ctx context.Context,
	directory string,
	managerAvailable bool,
) (bool, error) {
	changed := false
	for _, name := range installer.retiredUnitNames() {
		target := filepath.Join(directory, name)
		_, statErr := os.Lstat(target)
		if statErr != nil && !errors.Is(statErr, fs.ErrNotExist) {
			return changed, fmt.Errorf("inspect retired unit %s: %w", target, statErr)
		}
		known := statErr == nil
		if managerAvailable && !known {
			known = installer.unitKnown(ctx, name)
		}
		if !known {
			continue
		}
		if managerAvailable && installer.apply {
			installer.runSystemctl(ctx, "disable", "--now", name)
			installer.runSystemctl(ctx, "reset-failed", name)
		}
		if statErr == nil {
			if err := installer.retire(target, "superseded by a renamed pfm unit"); err != nil {
				return changed, err
			}
			changed = true
		}
	}
	return changed, nil
}

func (installer *engine) wireUnits(ctx context.Context) (bool, error) {
	directory := paths.SystemdUserDir(installer.options.Home)
	installer.say("systemd user units -> %s", directory)
	managerAvailable := installer.userManagerAvailable(ctx)
	changed := false
	enablementChanged, err := installer.retireUnitEnablements(directory, installer.retiredUnitNames())
	if err != nil {
		return false, err
	}
	changed = changed || enablementChanged
	retiredChanged, err := installer.retireRenamedUnits(ctx, directory, managerAvailable)
	if err != nil {
		return false, err
	}
	changed = changed || retiredChanged
	managedNames := append([]string(nil), unitNames...)
	if installer.options.MCPEnabled[chatName] {
		managedNames = append(managedNames, mcpUnitName)
	} else {
		mcpTarget := filepath.Join(directory, mcpUnitName)
		if _, err := os.Lstat(mcpTarget); err == nil {
			if managerAvailable && installer.apply {
				installer.runSystemctl(ctx, "disable", "--now", mcpUnitName)
			}
			if err := installer.unlinkOne(mcpTarget); err != nil {
				return false, err
			}
			changed = true
		} else if !errors.Is(err, fs.ErrNotExist) {
			return false, err
		}
	}
	for _, name := range managedNames {
		source := filepath.Join(installer.managedRoot, "systemd", name)
		target := filepath.Join(directory, name)
		linkChanged, err := installer.ensureLink(source, target)
		if err != nil {
			return false, err
		}
		changed = changed || linkChanged
	}
	for _, enablement := range unitEnablements {
		source := filepath.Join(directory, enablement.unit)
		target := filepath.Join(directory, enablement.wants, enablement.unit)
		if enablement.unit == mcpUnitName && !installer.options.MCPEnabled[chatName] {
			info, err := os.Lstat(target)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return false, err
			}
			if info.Mode()&os.ModeSymlink == 0 {
				installer.skip("unexpected non-symlink MCP enablement left untouched: " + target)
				continue
			}
			if err := installer.change("remove "+target, func() error {
				return os.Remove(target)
			}); err != nil {
				return false, err
			}
			changed = true
			continue
		}
		linkChanged, err := installer.ensureLink(source, target)
		if err != nil {
			return false, err
		}
		changed = changed || linkChanged
	}
	if !managerAvailable {
		installer.skip("systemd --user unavailable; units are staged and enabled for next login but not started now")
	}
	installer.say("")
	return changed, nil
}

func (installer *engine) retireUnitEnablements(directory string, names []string) (bool, error) {
	changed := false
	for _, wants := range []string{systemdDefaultWants, "timers.target.wants"} {
		for _, name := range names {
			target := filepath.Join(directory, wants, name)
			info, err := os.Lstat(target)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return false, fmt.Errorf("inspect retired enablement %s: %w", target, err)
			}
			if info.Mode()&os.ModeSymlink == 0 {
				installer.skip("unexpected non-symlink retired enablement left untouched: " + target)
				continue
			}
			if err := installer.retire(target, "superseded systemd enablement"); err != nil {
				return false, err
			}
			changed = true
		}
	}
	return changed, nil
}

// reloadUnits starts and enables the units; the manager rereads its files only
// when one changed.
func (installer *engine) reloadUnits(ctx context.Context, changed bool) {
	if !installer.apply || !installer.userManagerAvailable(ctx) {
		return
	}
	if changed {
		installer.runSystemctl(ctx, "daemon-reload")
	}
	enablements := [][]string{{nameSyncPathUnit, nameSyncTimerUnit, scheduleTimerUnit}, {statuslineUnitName}}
	if installer.options.MCPEnabled[chatName] {
		enablements = append(enablements, []string{mcpUnitName})
	}
	for _, units := range enablements {
		args := append([]string{"enable", "--now"}, units...)
		if err := installer.userSystemctl(ctx, args...).Err(); err != nil {
			installer.deferFailure(installer.fail(
				fmt.Errorf("systemctl --user enable --now %s: %w", strings.Join(units, " "), err),
			))
		}
	}
	// Enabling a timer is not evidence that it is ticking. A silent failed
	// start would strand every due wake until another install repaired it.
	state, err := fleetUnitState(ctx, installer.options.Runner, scheduleTimerUnit)
	if err != nil {
		installer.deferFailure(installer.fail(fmt.Errorf("verify schedule timer after enable --now: %w", err)))
	} else if state != unitStateActive {
		installer.deferFailure(installer.fail(fmt.Errorf(
			"schedule timer %s is %s after enable --now; due wakes will not run", scheduleTimerUnit, state,
		)))
	}
}

func (installer *engine) userManagerAvailable(ctx context.Context) bool {
	return installer.userSystemctl(ctx, "show-environment").OK()
}

// restartMCPUnit restarts pfm-mcp.service, waits the settle and verifies it
// came back active; a restart that fails or does not come back is an error,
// reported at once, never a skip.
func (installer *engine) restartMCPUnit(ctx context.Context) error {
	err := installer.userSystemctl(ctx, "restart", mcpUnitName).Err()
	if err != nil {
		err = fmt.Errorf("systemctl --user restart %s: %w", mcpUnitName, err)
	} else {
		installer.pause(fleetUnitSettle)
		err = verifyFleetUnitsActive(ctx, installer.options.Runner, []string{mcpUnitName})
	}
	if err != nil {
		return installer.fail(err)
	}
	installer.ok("systemctl --user restart " + mcpUnitName)
	return nil
}

func (installer *engine) unitKnown(ctx context.Context, unit string) bool {
	for _, command := range []string{"is-active", "is-enabled", "is-failed"} {
		if installer.userSystemctl(ctx, command, "--quiet", unit).OK() {
			return true
		}
	}
	return false
}

func (installer *engine) runSystemctl(ctx context.Context, arguments ...string) {
	if answer := installer.userSystemctl(ctx, arguments...); !answer.OK() {
		installer.skip(answer.Command() + " failed: " + answer.Err().Error())
	}
}

func (installer *engine) writeSettingsHookOwnership(
	path string,
	existing []byte,
	ownership map[string]settingsHookCounts,
) error {
	if len(ownership) == 0 {
		if len(existing) == 0 {
			installer.ok(path)
			return nil
		}
		return installer.change("remove "+path, func() error { return os.Remove(path) })
	}
	same, encoded, err := sameSettingsHookOwnership(existing, ownership)
	if err != nil {
		return err
	}
	if same && sameFile(path, encoded, 0o600) {
		installer.ok(path)
		return nil
	}
	return installer.change("write "+path, func() error {
		return atomicfile.Write(path, encoded, 0o600)
	})
}

func (installer *engine) codexHomes() []string {
	return ResolveCodexHomes(installer.options.Home, installer.options.CodexHomes)
}

// ResolveCodexHomes is the one rule install and doctor share for which Codex
// homes exist: a nil roster is the legacy single ~/.codex; a non-nil one, even
// empty (config.CodexHomes, --skip-engine codex), is exactly the homes named.
func ResolveCodexHomes(home string, roster []string) []string {
	if roster == nil {
		return []string{filepath.Join(home, ".codex")}
	}
	return roster
}

func (installer *engine) wireShell(uninstall bool) error {
	zshrc := filepath.Join(installer.options.Home, ".zshrc")
	// The clone being installed wins: a first install records the marker
	// only later in this same run.
	repo := strings.TrimSpace(installer.options.SourceRepo)
	if !uninstall && repo == "" {
		var err error
		repo, err = paths.ReadSourceRepoMarker(installer.options.Home)
		if errors.Is(err, paths.ErrNoSourceRepoMarker) {
			repo, err = paths.GlobalSourceRepo(installer.options.Home)
			if err != nil {
				installer.skip("zshrc: " + err.Error() + " — rerun pfm install --yes from inside your Professor clone")
				return nil
			}
			shim := filepath.Join(repo, "pfm", "internal", "installer", "assets", "shim", "pfm.zsh")
			if _, err := os.Stat(shim); errors.Is(err, fs.ErrNotExist) {
				installer.skip("zshrc: no source repo recorded and " + shim + " does not exist")
				return nil
			} else if err != nil {
				return fmt.Errorf("inspect fallback shell shim %s: %w", shim, err)
			}
		} else if err != nil {
			installer.skip("zshrc: " + err.Error() + " — rerun pfm install --yes from inside your Professor clone")
			return nil
		}
	}
	shim := filepath.Join(repo, "pfm", "internal", "installer", "assets", "shim", "pfm.zsh")
	wanted := sourceLine(shim)
	raw, err := os.ReadFile(zshrc)
	if errors.Is(err, fs.ErrNotExist) {
		raw = nil
	} else if err != nil {
		return err
	}
	if !uninstall {
		installer.reportEarlyFleetCalls(string(raw))
	}
	updated := rewriteZshrc(string(raw), wanted, uninstall)
	if string(raw) == updated {
		installer.ok(zshrc + " source line")
		return nil
	}
	description := "rewrite " + zshrc + " (backup preserved)"
	if len(raw) == 0 {
		description = "create " + zshrc
	}
	backup := ""
	if len(raw) > 0 {
		backup = availableBackup(zshrc, installer.stamp)
	}
	return installer.change(description, func() error {
		if len(raw) > 0 {
			if err := copyBackup(zshrc, backup); err != nil {
				return err
			}
		}
		if uninstall && updated == "" {
			return os.Remove(zshrc)
		}
		return atomicfile.Write(zshrc, []byte(updated), 0o600)
	})
}

// reportEarlyFleetCalls names a fleet command CALLED above the source line — a
// class that cannot announce itself, because `cc` and `cx` are names the system
// already owns. It only reports: a line of the operator's own shell that is not
// ours is never rewritten from here.
func (installer *engine) reportEarlyFleetCalls(content string) {
	early := earlyFleetCalls(content)
	if len(early) == 0 {
		installer.ok("nothing above the source line calls a fleet command")
		return
	}
	installer.skip("a fleet command runs ABOVE the source line, where it does not exist yet:")
	for _, line := range early {
		installer.say("          %s", line)
	}
	installer.say("          There, `cc` is /usr/bin/cc — the C compiler — not this fleet.")
	installer.say("          Replace retired cc* calls with pfm BELOW the source line. For a terminal profile that")
	installer.say("          opens the picker on launch, delete them instead and set PFM_AUTO_OPEN=pfm in")
	installer.say("          the profile's env: the shim runs that hook itself, last, once the")
	installer.say("          launchers are defined.")
}

// retireRenamedGlobalAgents deletes a stale pre-rename identity from the
// global claude agent registry — but only when the file is unambiguously
// the installer's own leftover, never a user's own agent that happens to
// reuse the retired filename:
//   - a symlink retires only when it targets a known Professor source;
//     unrelated personal links are preserved, including dangling ones;
//   - a regular file retires only when its YAML frontmatter `name:` field
//     still reads the retired name — the exact field engine-sync's global step
//     keys the compiled TOML and the registry identity on, so a user who
//     repurposed the filename for their own agent (and so changed its
//     frontmatter name) is left alone, untouched and unreported.
func (installer *engine) retireRenamedGlobalAgents() error {
	repos, err := installer.recordedProfessorSourceRepos()
	if err != nil {
		installer.skip("renamed global agents skipped: " + err.Error() +
			" — rerun pfm install --yes from inside your Professor clone")
		return nil
	}
	repos = append(repos, filepath.Join(installer.options.Home, ".professor"))
	config := installer.options.ConfigDir
	// The retired lists' globalAgents: the OLD name of each renamed global
	// agent, left as {config}/agents/OLD.md once runGlobalAgents stops visiting
	// it. A failed read is deferred once by Run.
	lists, _ := installer.retiredLists()
	for _, agent := range lists.GlobalAgents {
		path := filepath.Join(config, "agents", agent+".md")
		info, err := os.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("inspect retired global agent %s: %w", path, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			if !filepath.IsAbs(target) {
				target = filepath.Join(filepath.Dir(path), target)
			}
			owned := false
			for _, repo := range repos {
				if filepath.Clean(target) == filepath.Join(repo, "templates", "global", "agents", agent+".md") {
					owned = true
				}
			}
			if !owned {
				installer.skip(path + " is an unrelated personal agent link — left alone")
				continue
			}
		} else {
			frontmatterName, readErr := claudeplugin.AgentFrontmatterName(path)
			if readErr != nil {
				return fmt.Errorf("read retired global agent %s: %w", path, readErr)
			}
			if frontmatterName != agent {
				installer.skip(
					path + " is not the retired " + agent + " agent (frontmatter name=" + frontmatterName + ") — left alone",
				)
				continue
			}
		}
		if err := installer.retire(path, "renamed global agent ("+agent+" -> current roster)"); err != nil {
			return err
		}
	}

	return nil
}
