// Package testjail holds the platform setup the suite needs before any test
// runs. It is imported only by _test.go files, so it never reaches the binary.
//
// database.go: DatabaseFiles, the allowance a test that needs SQLite's own file calls; Run turns the
// SQLite door's memory mode on for every test.
// executable.go: WriteExecutable, the one writer of a file a test runs; WriteExecutableNeverRun, of one
// the code under test only resolves or reads; the fake logged-out engines.
// enginesync.go, enginesync_runner.go: the engine-sync fakes, run and in process.
// fence.go: runsHere, the guard Run asks first; ChildOutput, a re-exec's output; tier_unit.go and
// tier_machine.go, the build-tag pair telling a unit binary from a jail (or e2e, journey) one.
// unitnet.go: the unit net an armed unit binary runs inside; realwait.go: its real-wait tripwire.
// source_repo.go: the run's empty source repository and StageSourceRepoMarker, the installed clone.
// jail_dir.go: RunInJail, Run starting a package's tests in the jail directory.
// seed_config.go: seedConfig, every jail home's pfm.config.json, and its variants.
// place.go: Place, an invented fixture path's root in the jail directory; TempPath, a path under Run's temp root.
// profile.go: the step profiler of every package process; profile_place.go names the process and holds
// ModuleRoot; profile_run.go, profile_run_summary.go: the run directory a plain go test records into.
package testjail

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	harnessprompts "github.com/rezzminator/professor/pfm/harness-prompts"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/sqlitedb"
)

// KeepAmbientIdentity, set by a TestMain before Run, leaves the ambient
// identity Run otherwise scrubs in place. cmd/pfm's re-exec'd attach-helper
// process sets it: that process stands in for the real pfm binary running
// inside a LIVE tmux pane on purpose — a real tmux server sets its
// TMUX/TMUX_PANE for it exactly as it would for the shipped binary, which is
// never jailed at all. Scrubbing them would defeat the one fixture built to
// prove that real-tmux behavior.
var KeepAmbientIdentity bool

// jailMarkerEnv marks every process a jailed test process starts, so a helper
// re-exec of a test binary knows its store paths came from a jailed test.
const jailMarkerEnv = "PFM_TESTJAIL"

