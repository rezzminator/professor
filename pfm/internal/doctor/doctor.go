// Package doctor is pfm's health pass: one row per probe over config,
// engines, MCP, the index, crumbs, hooks, the harness prompt, and the
// external plugin runtime, with healthy, broken, and could-not-look kept distinct.
//
// chat_memory.go: the chat_memory rows, whether chat.memoryLimitGB is in force on every live chat.
// project_open_clock.go: the clock seam of the open-project ledger deadline.
// project_open_roots.go: the open-project ledger's roots, each chat cwd mapped to the baselined project owning it.
// remote_control_settings.go: the Claude settings files the remote_control rows read, env values as their text.
// crosschat.go: crosschat's own doctor rows, or one failure when the chat engine is missing or broken.
// herdr_claude.go: the herdr-integration row of each Claude settings store; herdr_omp.go: of each omp home.
// host_overlay.go: the host_overlay rows, one per contracted overlay symlink.
// claude_plugin_source.go: the claude_plugins source row, where Professor's plugins install from and what set it.
// plugin_doctors.go: which enabled, installed Professor plugins' own doctors run, folded into the tally.
// plugin_doctor_run.go: one plugin doctor's run, its lines kept or the FAIL line naming what broke it.
// plugin_doctor_window.go: from when a plugin doctor reads faults: the install entry or the copy's refresh.
// clone_checks.go: the professor clone's rows: pfm_build against VERSION and HEAD, then git_push and leak_terms.
// clone_leak_terms.go: the leak_terms row, the clone's private leak denylist the pre-push gate reads.
// git_push_check.go: the git_push row, whether git can push the clone's github.com origin.
// agent_tools.go: the agent-tool rows, each doctor.agentTools tool on the PATH a launched chat gets.
// ignore_plugins.go: the tally every row counts on, and doctor.ignorePlugins, the plugins no row judges.
// optional_deps.go: the deps_since_install row, an optional dependency that appeared since the last install.
// theme_ownership.go: the theme-unowned warning, a shipped theme install left alone renders no VS Code theme.
// herdr_keys.go: the herdr-keys row, each pfm Herdr mapping the config lacks.
// herdr_reload_rule.go: the herdr-reload-rule row, Herdr's Claude override and pfm's plugin-reload rule.
// claude_statusline.go: the claude.statusLine row, the configured status line command and whether it resolves.
// system_prompt_checks.go: each Claude account's system prompt mode, warned when the built fleet prompt is not injected.
// omp.go: the omp store row, whether each account's session files can be listed and read, omp.settings and callmeter's extension.
package doctor

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/action"
	"github.com/rezzminator/professor/pfm/internal/cli"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/enginesync"
	"github.com/rezzminator/professor/pfm/internal/fleet"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/hostcheck"
	"github.com/rezzminator/professor/pfm/internal/index"
	"github.com/rezzminator/professor/pfm/internal/installer"
	"github.com/rezzminator/professor/pfm/internal/kill"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/pricing/modelcost"
	"github.com/rezzminator/professor/pfm/internal/professor"
	"github.com/rezzminator/professor/pfm/internal/spawn"
	"github.com/rezzminator/professor/pfm/internal/stats"
	"github.com/rezzminator/professor/pfm/internal/store"
	"github.com/rezzminator/professor/pfm/internal/update"
)

const emptySummary = "none"

const (
	doctorCommand   = "doctor"
	indexCommand    = "index"
	headlessCommand = "headless"
	versionCommand  = "version"
)

// StateUnavailable is the stable diagnostic state for a probe that could not run.
const StateUnavailable = "unavailable"

// Dependencies are composition-root policies used by the doctor without
// importing the command package that owns them.
type Dependencies struct {
	ExpectedEngineCapabilities func(pfmengine.ID, []string) map[string]bool
	Clock                      clock.Clock
	Env                        paths.Env
	Runner                     deps.Runner
	Listen                     func(string, string) (net.Listener, error)
	// FetchPrices fetches the publishers' pricing pages for the price
	// refresh; nil fetches the real pages.
	FetchPrices func(context.Context) ([]modelcost.Catalog, error)
}

func normalizeDependencies(dependencies Dependencies) Dependencies {
	if dependencies.Clock == nil {
		dependencies.Clock = clock.Real
	}
	if dependencies.Env == nil {
		dependencies.Env = paths.OSEnv{}
	}
	if dependencies.Runner == nil {
		dependencies.Runner = obs.Runner(deps.RealRunner{})
	}
	if dependencies.Listen == nil {
		dependencies.Listen = net.Listen
	}
	return dependencies
}

// summarize prints the `doctor: failures=N` / `doctor: warnings=N` lines `pfm update` parses.
func (t *doctorTally) summarize(stdout io.Writer) {
	if t.failures > 0 {
		fmt.Fprintf(stdout, "doctor: failures=%d\n", t.failures)
	}
	if t.warnings > 0 {
		fmt.Fprintf(stdout, "doctor: warnings=%d\n", t.warnings)
	}
}

var DependencyProbeOverride func(context.Context, []deps.Entry, deps.ProbeOptions) []deps.Result