// Run places every test under a short, canonical scratch root. Unix socket paths
// include t.TempDir's test name, so macOS's long TMPDIR can exceed its 104-byte
// limit. Resolving /tmp once also collapses macOS's /private alias.
func Run(m *testing.M) int {
	if !runsHere(unitBinary, paths.OSEnv{}, fenceMarker) {
		return runInFence() // fence.go: no machine-tier test ever runs on the machine that started it
	}
	liftTimeLimits() // bounds.go: no product bound a slow machine reaches
	armed := UnitNetArmed()
	if err := armUnitProcess(armed); err != nil { // unitnet.go: umask, environment, zone, exec door
		warnSetup("%v", err)
		return 1
	}
	// A chat exports its live state store's paths and its install's mark; a jailed
	// test must open the jail's own store, and a process it starts must never carry
	// the operator's mark, or a stop acting for the operator's install would own it.
	// A test binary a jailed test re-execs as its own helper inherits jailMarkerEnv
	// and keeps the store paths and the jail mark that test handed it. GOTMPDIR is the
	// fence's disk for go's build scratch, and t.TempDir honours it since Go 1.25:
	// test scratch stays on TMPDIR's tmpfs, where the timing budgets were set.
	if _, child := (paths.OSEnv{}).Lookup(jailMarkerEnv); !child {
		for _, name := range []string{"PFM_STATE_DB", "PFM_CACHE_DB", paths.EnvInstallMark, "GOTMPDIR"} {
			if err := os.Unsetenv(name); err != nil {
				warnSetup("clear %s: %v", name, err)
				return 1
			}
		}
		if err := os.Setenv(jailMarkerEnv, "1"); err != nil {
			warnSetup("set %s: %v", jailMarkerEnv, err)
			return 1
		}
		// Every SQLite path this process opens is served from memory, its file a
		// marker (database.go); a re-exec'd helper opens files, as pfm itself does.
		sqlitedb.ServeTestMemory()
	}
	// Scrub before anything below resolves a binary (path_scrub.go).
	if err := scrubPATH(armed); err != nil {
		warnSetup("%v", err)
		return 1
	}
	if err := pinLaunchShell(deps.Resolve); err != nil {
		warnSetup("%v", err)
		return 1
	}
	// No operator account or login default reaches an installer test as an MCP write target; installers enter here.
	sentinelErr := os.Unsetenv("PFM_CLAUDE_CONFIG_DIR_DEFAULT") // claudelaunch.ConfigDirDefaultEnv; import cycle
	if err := errors.Join(os.Setenv("CLAUDE_CONFIG_DIR", ""), sentinelErr); err != nil {
		warnSetup("clear CLAUDE_CONFIG_DIR and the login default's sentinel: %v", err)
		return 1
	}
	// No live seat of the executor's own shell reaches a test (unitnet.go's ambientIdentity), except
	// under KeepAmbientIdentity (see its declaration).
	if !KeepAmbientIdentity {
		if err := clearAmbientIdentity(os.Setenv); err != nil {
			warnSetup("%v", err)
			return 1
		}
	}
	// The gate's step profiler exports BASH_ENV with `set -E` and an ERR trap so
	// every shell suite records its failures. Bash skips its exec-the-last-command
	// step while an ERR trap is set, so a tmux pane launched as `bash -c '<launch>'`
	// stays bash instead of becoming the launched program. Shell suites keep the
	// tracer; a Go test process, and every child it starts, does not. Unset, not
	// emptied, so no child sees the name at all.
	if err := os.Unsetenv("BASH_ENV"); err != nil {
		warnSetup("clear BASH_ENV: %v", err)
		return 1
	}
	// Git fixtures must read only repository-local configuration. A developer's
	// global identity, aliases, hooks, signing policy, or system configuration
	// must never steer a test subprocess. Auto maintenance stays off: git detaches
	// it after a commit, and it writes .git/objects/maintenance.lock under a
	// fixture another test is copying.
	for name, value := range map[string]string{
		"GIT_CONFIG_GLOBAL":   "/dev/null",
		"GIT_CONFIG_NOSYSTEM": "1",
		"GIT_CONFIG_COUNT":    "1",
		"GIT_CONFIG_KEY_0":    "maintenance.auto",
		"GIT_CONFIG_VALUE_0":  "false",
	} {
		if err := os.Setenv(name, value); err != nil {
			warnSetup("set %s to %s: %v", name, value, err)
			return 1
		}
	}
	// No test fetches a source-fetched global skill from its public repo: an
	// install run in the jail skips the fetch and doctor reports OFFLINE; no
	// price refresh fetches a publisher's pricing page; no update check asks
	// GitHub, no usage fetch calls the provider and no install ping is sent.
	for _, name := range []string{
		paths.EnvSkillSourcesOffline, paths.EnvThemesOffline, paths.EnvPricesOffline,
		paths.EnvUpdateCheckOffline, paths.EnvUsageOffline, paths.EnvInstallPingOffline,
	} {
		if err := os.Setenv(name, "1"); err != nil {
			warnSetup("set %s: %v", name, err)
			return 1
		}
	}
	// A `go` child (internal/update's rebuild, a `go run`) derives its cache and
	// telemetry directories from HOME/XDG_CONFIG_HOME when they are unset, and
	// every jail below rehomes both — so those directories would land INSIDE
	// the jail, and a child still writing at teardown makes
	// RemoveAll fail with "directory not empty" (measured: TestKillSelfResolve-
	// AndInternalCLI, 5/6 red under load). Pin the Go directories outside the
	// jail here, before HOME/XDG_CONFIG_HOME move. A missing home or cache dir
	// is reported, never silently left to the jail.
	if code := pinGoDirs(armed); code != 0 {
		return code
	}
	base, err := filepath.EvalSymlinks(paths.TempRoot())
	if short, shortErr := filepath.EvalSymlinks(paths.SystemTempDir()); shortErr == nil {
		base, err = short, nil
	}
	if err != nil {
		// No canonical base to stand on. Run anyway rather than failing the
		// whole package: on a platform where the default temp dir is already
		// short and canonical, nothing here was needed in the first place.
		base = paths.TempRoot()
	} else if err := os.Setenv("TMPDIR", base); err != nil {
		// No wrapper directory of our own: t.TempDir() already makes a unique path
		// per test and removes it. An extra layer would only spend a dozen of the
		// 104 bytes a socket path is allowed, which is exactly the budget the
		// longest test names need.
		warnSetup("set TMPDIR to %s: %v", base, err)
		return 1
	}
	base, dropNet, err := unitNet(base) // unitnet.go: an armed unit binary's net, before any jail
	defer dropNet()
	if err != nil {
		warnSetup("%v", err)
		return 1
	}
	cleanup, setupErr := jailHome(base)
	defer cleanup()
	if setupErr != nil {
		warnSetup("%v", setupErr)
		return 1
	}
	if !enterJailDir() {
		return 1
	}
	tripwire := armRealWait() // realwait.go: always armed in a unit binary; the variable only names the report dir
	return tripwire.verdict(runProfiled(m))
}