// Run performs one health pass and returns 0 clean, 1 warnings, 2 usage, or 3 failures.
func Run(
	args []string,
	stdout, stderr io.Writer,
	runtime config.Runtime,
	dependencies Dependencies,
) (exitCode int) {
	dependencies = normalizeDependencies(dependencies)
	flags := cli.NewFlagSet(
		doctorCommand,
		doctorUsage+"\n"+doctorStaleUsage,
		stderr,
	)
	verbose := flags.Bool("verbose", false, "write raw probe output under the pfm scratch dir (path printed)")
	projectUpdates := bindProjectUpdatesFlags(flags)
	stale := bindStaleFlags(flags)
	if code, ok := cli.ParseFlags(flags, args); !ok {
		return code
	}
	if flags.NArg() != 0 {
		flags.Usage()
		return 2
	}
	healthFlagSet := *verbose
	if code, handled := projectUpdates.dispatch(
		flags,
		healthFlagSet || stale.set(),
		runtime.Paths.Home,
		stdout,
	); handled {
		return code
	}
	if code, handled := stale.dispatch(flags, healthFlagSet, runtime, dependencies.Clock.Now(), stdout); handled {
		return code
	}
	resolved := runtime.Paths
	tally := &doctorTally{}
	if runtime.ConfigError != nil {
		// PrintConfig names the unreadable file without counting this failure again.
		tally.failures += printRow(stdout, "doctor: config error=%v\n", runtime.ConfigError)
	}
	configWarnings, configFailures := PrintConfig(stdout, runtime)
	tally.warnings += configWarnings
	tally.failures += configFailures
	tally.warnings += printDuplicateSeatLogins(stdout, runtime, dependencies.Env)
	tally.warnings += printPrices(stdout, runtime, dependencies)
	tally.warnings += printEngineDoctor(stdout, runtime.Config)
	tally.warnings += printOpenCodeStoreDoctor(context.Background(), stdout, runtime.Config)
	tally.warnings += printOMPStoreDoctor(stdout, runtime.Config)
	tally.warnings += PrintEngineCapabilities(stdout, dependencies)
	tally.warnings += PrintMCPClientCutover(stdout, runtime)
	// Read-only: doctor never creates or migrates a database (store.OpenWithoutMigrating),
	// and an open that fails is a row (printDatabaseDoctor), never the end of the run:
	// the host checks below carry the fix for a database doctor cannot open.
	database, databaseErr := store.OpenWithoutMigrating(context.Background(), store.WithWarningWriter(stderr))
	if database != nil {
		defer func() { cli.CloseResource(database, "doctor: close database", stderr, &exitCode) }()
	}
	ctx := context.Background()
	pathWarnings := pfmPathWarningsWithEnv(resolved.Home, dependencies.Env.Get("PATH"), dependencies.Env)
	for _, warning := range pathWarnings {
		fmt.Fprintf(stdout, "doctor: warning %s\n", warning)
		if strings.HasPrefix(warning, "pfm_path_resolves=") || strings.HasPrefix(warning, "pfm_hash_mismatch=") {
			fmt.Fprintf(
				stdout,
				"doctor: remediation: put %s first on PATH and remove or rebuild stale pfm copies\n",
				filepath.Join(resolved.Home, ".local", "bin"),
			)
		}
	}
	tally.warnings += len(pathWarnings)
	if len(pathWarnings) == 0 {
		fmt.Fprintln(stdout, "doctor: path canonical")
	}
	tally.warnings += printActivityLogDoctor(stdout, runtime, dependencies.Env)
	tally.warnings += printCostLedgerDoctor(stdout, runtime, dependencies.Env)
	tally.warnings += printSupervisionDoctor(ctx, stdout, dependencies, runtime)
	tally.warnings += printPrePushDoctor(ctx, stdout, resolved.Home, runtime.Config, dependencies.Runner)
	// One doctor.ignoreWarnings filter for the run: its unknown-ID rows print once.
	filter, unknownWarningIDs := newWarningFilter(stdout, runtime.Config)
	tally.warnings += unknownWarningIDs
	tally.warnings += printProfessorCloneDoctor(
		ctx, stdout, resolved.Home, currentPfmBuild(runtime.Version), dependencies.Runner, filter,
	)
	verboseDir := ""
	if *verbose {
		abs, err := filepath.Abs(filepath.Join(resolved.SIDDir, paths.SIDScratchDoctor))
		if err != nil {
			tally.failures += printRow(stdout, "doctor: verbose output dir unresolved error=%v\n", err)
		} else {
			verboseDir = abs
			fmt.Fprintf(stdout, "doctor: verbose output dir=%s\n", verboseDir)
		}
	}
	tally.warnings += printHarnessPromptDoctorWithDeps(
		context.Background(),
		stdout,
		resolved.Home,
		runtime.Config,
		verboseDir,
		dependencies,
	)
	tally.failures += PrintCodexDeveloperInstructions(stdout, resolved.Home, runtime.Config.CodexHomes())
	primaryAccount, primaryErr := fleet.PrimaryAccount(resolved, runtime.Config)
	if primaryErr != nil {
		tally.failures += printRow(stdout, "doctor: read primary account: %v\n", primaryErr)
	}
	tally.warnings += printSpawnAuditDoctorWithClock(
		context.Background(),
		stdout,
		resolved,
		runtime.Config,
		primaryAccount,
		dependencies.Clock,
	)
	// INFO only, and it adds no warnings: both title owners are legitimate.
	printTmuxTitlesDoctorWithClock(context.Background(), stdout, resolved, runtime.Config, dependencies.Clock)
	launcher, launcherErr := installer.InspectClaudeLauncher(resolved.Home)
	if launcherErr != nil {
		tally.failures += printRow(stdout, "doctor: launcher: unreadable error=%v — run pfm install\n", launcherErr)
	} else {
		switch launcher.State {
		case installer.LauncherOK:
			fmt.Fprintln(stdout, "doctor: launcher: ok (pfm owns Claude Code version retention — see claude-versions)")
		case installer.LauncherMissing:
			tally.failures += printRow(stdout, "doctor: launcher: missing — run pfm install\n")
		case installer.LauncherDisplaced:
			tally.failures += printRow(stdout, "doctor: launcher: DISPLACED by %s — run pfm install\n", launcher.Target)
		default:
			tally.failures += printRow(stdout, "doctor: launcher: unknown state=%s — run pfm install\n", launcher.State)
		}
	}
	primary, _ := runtime.Config.AccountByID(primaryAccount)
	vscodeWant := vscodeWantDir(runtime)
	tally.warnings += printIgnorableDoctor(stdout, filter, resolved.Home, vscodeWant, dependencies.Env)
	claudeVersionsWarnings, claudeVersionsFailures := printClaudeVersionsDoctor(
		stdout,
		resolved.Home,
		runtime.Config.Claude.Binary,
		gather.NewProcFS(resolved.ProcRoot),
	)
	tally.warnings += claudeVersionsWarnings
	tally.failures += claudeVersionsFailures
	tally.warnings += printClaudeStatusLineDoctor(stdout, runtime, dependencies.Runner)
	depWarnings, depFailures, claudeAbsent := PrintDependencies(ctx, stdout, resolved.Home,
		deps.Registry(runtime.DepsOptions()), deps.ProbeOptions{VerboseDir: verboseDir, Runner: dependencies.Runner})
	tally.warnings += depWarnings
	tally.failures += depFailures
	tally.warnings += printOptionalDepsDoctor(stdout, resolved.Home, dependencies.Runner)
	tally.warnings += printAgentToolsDoctor(ctx, stdout, filter, runtime.Config.Doctor, dependencies)
	tally.failures += printHostOverlayDoctor(stdout, resolved.Home)
	hostEnv := hostcheck.EnvFor(runtime, dependencies.Clock.Now())
	retiredLists, retiredFailures := checkRetiredLists(stdout, hostEnv.Retired, hostEnv.RetiredErr)
	tally.failures += retiredFailures
	claudeStore := installer.ClaudeStore(resolved.Home)
	pluginBuild := doctorClaudePluginBuild(resolved.Home, runtime.Config.Claude)
	claudeEnv := runtime.Config.EffectiveClaudeEnv(dependencies.Env, resolved.Home)
	claudeEnvDir := primary.ConfigDir
	if len(runtime.Config.Accounts) == 0 || claudeEnvDir == "" {
		claudeEnvDir = filepath.Join(resolved.Home, ".claude")
	}
	printClaudePluginSourceDoctor(stdout, runtime.Config)
	tally.ignored = runtime.Config.Doctor.IgnorePlugins
	printIgnoredPlugins(stdout, tally.ignored, append([]string{claudeStore}, runtime.Config.ClaudeConfigDirs()...))
	printClaudePluginsDoctor(
		stdout,
		claudeStore,
		installer.ClaudePluginEnvironment(dependencies.Env, claudeEnv),
		pluginBuild,
		retiredLists.ClaudePlugins,
		tally,
		runtime.Config.ClaudeConfigDirs()...,
	)
	printRetiredClaudePluginsDoctor(
		stdout, resolved.Home, runtime.Config.Path, runtime.Config.ClaudeConfigDirs(), retiredLists, pluginBuild,
		retiredFailures == 0, tally,
	)
	printEngineSyncHookDoctor(stdout, pluginBuild.Plugins, tally)
	printCrosschatDoctor(ctx, stdout, dependencies, tally)
	printCrosschatWiringDoctor(
		stdout, installer.CrosschatWiringOf(dependencies.Env, runtime, primaryAccount), tally,
	)
	claudeDirs := append([]string{claudeStore}, runtime.Config.ClaudeConfigDirs()...)
	tally.warnings += printOMPHomesDoctor(ctx, stdout, runtime, dependencies, claudeEnv, claudeDirs)
	printManagedPluginLogsDoctor(
		stdout, claudeDirs, pluginBuild,
		installer.ManagedRoot(resolved.Home), filepath.Join(claudeEnvDir, "settings.json"), tally,
	)
	printPluginDoctors(ctx, stdout, claudeDirs, pluginDoctorHost{
		home: resolved.Home, env: dependencies.Env, runner: dependencies.Runner, clock: dependencies.Clock,
	}, tally)
	printClaudeEnvDoctor(
		stdout,
		installer.ManagedRoot(resolved.Home),
		filepath.Join(claudeEnvDir, "settings.json"),
		claudeEnv,
		pluginBuild,
		tally,
	)
	printFullscreenDoctor(stdout, resolved.Home, runtime.Config, tally)
	printRuntimeRemoteControlDoctor(stdout, runtime, dependencies.Env, filter, tally)
	printRemoteControlRecipeDoctor(ctx, stdout, resolved, runtime.Config, tally)
	globalAgentsWarnings, globalAgentsFailures := installer.ReportGlobalRegistries(
		stdout,
		resolved.Home,
		claudeAbsent,
		dependencies.Env,
		enginesync.HostCapabilities(runtime.Config.Claude.GptAgents),
		runtime.Config.ClaudeConfigDirs(),
		update.RetiredRegistryNames(retiredLists.Names),
		runtime.Config.CodexHomes(), nil, runtime.Config.Claude.Plugins,
	)
	tally.warnings += globalAgentsWarnings
	tally.failures += globalAgentsFailures
	hookWarnings, hookFailures := installer.ReportHooks(stdout, resolved.Home, runtime.Config, claudeAbsent)
	tally.warnings += hookWarnings
	tally.failures += hookFailures
	if !tally.ignored.has(tracerPlugin) {
		tally.failures += printTracetreeKitDoctor(ctx, stdout, resolved.Home, dependencies)
	}
	tally.warnings += printHerdrShellDoctor(stdout, resolved.Home, dependencies)
	tally.warnings += printHerdrKeysDoctor(stdout, resolved.Home, dependencies, runtime.Config.Herdr.Keys)
	herdrWarnings, herdrFailures := printHerdrDoctor(ctx, stdout, dependencies, resolved.Home, runtime.Config)
	tally.warnings += herdrWarnings
	tally.failures += herdrFailures
	tally.warnings += printHerdrReloadRuleDoctor(stdout, dependencies, resolved.Home, filter)
	backendWarnings, backendFailures := printSelectedHerdrBackendDoctor(
		ctx, stdout, dependencies, runtime.Config, herdrLifetimeUnverified, filter,
	)
	tally.warnings += backendWarnings
	tally.failures += backendFailures
	indicatorWarnings, indicatorFailures := printHerdrIndicatorsDoctor(
		stdout,
		resolved.Home,
		gather.NewProcFS(resolved.ProcRoot),
	)
	tally.warnings += indicatorWarnings
	tally.failures += indicatorFailures
	tally.warnings += printHerdrReporterErrors(stdout, paths.HerdrLockDir(resolved.Home), dependencies.Clock.Now())
	tally.warnings += printHerdrSeatOwnership(ctx, stdout, resolved)
	hostEnv.Now = dependencies.Clock.Now()
	hostWarnings, hostFailures := printHostRows(stdout, hostEnv)
	tally.warnings += hostWarnings + printDiskDoctor(stdout, filter, runtime)
	tally.failures += hostFailures + printClaudeStoreChecks(stdout, runtime)
	cleanupWarnings, cleanupFailures := printManagedCleanupChecks(stdout, runtime)
	tally.warnings += cleanupWarnings
	tally.failures += cleanupFailures

	printDatabaseDoctor(ctx, stdout, database, databaseErr, resolved, tally)

	// The process table is probed by READING it, not by stat'ing /proc. macOS has
	// no /proc and never will — pfm reads its process table through sysctl there
	// — so a directory check reports a healthy machine as broken, and on Linux it
	// proves less than the read does: a /proc that exists but denies the read is
	// the failure that actually matters.
	if pids, procErr := gather.NewProcFS(resolved.ProcRoot).PIDs(); procErr != nil {
		tally.warnings += printRow(stdout, "doctor: warning process_table unreadable: %v\n", procErr)
	} else {
		fmt.Fprintf(stdout, "doctor: process_table readable pids=%d\n", len(pids))
	}

	tally.warnings += config.ReportRoots(
		stdout,
		resolved.Roots[pfmengine.Claude],
		runtime.Config.CodexAccounts,
		claudeAbsent,
	)
	tally.warnings += professor.PrintDoctor(stdout, ".", resolved.Home)
	projectWarnings := printOpenProjectsDoctor(
		ctx, stdout, database, databaseErr, resolved.Home, dependencies.Env, runtime.Config.Doctor.IgnoreProjects,
	)
	workbenchWarnings, workbenchFailures := printWorkbenchDoctor(stdout, ".", resolved.Home, dependencies.Runner)
	tally.warnings += workbenchWarnings
	tally.failures += workbenchFailures

	tally.warnings += printCodexPaneDoctor(ctx, stdout, database, databaseErr, runtime)

	crumbEntries, crumbInvalid, crumbErr := crumbHealth(resolved.SIDDir)
	if crumbErr != nil {
		tally.warnings += printRow(stdout, "doctor: warning crumb_dir=%v\n", crumbErr)
	} else {
		if crumbInvalid != 0 {
			tally.warn()
		}
		fmt.Fprintf(
			stdout,
			"doctor: crumbs entries=%d invalid=%d\n",
			crumbEntries,
			crumbInvalid,
		)
	}
	tally.warnings += printLeakedProbeHomes(stdout, resolved.SIDDir, dependencies.Clock.Now())
	tally.summarize(stdout)
	switch {
	case tally.failures > 0:
		return 3
	case tally.warnings > 0:
		return 1
	}
	if projectWarnings > 0 {
		fmt.Fprintf(stdout, "doctor: machine checks clean; project_updates warnings=%d\n", projectWarnings)
	} else {
		fmt.Fprintln(stdout, "doctor: clean")
	}
	return 0
}

// PrintCodexPaneBinding audits the Codex /clear bindings against each
// other. It is the answer to "what does this instrument report when it is
// itself broken": a single binding read alone always looks fine, so the two
// states that actually break /clear are only visible in the relations —
//
//   - contested: two live panes bound to ONE thread, which means at least one
//     pane is being followed into a chat it is not running;
//   - retired: a pane bound to a thread a clear already killed, which is where
//     `pfm chat resolve` starts answering with a corpse and every inject lands
//     in a thread nobody is in.
//
// Both were found on a real host by reading the meta table by hand. Neither
// produced a single line of output anywhere in pfm. They do now.
func PrintCodexPaneBinding(
	ctx context.Context,
	stdout io.Writer,
	database *store.Store,
	runtime config.Runtime,
) int {
	manager, err := kill.New(database, fleet.KillDependencies(runtime))
	if err != nil {
		return printRow(stdout, "doctor: warning codex_pane_bindings=unreadable error=%v\n", err)
	}
	bindings, err := manager.CodexPaneBindings(ctx)
	if err != nil {
		// An unreadable table is not an empty one. Reporting "0 bindings"
		// here would be the same word a genuinely clean fleet prints.
		return printRow(stdout, "doctor: warning codex_pane_bindings=unreadable error=%v\n", err)
	}

	// The binding table outlives the panes: a socket that is gone leaves its
	// row behind, and this host held 78 bindings for 19 live panes. Counting
	// those as "contested" would report a fleet-wide emergency made almost
	// entirely of litter — a check that cries wolf is the same failure as one
	// that stays silent, just louder.
	live := make(map[string]bool)
	snapshot, paneErr := liveCodexSnapshot(ctx, runtime, manager)
	panes := snapshot.Panes
	if paneErr != nil {
		// A pane list that could not be read is not an empty one. Without it,
		// nothing can be called stale, so the contested count is left over the
		// whole table and the uncertainty is stated rather than hidden.
		fmt.Fprintf(stdout, "doctor: warning codex_panes=unreadable error=%v\n", paneErr)
	}
	for paneIndex := range panes {
		pane := &panes[paneIndex]
		live[pane.Socket+" "+pane.PaneID] = true
	}
	knowLive := paneErr == nil

	panesByThread := make(map[string][]string, len(bindings))
	undecodable := 0
	stale := 0
	for _, binding := range bindings {
		if binding.Socket == "" {
			undecodable++
			continue
		}
		address := binding.Socket + " " + binding.PaneID
		if knowLive && !live[address] {
			stale++
			continue
		}
		panesByThread[binding.ThreadID] = append(panesByThread[binding.ThreadID], address)
	}

	warnings := 0
	contested := 0
	threads := make([]string, 0, len(panesByThread))
	for thread := range panesByThread {
		threads = append(threads, thread)
	}
	sort.Strings(threads)
	for _, thread := range threads {
		if len(panesByThread[thread]) < 2 {
			continue
		}
		contested++
		warnings += printRow(
			stdout,
			"doctor: warning codex_pane_binding=contested thread=%s panes=%s\n",
			thread, strings.Join(panesByThread[thread], ","),
		)
	}

	retired := 0
	for _, thread := range threads {
		record, killed, err := database.Killed(ctx, thread)
		if err != nil {
			warnings += printRow(
				stdout,
				"doctor: warning codex_pane_binding=kill-state-unreadable thread=%s error=%v\n",
				thread, err,
			)
			continue
		}
		if !killed || record.BaselinePrompts == nil {
			continue
		}
		retired++
		warnings += printRow(
			stdout,
			"doctor: warning codex_pane_binding=retired-thread thread=%s panes=%s\n",
			thread, strings.Join(panesByThread[thread], ","),
		)
	}
	if undecodable != 0 {
		warnings += printRow(stdout, "doctor: warning codex_pane_binding=undecodable count=%d\n", undecodable)
	}
	// stale is REPORTED, never warned about: a binding whose pane is gone is
	// ordinary history, and the next gather pass drops it (PruneCodexPanes). It is
	// counted so the totals reconcile — a reader who sees total=78 and
	// contested=2 must be able to see where the other 76 went.
	fmt.Fprintf(
		stdout,
		"doctor: codex_pane_bindings total=%d live=%d stale=%d contested=%d retired=%d undecodable=%d\n",
		len(bindings), len(bindings)-stale-undecodable, stale, contested, retired, undecodable,
	)
	warnings += PrintCodexPaneFollow(ctx, stdout, database, manager, runtime, snapshot, paneErr)
	if warnings != 0 {
		fmt.Fprintf(
			stdout,
			"doctor: remediation: a RETIRED binding is dropped automatically on the next gather "+
				"pass (`pfm ls`), which returns the pane to unbound so its own status line can "+
				"re-seat it — unless that status line already shows a NAME resolving only to "+
				"retired threads (%q); that pane cannot re-seat on its own, because a name never "+
				"moves a binding and every thread it names is dead. Its remedy is giving the pane "+
				"an identity pfm can observe again: rename it onto a live thread, or /clear it, "+
				"which is the one input Codex renders as a bare thread id; a CONTESTED binding "+
				"resolves as soon as either pane shows a bare thread id, which happens on its next "+
				"/clear\n",
			fleet.CodexPaneNameRetired,
		)
	}
	return warnings
}