// activeProfiler is the profiler of this process while runProfiled runs its
// tests, nil when profiling is off; PauseFlightRecorder reaches it here.
var activeProfiler atomic.Pointer[profiler]

// runProfiled runs the package tests under the always-on profiler (profile.go).
func runProfiled(m *testing.M) int {
	p, off := startProfile(testCount(m))
	activeProfiler.Store(p)
	code := m.Run()
	activeProfiler.Store(nil)
	p.finish(code)
	if off != "" && code != 0 {
		warnSetup("profile off — %s; no diagnosis bundle for this red run", off)
	}
	return code
}

// warnSetup reports a testjail setup failure on stderr, in the "testjail:
// ..." shape every caller here uses — the one door every message in this
// file writes stderr through.
func warnSetup(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "testjail: "+format+"\n", args...)
}

// jailHome points PFM_HOME at a private directory for the WHOLE package, so a
// test that never builds a jail of its own still cannot reach the operator's
// real home — the pfm-cache.db their live chats are indexed in, the
// ~/.claude/projects their transcripts live in.
//
// It deliberately does not touch HOME. Packages here shell out to `go build`,
// and the module cache and build cache live under the real HOME; moving it
// would trade a data-safety bug for a toolchain one. PFM_HOME is the variable
// paths.Resolve() reads, and Resolve() refuses an unset one under test — so a
// package that opts out of this helper fails loudly rather than escaping.
//
// A home or default-account creation failure returns an error to Run, which
// refuses to run the package tests and still cleans up the jail.
func jailHome(base string) (func(), error) {
	home, err := os.MkdirTemp(base, "pfm-jail-home-")
	if err != nil {
		return func() {}, fmt.Errorf("create jailed home under %s: %w", base, err)
	}
	engineSync, err := os.MkdirTemp(base, "pfm-jail-engine-sync-")
	if err != nil {
		return func() {}, errors.Join(
			fmt.Errorf("create the engine-sync fake directory under %s: %w", base, err), os.RemoveAll(home),
		)
	}
	cleanup := func() {
		for _, dir := range []string{home, engineSync} {
			if err := os.RemoveAll(dir); err != nil && !errors.Is(err, fs.ErrNotExist) {
				warnSetup("remove jail directory %s: %v", dir, err)
			}
		}
	}
	if err := installDefaultEngineSync(engineSync); err != nil {
		return cleanup, err
	}
	accountDir := config.DefaultAccountDir(home, 1)
	if err := os.MkdirAll(accountDir, 0o700); err != nil {
		return cleanup, fmt.Errorf("create jailed account directory %s: %w", accountDir, err)
	}
	if err := os.Setenv(paths.EnvHome, home); err != nil {
		return cleanup, fmt.Errorf("set %s to %s: %w", paths.EnvHome, home, err)
	}
	configPath := filepath.Join(home, "pfm.config.json")
	if err := os.WriteFile(configPath, []byte(seedConfig), 0o600); err != nil {
		warnSetup("seed config %s: %v", configPath, err)
	}
	if err := os.Setenv(paths.EnvConfig, configPath); err != nil {
		warnSetup("set %s: %v", paths.EnvConfig, err)
	}
	managedDir := filepath.Join(home, "managed-settings.d")
	if err := os.MkdirAll(managedDir, 0o700); err != nil {
		warnSetup("create managed settings directory: %v", err)
	} else if err := os.WriteFile(filepath.Join(managedDir, "pfm.json"), []byte("{\"cleanupPeriodDays\":36500,\"prependPlugins\":[]}\n"), 0o600); err != nil {
		warnSetup("seed managed settings: %v", err)
	}
	if err := os.Setenv(paths.EnvManagedSettingsDir, managedDir); err != nil {
		warnSetup("set %s: %v", paths.EnvManagedSettingsDir, err)
	}
	if err := pinRunSourceRepo(home); err != nil {
		return cleanup, err
	}
	if err := pinXDGConfigHome(home); err != nil {
		return cleanup, err
	}
	if paths.EnvOr(paths.EnvSIDDir, "") == "" {
		sidDir := filepath.Join(home, "sid")
		if err := os.Mkdir(sidDir, 0o700); err != nil {
			warnSetup("create %s under %s: %v", paths.EnvSIDDir, home, err)
		} else if err := os.Setenv(paths.EnvSIDDir, sidDir); err != nil {
			warnSetup("set %s to %s: %v", paths.EnvSIDDir, sidDir, err)
		}
	}
	return cleanup, nil
}