// PrintCodexPaneFollow reports the panes pfm cannot currently follow
// through a /clear.
//
// The reconcile pass stays SILENT about these: it runs on every picker refresh,
// and an unindexed name resolves itself the moment Codex's index is re-read, so
// warning there trains the reader to ignore the channel. Silent on the hot path
// is only defensible if something else says it out loud on request — and this
// is that something. A pane listed here is a pane whose next /clear will go
// unnoticed.
//
// It runs the SAME decision the reconcile pass runs, over a fresh capture, so
// the report cannot drift from the behaviour it describes.
func PrintCodexPaneFollow(
	ctx context.Context,
	stdout io.Writer,
	database *store.Store,
	manager *kill.Manager,
	runtime config.Runtime,
	snapshot gather.Snapshot,
	paneErr error,
) int {
	if paneErr != nil {
		// "No live panes" and "we could not look for live panes" are different
		// answers and must not print the same word. The caller already named
		// the failure; this only refuses to report coverage it does not have.
		return 1
	}
	if len(snapshot.Panes) == 0 {
		fmt.Fprintln(stdout, "doctor: codex_panes live=0")
		return 0
	}
	cxNames, err := database.CxNames(ctx)
	if err != nil {
		return printRow(stdout, "doctor: warning codex_pane_names=unreadable error=%v\n", err)
	}
	capturer := gather.TmuxProbe{TmuxDir: runtime.Paths.TmuxDir}
	silent := func(message string) { fmt.Fprintf(stdout, "doctor: warning %s\n", message) }
	_, actions := fleet.ObserveCodexPanes(
		ctx, database, manager, capturer, snapshot, runtime, cxNames, silent,
	)

	unfollowable := 0
	warnings := 0
	for actionIndex := range actions {
		observedAction := &actions[actionIndex]
		switch observedAction.Skip {
		case "", fleet.CodexPaneSameLineage:
			continue
		}
		unfollowable++
		warnings += printRow(
			stdout,
			"doctor: warning codex_pane=unfollowable socket=%s pane=%s reason=%q\n",
			observedAction.Socket, observedAction.PaneID, observedAction.Skip,
		)
	}
	fmt.Fprintf(
		stdout,
		"doctor: codex_panes live=%d unfollowable=%d\n", len(actions), unfollowable,
	)
	if unfollowable != 0 {
		fmt.Fprintln(
			stdout,
			"doctor: remediation: an unfollowable pane's next /clear goes unnoticed — "+
				"name the chat with `pfm chat name`, or wait one index refresh if the chat "+
				"was renamed moments ago",
		)
	}
	return warnings
}

// liveCodexPanes enumerates the Codex panes on the fleet's private tmux
// directory. It exists so `pfm doctor` can audit pane state without paying for
// a whole fleet gather (procfs walk, every engine, every transcript) that it
// would use one field of.
func liveCodexPanes(ctx context.Context, runtime config.Runtime) ([]gather.ProbePane, error) {
	entries, err := os.ReadDir(runtime.Paths.TmuxDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			// No tmux directory is a real, knowable answer: no fleet has run.
			return nil, nil
		}
		return nil, fmt.Errorf("read tmux directory %s: %w", runtime.Paths.TmuxDir, err)
	}
	tmux := gather.TmuxProbe{TmuxDir: runtime.Paths.TmuxDir}
	panes := make([]gather.ProbePane, 0, len(entries))
	for _, entry := range entries {
		socket := entry.Name()
		if id, ok := pfmengine.FromSocket(socket); !ok || id != pfmengine.Codex {
			continue
		}
		found, err := tmux.ListPanes(ctx, socket)
		if err != nil {
			// A dead socket file is ordinary litter, not a probe failure worth
			// failing the whole audit over.
			continue
		}
		panes = append(panes, found...)
	}
	return panes, nil
}

func printOpenCodeStoreDoctor(ctx context.Context, stdout io.Writer, machine config.Config) int {
	if len(machine.OpenCodeAccounts) == 0 {
		fmt.Fprintln(stdout, "doctor: opencode store=absent")
		return 0
	}
	warnings := 0
	for _, account := range machine.OpenCodeAccounts {
		if err := index.ProbeOpenCodeStore(ctx, account.Home); err != nil {
			warnings += printRow(stdout, "doctor: opencode store=unhealthy account=%d error=%v\n", account.ID, err)
			continue
		}
		fmt.Fprintf(stdout, "doctor: opencode store=healthy account=%d\n", account.ID)
	}
	return warnings
}