// ShortRoot returns a unique temporary directory whose path is as short as this
// platform allows, for jails that bind a unix socket underneath it.
//
// t.TempDir() embeds the TEST'S OWN NAME, and a descriptive Go test name is
// easily sixty characters. Under macOS's 104-byte sun_path cap that leaves no
// room for tmux's "tmux-<uid>/" convention plus a chat socket name, and the
// bind fails with "invalid argument" — which reads as a bug in the code under
// test rather than a path that ran out of room. Callers that only need a
// scratch directory should keep using t.TempDir(); this is for the ones whose
// children include a socket.
func ShortRoot(t testing.TB) string {
	t.Helper()
	directory, err := CreateShortRoot()
	if err != nil {
		t.Fatalf("create short jail root: %v", err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(directory); err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("remove short jail root %s: %v", directory, err)
		}
	})
	releaseDatabases(t, directory)
	return directory
}

// CreateShortRoot returns an unregistered short root for harnesses that do not
// have a *testing.T. The caller owns cleanup.
func CreateShortRoot() (string, error) {
	base := paths.TempRoot()
	if short, err := filepath.EvalSymlinks(paths.SystemTempDir()); err == nil {
		base = short
	}
	return os.MkdirTemp(base, "j")
}

// Fleet builds a scratch fleet under a ShortRoot and points every pfm path at
// it — TMUX_TMPDIR, PFM_CACHE_DB, PFM_SID_DIR, both engine roots, the tmux dir, the
// process table — and returns the root; a caller layers install artifacts on
// top. A chat server's tmux config is /dev/null: in real life it loads the
// user's ~/.tmux.conf, and a fixture must not let the machine it runs on
// steer the test.
//
// PFM_HOME and HOME are set together. HOME is the same concept under its
// other name: pinning only PFM_HOME leaves anything reading the plain
// variable — the test itself, a subprocess, a library — writing into the
// operator's real account, which is how fixture transcripts reached a live
// ~/.claude/projects. The two must never be allowed to disagree.
func Fleet(t testing.TB) string {
	t.Helper()
	return fleetSetenv(t, t.Setenv)
}

// FleetEnv builds the same scratch fleet as Fleet without changing the test
// process environment. It returns an environment suitable for exec.Cmd.Env, so
// a test whose jail is confined to subprocesses may run in parallel.
func FleetEnv(t *testing.T) (string, []string) {
	t.Helper()
	environment := append([]string(nil), os.Environ()...)
	root := fleetSetenv(t, func(name, value string) {
		environment = append(environment, name+"="+value)
	})
	return root, environment
}