func printEngineDoctor(stdout io.Writer, machine config.Config) int {
	counts := machine.Engines()
	defaultEngine, err := machine.DefaultEngine()
	parts := make([]string, 0, len(pfmengine.All()))
	for _, id := range pfmengine.All() {
		parts = append(parts, fmt.Sprintf("%s=%d", id, counts[id]))
	}
	if err != nil {
		return printRow(stdout, "doctor: roster %s default=none error=%v\n", strings.Join(parts, " "), err)
	}
	fmt.Fprintf(stdout, "doctor: roster %s default=%s\n", strings.Join(parts, " "), defaultEngine)
	if machine.Source("ask.engine") != config.SourceFile && machine.Ask.Engine != "" &&
		defaultEngine != machine.Ask.Engine {
		return printRow(
			stdout,
			"doctor: warning ask.engine unset: the default engine %s has no account, so asks fall back to %s — set ask.engine, or add a %s account\n",
			machine.Ask.Engine,
			defaultEngine,
			pfmengine.MustLookup(machine.Ask.Engine).Name,
		)
	}
	return 0
}

func PrintEngineCapabilities(stdout io.Writer, dependencies Dependencies) int {
	capabilities := []struct {
		name string
		ids  []pfmengine.ID
	}{
		{name: indexCommand, ids: index.RegisteredSources()},
		{name: "launcher", ids: spawn.RegisteredLaunchers()},
		{name: "matcher", ids: gather.RegisteredMatchers()},
		{name: "usage", ids: stats.RegisteredUsageSources()},
		{name: headlessCommand, ids: action.RegisteredPlanners()},
	}
	parts := make([]string, 0, len(pfmengine.All()))
	warnings := 0
	allNames := make([]string, 0, len(capabilities))
	for _, capability := range capabilities {
		allNames = append(allNames, capability.name)
	}
	for _, id := range pfmengine.All() {
		registered := make([]string, 0, len(capabilities))
		actual := make(map[string]bool, len(capabilities))
		for _, capability := range capabilities {
			if containsEngine(capability.ids, id) {
				registered = append(registered, capability.name)
				actual[capability.name] = true
			}
		}
		expected := map[string]bool{}
		if dependencies.ExpectedEngineCapabilities != nil {
			expected = dependencies.ExpectedEngineCapabilities(id, allNames)
		}
		missing := make([]string, 0)
		unexpected := make([]string, 0)
		for _, name := range allNames {
			if expected[name] && !actual[name] {
				missing = append(missing, name)
			}
			if !expected[name] && actual[name] {
				unexpected = append(unexpected, name)
			}
		}
		row := fmt.Sprintf("%s=%s", id, strings.Join(registered, ","))
		if len(registered) == 0 {
			row = fmt.Sprintf("%s=NONE", id)
		}
		if len(missing) != 0 || len(unexpected) != 0 {
			if len(missing) != 0 {
				row += " MISSING(" + strings.Join(missing, ",") + ")"
			}
			if len(unexpected) != 0 {
				row += " UNEXPECTED(" + strings.Join(unexpected, ",") + ")"
			}
			warnings++
		}
		parts = append(parts, row)
	}
	fmt.Fprintf(stdout, "doctor: engines %s\n", strings.Join(parts, " "))
	return warnings
}

func containsEngine(ids []pfmengine.ID, want pfmengine.ID) bool {
	for _, id := range ids {
		if id == want {
			return true
		}
	}
	return false
}

func configuredDependencyProbe(ctx context.Context, entries []deps.Entry, options deps.ProbeOptions) []deps.Result {
	if DependencyProbeOverride != nil {
		return DependencyProbeOverride(ctx, entries, options)
	}
	return deps.Probe(ctx, entries, options)
}

func PrintDependencies(
	ctx context.Context,
	stdout io.Writer,
	home string,
	entries []deps.Entry,
	options deps.ProbeOptions,
) (warnings, failures int, claudeAbsent bool) {
	// unverified counts a dependency the probe could not verify: a failure when it gates the engine.
	unverified := func(gatesEngine bool) {
		if gatesEngine {
			failures++
		} else {
			warnings++
		}
	}
	results := configuredDependencyProbe(ctx, entries, options)
	for resultIndex := range results {
		result := &results[resultIndex]
		entry := result.Entry
		gatesEngine := entry.Required
		switch result.State {
		case deps.StateSkipped:
			platform := strings.Join(entry.Platforms, ",")
			if platform == "" {
				platform = "all"
			}
			fmt.Fprintf(stdout, "doctor: dep %s platform=%s skipped (%s)\n", entry.Name, platform, result.Error)
		case deps.StateMissing:
			requirement := "optional"
			if entry.Required {
				requirement = "required"
				unverified(gatesEngine)
			}
			if entry.MissingCost != "" {
				requirement += " — " + entry.MissingCost
			}
			fmt.Fprintf(
				stdout,
				"doctor: dep %s path=(none) MISSING %s — install: %s\n",
				entry.Name,
				requirement,
				entry.InstallHint,
			)
		case deps.StateBroken:
			if entry.Engine == pfmengine.Claude && installer.ClaudeAbsent(home, result.Path, result.ExitCode) {
				claudeAbsent = true
				fmt.Fprintf(
					stdout,
					"doctor: dep %s path=%s MISSING optional — install: install Claude Code (the pfm launcher has no real binary to run)\n",
					entry.Name,
					result.Path,
				)
				break
			} else if entry.Required {
				unverified(gatesEngine)
			}
			raw := deps.FirstLine(result.Raw)
			if raw != "" && !strings.Contains(result.Error, "raw=") {
				fmt.Fprintf(
					stdout,
					"doctor: dep %s path=%s broken error=%s raw=%q\n",
					entry.Name,
					result.Path,
					result.Error,
					raw,
				)
			} else {
				fmt.Fprintf(stdout, "doctor: dep %s path=%s broken error=%s\n", entry.Name, result.Path, result.Error)
			}
		case deps.StateTimeout:
			// A probe that outran its bound answered nothing; it did not answer
			// broken. The requirement is still unverified, so a required dep
			// keeps its failure and preflight still refuses — the arithmetic is
			// unchanged — but the line must never send the reader to reinstall a
			// tool whose only symptom was being slow. It must also not carry the
			// word this state is not: doctor output gets grepped, and a line
			// reading "not broken" is counted by `grep -c broken` as a break.
			if entry.Required {
				unverified(gatesEngine)
			}
			fmt.Fprintf(
				stdout,
				"doctor: dep %s path=%s timeout error=%s — the binary resolved and was executed but answered nothing within the bound; unverified, no fault established\n",
				entry.Name,
				result.Path,
				result.Error,
			)
		case deps.StateCancelled:
			// The caller stopped the probe before it answered. Keep the required
			// dependency failure arithmetic unchanged, but name the parent context
			// as the cause rather than diagnosing the resolved binary.
			if entry.Required {
				unverified(gatesEngine)
			}
			fmt.Fprintf(
				stdout,
				"doctor: dep %s path=%s cancelled error=%s — probe stopped by its caller; unverified, no fault established\n",
				entry.Name,
				result.Path,
				result.Error,
			)
		case deps.StateOK:
			fmt.Fprintf(stdout, "doctor: dep %s path=%s", entry.Name, result.Path)
			if result.Version != "" {
				fmt.Fprintf(stdout, " version=%s", result.Version)
			}
			if entry.MinVersion != "" {
				fmt.Fprintf(stdout, " min=%s", entry.MinVersion)
			}
			if result.SelfDoctor != "" {
				fmt.Fprintf(stdout, " self_doctor=%s", result.SelfDoctor)
			}
			fmt.Fprintln(stdout, " ok")
		default:
			// An unknown state verified nothing: counted like MISSING, so preflight refuses a gating dep.
			unverified(gatesEngine)
			fmt.Fprintf(stdout, "doctor: dep %s broken error=unknown probe state %q\n", entry.Name, result.State)
		}
		if result.VerboseErr != "" {
			warnings += printRow(stdout, "doctor: dep %s verbose broken error=%s\n", entry.Name, result.VerboseErr)
		}
		if result.ProbeHomeErr != "" {
			warnings += printRow(
				stdout,
				"doctor: dep %s probe-home residue error=%s\n",
				entry.Name,
				result.ProbeHomeErr,
			)
		}
	}
	return warnings, failures, claudeAbsent
}