func fleetSetenv(t testing.TB, setenv func(string, string)) string {
	t.Helper()
	root := ShortRoot(t)
	// The engine roots are named for their engines, spelled by the registry.
	claudeRoot := pfmengine.MustLookup(pfmengine.Claude).LongName
	codexHome := pfmengine.MustLookup(pfmengine.Codex).LongName
	for _, directory := range []string{"t", "sid", claudeRoot, codexHome, "tmux", "home", "proc"} {
		if err := os.MkdirAll(filepath.Join(root, directory), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	setenv("TMUX_TMPDIR", filepath.Join(root, "t"))
	// The index DB, under the name it is migrating to (design § Glossary).
	setenv(paths.EnvCacheDB, filepath.Join(root, "index.db"))
	setenv(paths.EnvSIDDir, filepath.Join(root, "sid"))
	setenv(paths.EnvClaudeRoots, filepath.Join(root, claudeRoot))
	setenv(paths.EnvCodexHome, filepath.Join(root, codexHome))
	setenv(paths.EnvTmuxDir, filepath.Join(root, "tmux"))
	setenv(paths.EnvHome, filepath.Join(root, "home"))
	// Every process the jail starts carries the jail home's install mark, as a
	// pfm run from that home marks its children: never the operator's.
	setenv(paths.EnvInstallMark, paths.InstallMark(filepath.Join(root, "home")))
	configPath := filepath.Join(root, "home", "pfm.config.json")
	if err := os.WriteFile(configPath, []byte(seedConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	setenv(paths.EnvConfig, configPath)
	managedDir := filepath.Join(root, "home", "managed-settings.d")
	if err := os.MkdirAll(managedDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(managedDir, "pfm.json"),
		[]byte("{\"cleanupPeriodDays\":36500,\"prependPlugins\":[]}\n"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	setenv(paths.EnvManagedSettingsDir, managedDir)
	if err := paths.WriteSourceRepoMarker(filepath.Join(root, "home"), runSourceRepo); err != nil {
		t.Fatalf("point the fleet's source repository marker at the run's empty source repository: %v", err)
	}
	setenv("HOME", filepath.Join(root, "home"))
	// Keep child tools' XDG files inside this fleet.
	setenv("XDG_CONFIG_HOME", filepath.Join(root, "home", ".config"))
	setenv(paths.EnvProcRoot, filepath.Join(root, "proc"))
	setenv(paths.EnvTmuxConf, "/dev/null")
	return root
}

// InstalledHome builds the host artifacts a healthy pfm install carries on
// top of a scratch fleet and returns the fleet root.
func InstalledHome(t testing.TB) string {
	t.Helper()

	root := Fleet(t)
	jailedHome := filepath.Join(root, "home")
	StageSourceRepoMarker(t, jailedHome)
	claudeBinary := pfmengine.MustLookup(pfmengine.Claude).Binary
	if err := os.MkdirAll(filepath.Join(jailedHome, ".local", "bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	canonical := filepath.Join(jailedHome, ".local", "bin", "pfm")
	if err := WriteExecutable(canonical, []byte(jailedPfmStub), 0o700); err != nil {
		t.Fatal(err)
	}
	managedClaude := filepath.Join(jailedHome, ".local", "share", "pfm", "install", "bin", claudeBinary)
	if err := os.MkdirAll(filepath.Dir(managedClaude), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := WriteExecutable(managedClaude, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(managedClaude, filepath.Join(jailedHome, ".local", "bin", claudeBinary)); err != nil {
		t.Fatal(err)
	}
	// A healthy install carries both overlays as managed copies and links.
	for _, overlay := range []string{"pfm-statusline", "tmux-title-renudge"} {
		managedOverlay := filepath.Join(jailedHome, ".local", "share", "pfm", "install", "bin", overlay)
		if err := os.MkdirAll(filepath.Dir(managedOverlay), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := WriteExecutable(managedOverlay, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(managedOverlay, filepath.Join(jailedHome, ".local", "bin", overlay)); err != nil {
			t.Fatal(err)
		}
	}
	testPath := []string{filepath.Dir(canonical)}
	for _, directory := range filepath.SplitList(os.Getenv("PATH")) {
		if _, err := os.Stat(filepath.Join(directory, "pfm")); os.IsNotExist(err) {
			testPath = append(testPath, directory)
		}
	}
	t.Setenv("PATH", strings.Join(testPath, string(os.PathListSeparator)))
	account := config.DefaultAccountDir(jailedHome, 1)
	if err := os.MkdirAll(account, 0o700); err != nil {
		t.Fatal(err)
	}
	content, err := seedConfigWith(map[string]any{"accounts": []map[string]any{{"id": 1, "configDir": account}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(jailedHome, "pfm.config.json"), content, 0o600); err != nil {
		t.Fatal(err)
	}
	StageGlobalAgents(t, jailedHome)
	t.Setenv("HERDR_CONFIG_PATH", StageHerdrShell(t, jailedHome))
	stageCloneZshrc(t, jailedHome)
	return root
}

// StageAccountLinks stages shared directories and files, then links them into an account.
func StageAccountLinks(t *testing.T, home, accountDir string, dirs []string, files map[string]string) {
	t.Helper()
	if err := os.MkdirAll(accountDir, 0o700); err != nil {
		t.Fatalf("create account directory %s: %v", accountDir, err)
	}
	for _, entry := range dirs {
		store := filepath.Join(home, ".claude", entry)
		if err := os.MkdirAll(store, 0o700); err != nil {
			t.Fatalf("create store directory %s: %v", store, err)
		}
		link := filepath.Join(accountDir, entry)
		if err := os.Symlink(store, link); err != nil {
			t.Fatalf("link account entry %s: %v", link, err)
		}
	}
	for name, seed := range files {
		store := filepath.Join(home, ".claude", name)
		if err := os.MkdirAll(filepath.Dir(store), 0o700); err != nil {
			t.Fatalf("create store directory for %s: %v", store, err)
		}
		if _, err := os.Lstat(store); errors.Is(err, fs.ErrNotExist) {
			if err := os.WriteFile(store, []byte(seed), 0o600); err != nil {
				t.Fatalf("create store file %s: %v", store, err)
			}
		} else if err != nil {
			t.Fatalf("inspect store file %s: %v", store, err)
		}
		link := filepath.Join(accountDir, name)
		if err := os.Symlink(store, link); err != nil {
			t.Fatalf("link account entry %s: %v", link, err)
		}
	}
}

func stageCloneZshrc(t testing.TB, home string) {
	t.Helper()
	shim := filepath.Join(checkoutRoot(), "pfm", "internal", "installer", "assets", "shim", "pfm.zsh")
	line := "[[ -r \"" + shim + "\" ]] && source \"" + shim + "\"\n"
	if err := os.WriteFile(filepath.Join(home, ".zshrc"), []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
}

func checkoutRoot() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(file))))
}

// ShippedHarnessPrompt returns the reviewed baseline carried by this build.
func ShippedHarnessPrompt(alias string) (string, error) {
	stem := "harness-original"
	if alias == "opus" {
		stem = "harness-opus"
	}
	base := filepath.ToSlash(filepath.Join(pfmengine.MustLookup(pfmengine.Claude).LongName, "baselines"))
	pin, err := harnessprompts.ReadPart(base + "/" + stem + ".sha256")
	if err != nil {
		return "", err
	}
	fields := strings.Fields(string(pin))
	if len(fields) != 2 {
		return "", fmt.Errorf("malformed %s baseline pin", stem)
	}
	content, err := harnessprompts.ReadPart(base + "/" + fields[1])
	return string(content), err
}

// StageHarnessPromptBaseline writes one baseline into a private fixture clone.
func StageHarnessPromptBaseline(t *testing.T, home, alias, stem, captured, name string) {
	t.Helper()
	sum := sha256.Sum256([]byte(captured))
	pin := hex.EncodeToString(sum[:]) + "  " + name + "\n"
	clone := filepath.Join(home, ".test-source")
	if err := os.MkdirAll(clone, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := paths.WriteSourceRepoMarker(home, clone); err != nil {
		t.Fatal(err)
	}
	dir, err := paths.HarnessBaselineDir(home)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for filename, data := range map[string]string{
		stem + ".sha256": pin,
		name:             captured,
		stem + ".model":  "claude-" + alias + "-5\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, filename), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// CleanHome stages a healthy target HOME and returns the runtime a clean
// diagnostic reads.
func CleanHome(t *testing.T, dirs []string, files map[string]string) config.Runtime {
	t.Helper()
	home := t.TempDir()
	releaseDatabases(t, home)
	claudeBinary := pfmengine.MustLookup(pfmengine.Claude).Binary
	canonicalDir := filepath.Join(home, ".local", "bin")
	hostShimDir := filepath.Join(t.TempDir(), "bin")
	for _, directory := range []string{
		canonicalDir,
		hostShimDir,
		filepath.Join(home, ".cc", "1"),
		filepath.Join(home, ".cc", "2"),
		filepath.Join(home, ".claude"),
		filepath.Join(home, ".codex"),
		filepath.Join(home, ".local", "state", "pfm"),
		filepath.Join(home, "proc"),
		filepath.Join(home, "tmux"),
	} {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []int{1, 2} {
		StageAccountLinks(t, home, config.DefaultAccountDir(home, id), dirs, files)
	}

	canonical := filepath.Join(canonicalDir, "pfm")
	if err := WriteExecutable(canonical, []byte("target-pfm"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := WriteExecutable(filepath.Join(hostShimDir, "pfm"), []byte("host-pfm"), 0o700); err != nil {
		t.Fatal(err)
	}
	managedClaude := filepath.Join(home, ".local", "share", "pfm", "install", "bin", claudeBinary)
	if err := os.MkdirAll(filepath.Dir(managedClaude), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := WriteExecutable(managedClaude, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(managedClaude, filepath.Join(canonicalDir, claudeBinary)); err != nil {
		t.Fatal(err)
	}
	// Match the installed-home overlay shape.
	for _, overlay := range []string{"pfm-statusline", "tmux-title-renudge"} {
		managedOverlay := filepath.Join(home, ".local", "share", "pfm", "install", "bin", overlay)
		if err := os.MkdirAll(filepath.Dir(managedOverlay), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := WriteExecutable(managedOverlay, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(managedOverlay, filepath.Join(canonicalDir, overlay)); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv(paths.EnvHome, home)
	t.Setenv(paths.EnvInstallMark, paths.InstallMark(home)) // as fleetSetenv: the jail home's mark
	configPath := filepath.Join(home, "pfm.config.json")
	if err := os.WriteFile(configPath, []byte(cleanHomeConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(paths.EnvConfig, configPath)
	StageSourceRepoMarker(t, home)
	StageGlobalAgents(t, home)
	stageCloneZshrc(t, home)
	// Pinned alongside HOME/PFM_HOME (L3-F9) — see the same comment in
	// fleetSetenv.
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv(paths.EnvCacheDB, filepath.Join(home, ".local", "state", "pfm", "pfm-cache.db"))
	t.Setenv(paths.EnvStateDB, filepath.Join(home, ".local", "state", "pfm", "pfm.db"))
	t.Setenv(paths.EnvSIDDir, filepath.Join(home, "sid"))
	t.Setenv(paths.EnvClaudeRoots, filepath.Join(home, ".claude", "projects"))
	managedDir := filepath.Join(home, "managed-settings.d")
	if err := os.MkdirAll(managedDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(managedDir, "pfm.json"),
		[]byte("{\"cleanupPeriodDays\":36500,\"prependPlugins\":[]}\n"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	t.Setenv(paths.EnvManagedSettingsDir, managedDir)
	t.Setenv(paths.EnvCodexHome, filepath.Join(home, ".codex"))
	t.Setenv(paths.EnvTmuxDir, filepath.Join(home, "tmux"))
	t.Setenv(paths.EnvTmuxConf, "/dev/null")
	t.Setenv(paths.EnvProcRoot, filepath.Join(home, "proc"))
	t.Setenv("PATH", canonicalDir+string(os.PathListSeparator)+hostShimDir)

	loadedRuntime, err := config.LoadRuntime("")
	if err != nil {
		t.Fatal(err)
	}
	return loadedRuntime
}

// pinGoDirs sets GOCACHE, GOPATH, GOMODCACHE and TEST_TELEMETRY_DIR — each only
// when unset — outside the jail, so a `go` child spawned under a jailed
// HOME/XDG_CONFIG_HOME never writes into the jail. Returns a non-zero exit code
// when a required value cannot be chosen or set; a missing user cache/home dir
// is reported and the variable left as it was.
func pinGoDirs(armed bool) int {
	if armed { // an armed unit binary starts no `go` child and pins no directory derived from the real home
		return 0
	}
	set := func(name, value string) int {
		if err := os.Setenv(name, value); err != nil {
			warnSetup("set %s: %v", name, err)
			return 1
		}
		return 0
	}
	// One door for all four lookups: paths.OSEnv wraps the same process
	// environment and home-directory reads this jail would otherwise call
	// directly.
	env := paths.OSEnv{}
	unset := func(name string) bool { return env.Get(name) == "" }
	goCache := env.Get("GOCACHE")
	if goCache == "" {
		if cache, err := os.UserCacheDir(); err != nil {
			warnSetup("GOCACHE left unpinned — user cache dir: %v", err)
		} else {
			goCache = filepath.Join(cache, "go-build")
			if code := set("GOCACHE", goCache); code != 0 {
				return code
			}
		}
	}
	if unset("TEST_TELEMETRY_DIR") {
		if goCache == "" {
			warnSetup("TEST_TELEMETRY_DIR left unpinned — GOCACHE is unavailable")
			return 1
		}
		telemetryDirectory, err := filepath.Abs(filepath.Join(goCache, "telemetry"))
		if err != nil {
			warnSetup("TEST_TELEMETRY_DIR left unpinned — resolve under GOCACHE: %v", err)
			return 1
		}
		if code := set("TEST_TELEMETRY_DIR", telemetryDirectory); code != 0 {
			return code
		}
	}
	gopath := env.Get("GOPATH")
	if gopath == "" {
		home, err := env.Home()
		if err != nil {
			warnSetup("GOPATH/GOMODCACHE left unpinned — user home dir: %v", err)
			return 0
		}
		gopath = filepath.Join(home, "go")
		if code := set("GOPATH", gopath); code != 0 {
			return code
		}
	}
	if unset("GOMODCACHE") {
		if code := set("GOMODCACHE", filepath.Join(filepath.SplitList(gopath)[0], "pkg", "mod")); code != 0 {
			return code
		}
	}
	return 0
}

// StageClaudePlugins stages the caller's plugin roster in a shared Claude store,
// each plugin enabled, installed and carrying its libexec/doctor.
func StageClaudePlugins(t *testing.T, store string, ids []string) {
	t.Helper()
	settingsPath := filepath.Join(store, "settings.json")
	raw, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]any
	if err := json.Unmarshal(raw, &document); err != nil {
		t.Fatal(err)
	}
	enabled := make(map[string]bool)
	records := make(map[string]any)
	for _, id := range ids {
		installPath := stagedPluginPath(store, id)
		doctor := filepath.Join(installPath, "libexec", "doctor")
		if err := os.MkdirAll(filepath.Dir(doctor), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := WriteExecutableNeverRun(doctor, []byte(stagedPluginDoctor), 0o755); err != nil {
			t.Fatal(err)
		}
		enabled[id] = true
		records[id] = []any{map[string]any{"installPath": installPath}}
	}
	document["enabledPlugins"] = enabled
	for path, value := range map[string]any{settingsPath: document, filepath.Join(store, "plugins", "installed_plugins.json"): map[string]any{"version": 2, "plugins": records}} {
		content, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}