// printClaudeVersionsDoctor reports the growth pfm's launcher causes by
// disabling Claude Code's own version cleanup (see internal/installer's
// claude_versions.go): count, total bytes, the newest build, any build a
// live process is executing, and how much a prune would free. Absence — no
// native Claude installer ever ran here — is never a warning; a probe
// failure is, because retention then reads as unknown rather than clean.
func printClaudeVersionsDoctor(
	stdout io.Writer,
	home, configuredBinary string,
	procs gather.ProcFS,
) (warnings, failures int) {
	report, err := installer.InspectClaudeVersions(home, configuredBinary)
	if err != nil {
		failures += printRow(stdout, "doctor: claude-versions unreadable error=%v — run pfm install\n", err)
		return warnings, failures
	}
	if len(report.Versions) == 0 {
		fmt.Fprintf(stdout, "doctor: claude-versions dir=%s absent (native installer never ran)\n", report.Dir)
		return warnings, failures
	}
	report = installer.ProbeLiveClaudeVersions(report, procs, gather.ProbeProcess)
	if report.LiveProbeErr != nil {
		warnings += printRow(
			stdout,
			"doctor: claude-versions PROBE FAILED error=%v — retention unknown\n",
			report.LiveProbeErr,
		)
		return warnings, failures
	}
	var totalBytes int64
	for _, version := range report.Versions {
		totalBytes += version.Bytes
	}
	remove, _ := installer.PlanClaudeVersionPrune(report, installer.ClaudeVersionKeepCount)
	var prunableBytes int64
	for _, version := range remove {
		prunableBytes += version.Bytes
	}
	newest := emptySummary
	if report.Newest != nil {
		newest = filepath.Base(report.Newest.Path)
	}
	liveText := emptySummary
	if len(report.Live) > 0 {
		parts := make([]string, 0, len(report.Live))
		for path, pids := range report.Live {
			parts = append(parts, fmt.Sprintf("%s(%d pids)", filepath.Base(path), len(pids)))
		}
		sort.Strings(parts)
		liveText = strings.Join(parts, ",")
	}
	line := fmt.Sprintf(
		"doctor: claude-versions dir=%s count=%d bytes=%s newest=%s live=%s prunable=%d (%s)",
		report.Dir, len(report.Versions), installer.FormatClaudeVersionBytes(totalBytes), newest, liveText,
		len(remove), installer.FormatClaudeVersionBytes(prunableBytes),
	)
	if len(remove) > 0 {
		warnings++
		line += " — run pfm install --yes to prune"
	}
	fmt.Fprintln(stdout, line)
	return warnings, failures
}

func liveCodexSnapshot(ctx context.Context, runtime config.Runtime, manager *kill.Manager) (gather.Snapshot, error) {
	panes, err := liveCodexPanes(ctx, runtime)
	snapshot := gather.Snapshot{Panes: panes}
	if err != nil || len(panes) == 0 {
		return snapshot, err
	}
	roots := runtime.Config.CodexHomes()
	resolver := store.NewCodexThreadResolverRoots(ctx, roots, manager.CodexPaneBound(ctx))
	snapshot.Codex, err = gather.DetectCodexThreadsInRoots(
		gather.NewProcFS(runtime.Paths.ProcRoot),
		roots,
		panes,
		resolver,
		runtime.Config.Codex.Binary,
	)
	return snapshot, err
}
