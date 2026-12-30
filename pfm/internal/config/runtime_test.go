package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

func TestResolveDevVersion(t *testing.T) {
	stamp := func(revision, modified string) []debug.BuildSetting {
		return []debug.BuildSetting{{Key: "vcs.revision", Value: revision}, {Key: "vcs.modified", Value: modified}}
	}
	const full = "8f9b8bb29513ff82f0ce31d5fc4547f9e30b7071"
	for _, tc := range []struct {
		name     string
		settings []debug.BuildSetting
		want     string
	}{
		{"no settings", nil, "dev"},
		{"vcs present but no revision key", []debug.BuildSetting{{Key: "vcs", Value: "git"}}, "dev"},
		{"clean checkout", stamp(full, "false"), "dev (8f9b8bb29513)"},
		{"modified checkout", stamp(full, "true"), "dev (8f9b8bb29513, modified)"},
		{"short revision", stamp("8f9b8bb", "false"), "dev (8f9b8bb)"},
	} {
		wantEqual(t, tc.name, ResolveDevVersion(tc.settings), tc.want)
	}
	wantEqual(t, "ldflags stamp", DisplayVersion("v0.67.0"), "v0.67.0")
}

func brokenConfig(t *testing.T) string {
	t.Helper()
	t.Setenv(paths.EnvHome, t.TempDir())
	return writeFile(t, filepath.Join(t.TempDir(), "config.toml"), "this is [not a config\n")
}

// jailHome points the process at a temp home with no config or database overrides.
func jailHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv(paths.EnvHome, home)
	t.Setenv(paths.EnvConfig, "")
	return home
}

func mustLoadRuntime(t *testing.T, path string) Runtime {
	t.Helper()
	runtime, err := LoadRuntime(path)
	must(t, err)
	return runtime
}

// A command acting on defaults the operator did not choose is worse than one that stops.
func TestLoadRuntimeRefusesABrokenConfig(t *testing.T) {
	if _, err := LoadRuntime(brokenConfig(t)); err == nil {
		t.Fatal("LoadRuntime() accepted a broken config")
	}
}

// The diagnostic loader is usable on a broken config, and the error still reaches the command.
func TestLoadDiagnosticRuntimeRunsOnDefaultsAndCarriesTheError(t *testing.T) {
	path := brokenConfig(t)
	runtime, err := LoadDiagnosticRuntime(path)
	must(t, err)
	if runtime.ConfigError == nil {
		t.Fatal("ConfigError is nil: the broken config vanished from the command surface")
	}
	if runtime.Config.Path != path || !runtime.Config.Exists || len(runtime.Config.Accounts) == 0 {
		t.Fatalf("Config = %+v, want defaults stamped with the broken path", runtime.Config)
	}
	wantEqual(t, "Paths.Home", runtime.Paths.Home, os.Getenv(paths.EnvHome))
}

// Codex roots follow the account roster.
func TestLoadRuntimePointsTheEngineRootsAtTheRoster(t *testing.T) {
	t.Setenv(paths.EnvHome, t.TempDir())
	runtime := mustLoadRuntime(t, filepath.Join(t.TempDir(), "absent.toml"))
	got, want := runtime.Paths.Roots[pfmengine.Codex], runtime.Config.CodexHomes()
	if len(got) != len(want) || (len(got) != 0 && got[0] != want[0]) {
		t.Fatalf("codex roots = %v, want the roster's homes %v", got, want)
	}
	wantEqual(t, "ConfigError on an absent config", runtime.ConfigError, nil)
}

// Claude roots are the transcript store paths.Resolve names, whatever the roster; jail roots win.
func TestLoadRuntimeClaudeRoots(t *testing.T) {
	for _, jail := range []bool{false, true} {
		home := jailHome(t)
		a, b := filepath.Join(home, "a"), filepath.Join(home, "b")
		want := []string{filepath.Join(home, ".claude", "projects")}
		roots := ""
		if jail {
			roots, want = a+string(os.PathListSeparator)+b, []string{a, b}
		}
		t.Setenv(paths.EnvClaudeRoots, roots)
		config := writeFile(t, filepath.Join(home, "config.json"), fmt.Sprintf(
			`{"version":2,"accounts":[{"id":1,"configDir":%q},{"id":2,"configDir":%q},{"id":3,"configDir":%q}]}`,
			filepath.Join(home, ".cc", "1"), filepath.Join(home, ".cc", "2"), filepath.Join(home, ".cc", "3")))
		wantEqual(t, fmt.Sprintf("jail=%t Claude roots", jail),
			mustLoadRuntime(t, config).Paths.Roots[pfmengine.Claude], want)
	}
}

func wantExplicit(t *testing.T, path string, want bool) {
	t.Helper()
	wantEqual(t, fmt.Sprintf("LoadRuntime(%q).ConfigExplicit", path), mustLoadRuntime(t, path).ConfigExplicit, want)
}

// Issue #24: a named spelling of the resolved default path is the same as an omitted flag.
func TestLoadRuntimeRecordsWhetherConfigWasExplicit(t *testing.T) {
	home := jailHome(t)
	must(t, paths.WriteSourceRepoMarker(home, mkdir(t, filepath.Join(home, "pfm"))))
	wantExplicit(t, "", false)
	defaultPath, err := ResolvePath(home)
	must(t, err)
	wantExplicit(t, filepath.Dir(defaultPath)+"/../pfm/"+filepath.Base(defaultPath), false)
	// A relative spelling of the default, resolved against the working directory.
	t.Chdir(home)
	relative, err := filepath.Rel(home, defaultPath)
	must(t, err)
	wantExplicit(t, relative, false)
	wantExplicit(t, filepath.Join(t.TempDir(), "explicit.json"), true)
}

// pfm-update-2#F29: with PFM_CONFIG set the override is the default, and the clone's spelling is not.
func TestLoadRuntimeDefaultUnderAConfigOverrideIsNotExplicit(t *testing.T) {
	home := jailHome(t)
	repo := mkdir(t, filepath.Join(home, "pfm"))
	must(t, paths.WriteSourceRepoMarker(home, repo))
	override := filepath.Join(t.TempDir(), FileName)
	t.Setenv(paths.EnvConfig, override)
	got, err := ResolvePath(home)
	must(t, err)
	wantEqual(t, "ResolvePath under the override", got, override)
	wantExplicit(t, override, false)
	wantExplicit(t, filepath.Join(repo, FileName), true)
}

// A jailed override is writable; a home without a marker has no default writer target.
func TestConfigInitWritesInsideTheJailAndRefusesMissingSourceRepo(t *testing.T) {
	home := jailHome(t)
	path := filepath.Join(home, "pfm.config.json")
	t.Setenv(paths.EnvConfig, path)
	runtime := mustLoadRuntime(t, "")
	wantEqual(t, "config path", runtime.Config.Path, path)
	must(t, WriteDefault(path, runtime.Paths.Home, runtime.Paths.Roots[pfmengine.Claude], false))
	_, err := os.Stat(path)
	must(t, err)
	t.Setenv(paths.EnvConfig, "")
	runtime = mustLoadRuntime(t, "")
	if runtime.Config.Path != "" || runtime.Config.Exists {
		t.Fatalf("unresolved config = %+v", runtime.Config)
	}
	err = WriteDefault("", home, nil, false)
	if err == nil || !strings.Contains(err.Error(), "no source repo recorded") {
		t.Fatalf("WriteDefault without a marker = %v", err)
	}
}

// Only a nil runtime loads the default, whose broken config is still an error.
func TestRuntimeOrDefaultUsesTheCallersRuntimeAsGiven(t *testing.T) {
	given := Runtime{Config: Config{Path: "/given/config.toml"}}
	got, err := RuntimeOrDefault(&given)
	must(t, err)
	wantEqual(t, "given runtime", got.Config.Path, "/given/config.toml")
	home := jailHome(t)
	t.Setenv(paths.EnvConfig, writeFile(t, filepath.Join(home, "pfm.config.json"), "this is [not a config\n"))
	if runtime, err := RuntimeOrDefault(nil); err == nil {
		t.Fatalf("RuntimeOrDefault(nil) ran on %+v past a broken default config", runtime.Config)
	}
}

func TestStateDatabasePrecedence(t *testing.T) {
	home := jailHome(t)
	path := writeConfig(t, `{"version":2,"state":{"db":"~/x/a.db","cacheDb":"~/x/b.db"}}`)
	env := filepath.Join(home, "env")
	for _, tc := range []struct{ name, stateEnv, cacheEnv, state, cache string }{
		{"config", "", "", filepath.Join(home, "x", "a.db"), filepath.Join(home, "x", "b.db")},
		{"env", env + "/state.db", env + "/cache.db", env + "/state.db", env + "/cache.db"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(paths.EnvStateDB, tc.stateEnv)
			t.Setenv(paths.EnvCacheDB, tc.cacheEnv)
			got := mustLoadRuntime(t, path)
			wantEqual(t, "state db", got.Paths.StateDB, tc.state)
			wantEqual(t, "cache db", got.Paths.CacheDB, tc.cache)
			wantSources(t, got.Config, SourceFile, "state.db", "state.cacheDb")
		})
	}
}

func TestStatePathsFromPrecedence(t *testing.T) {
	for _, tc := range []struct {
		name, config, stateEnv, cacheEnv, stateKey, cacheKey string
		missing, wantError                                   bool
	}{
		{name: "both env skip broken config", config: "not json", stateEnv: "env-state", cacheEnv: "env-cache", stateKey: "env-state", cacheKey: "env-cache"},
		{name: "one env and config", config: `{"version":2,"state":{"db":"~/key-state.db","cacheDb":"~/key-cache.db"}}`, stateEnv: "env-state", stateKey: "env-state", cacheKey: "key-cache.db"},
		{name: "config keys", config: `{"version":2,"state":{"db":"~/key-state.db","cacheDb":"~/key-cache.db"}}`, stateKey: "key-state.db", cacheKey: "key-cache.db"},
		{name: "no state object", config: `{"version":2}`},
		{name: "missing config file", missing: true},
		{name: "explicit missing config file", missing: true},
		{name: "broken config", config: "not json", wantError: true},
		{name: "unrelated invalid key keeps state", config: `{"version":2,"accounts":[],"ask":{"engine":"cc"},"state":{"db":"~/key-state.db"}}`, stateKey: "key-state.db"},
		{name: "unsupported version", config: `{"version":99,"state":{"db":"~/key-state.db"}}`, wantError: true},
		{name: "empty state key", config: `{"version":2,"state":{"db":" "}}`, wantError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			configPath := filepath.Join(home, "pfm.config.json")
			if !tc.missing {
				writeFile(t, configPath, tc.config)
			}
			env := &paths.MapEnv{Values: map[string]string{
				paths.EnvConfig: configPath, paths.EnvStateDB: tc.stateEnv, paths.EnvCacheDB: tc.cacheEnv,
			}}
			if tc.name == "missing config file" {
				delete(env.Values, paths.EnvConfig)
			}
			state, cache, err := StatePathsFrom(env, home)
			if tc.wantError {
				if err == nil || !strings.Contains(err.Error(), configPath) {
					t.Fatalf("error = %v, want config path", err)
				}
				return
			}
			must(t, err)
			wantState, wantCache := paths.DefaultStateDB(home), paths.DefaultCacheDB(home)
			if tc.stateKey != "" {
				wantState = tc.stateKey
				if tc.stateEnv == "" {
					wantState = filepath.Join(home, tc.stateKey)
				}
			}
			if tc.cacheKey != "" {
				wantCache = tc.cacheKey
				if tc.cacheEnv == "" {
					wantCache = filepath.Join(home, tc.cacheKey)
				}
			}
			wantEqual(t, "state, cache", []string{state, cache}, []string{wantState, wantCache})
		})
	}
}

func TestLoadRuntimeUnusableMarker(t *testing.T) {
	for _, tc := range []struct {
		name               string
		load               func(string) (Runtime, error)
		refuse, diagnostic bool
	}{
		{"ordinary", LoadRuntime, true, false},
		{"install", LoadInstallRuntime, false, false},
		{"diagnostic", LoadDiagnosticRuntime, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := jailHome(t)
			vanishedClone(t, home)
			got, err := tc.load("")
			named := func(err error) string { return strings.ReplaceAll(fmt.Sprint(err), home, "{home}") }
			if tc.refuse {
				wantEqual(t, "error", named(err), vanishedCloneError)
				wantEqual(t, "unusable", errors.Is(err, paths.ErrSourceRepoUnusable), true)
				return
			}
			if err != nil || got.Config.Path != "" || got.Config.Exists {
				t.Fatalf("runtime marker load: path=%q exists=%v err=%v", got.Config.Path, got.Config.Exists, err)
			}
			if tc.diagnostic {
				wantEqual(t, "diagnostic error", named(got.ConfigError), vanishedCloneError)
				wantEqual(t, "unusable", errors.Is(got.ConfigError, paths.ErrSourceRepoUnusable), true)
			}
		})
	}
}

func TestDiagnosticStatePaths(t *testing.T) {
	for _, tc := range []struct{ name, content, state string }{
		{"unrelated key", `{"version":2,"accounts":[],"ask":{"engine":"cc"},"state":{"db":"~/diag.db"}}`, "diag.db"},
		{"broken JSON", `{"version":2`, ""},
		{"invalid state", `{"version":2,"state":{"db":false}}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := jailHome(t)
			t.Setenv(paths.EnvStateDB, "")
			t.Setenv(paths.EnvCacheDB, "")
			resolved, err := paths.Resolve()
			must(t, err)
			path := writeFile(t, filepath.Join(home, FileName), tc.content)
			got, err := LoadDiagnosticRuntime(path)
			want := resolved.StateDB
			if tc.state != "" {
				want = filepath.Join(home, tc.state)
			}
			if err != nil || got.ConfigError == nil || !got.Config.Exists || got.Paths.StateDB != want ||
				got.Paths.CacheDB != resolved.CacheDB || !strings.Contains(got.ConfigError.Error(), path) {
				t.Fatalf("diagnostic paths=%q,%q exists=%v load=%v config=%v, want state=%q",
					got.Paths.StateDB, got.Paths.CacheDB, got.Config.Exists, err, got.ConfigError, want)
			}
			if tc.name == "broken JSON" && !strings.Contains(got.ConfigError.Error(), "JSON") {
				t.Fatalf("broken JSON config error = %v, want parse error", got.ConfigError)
			}
			defer UseConfigPath(got.Config.Path, got.Config.State)()
			state, cache, err := StatePathsFrom(paths.OSEnv{}, home)
			must(t, err)
			wantEqual(
				t,
				"diagnostic store paths",
				[]string{state, cache},
				[]string{got.Paths.StateDB, got.Paths.CacheDB},
			)
			stateEnv, cacheEnv := filepath.Join(home, "env-state.db"), filepath.Join(home, "env-cache.db")
			for _, over := range [][2]string{{stateEnv, ""}, {"", cacheEnv}, {stateEnv, cacheEnv}} {
				env := &paths.MapEnv{Values: map[string]string{}}
				wantPaths := []string{got.Paths.StateDB, got.Paths.CacheDB}
				for i, key := range []string{paths.EnvStateDB, paths.EnvCacheDB} {
					if over[i] != "" {
						env.Values[key], wantPaths[i] = over[i], over[i]
					}
				}
				state, cache, err := StatePathsFrom(env, home)
				must(t, err)
				wantEqual(t, fmt.Sprintf("snapshot overrides=%v", env.Values), []string{state, cache}, wantPaths)
			}
		})
	}
}

func TestStatePathsFromMarkerResolution(t *testing.T) {
	for _, tc := range []struct {
		name, override       string
		missingClone, pinned bool
	}{
		{"vanished clone", "", true, false},
		{"whitespace override", "   ", false, false},
		{"vanished clone, process pinned to no config", "", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			missing := filepath.Join(home, "missing-clone")
			if tc.missingClone {
				vanishedClone(t, home)
			}
			env := &paths.MapEnv{Values: map[string]string{paths.EnvConfig: tc.override}}
			if tc.pinned {
				defer UseConfigPath("")()
			}
			state, cache, err := StatePathsFrom(env, home)
			if tc.missingClone && !tc.pinned {
				if state != "" || cache != "" || !errors.Is(err, paths.ErrSourceRepoUnusable) ||
					!strings.Contains(err.Error(), missing) {
					t.Fatalf("marker state paths=%q,%q err=%v, want unusable clone", state, cache, err)
				}
				return
			}
			if err != nil || state != paths.DefaultStateDB(home) || cache != paths.DefaultCacheDB(home) {
				t.Fatalf("%s: state paths=%q,%q err=%v, want defaults", tc.name, state, cache, err)
			}
		})
	}
}

func TestStatePathsFromPinnedConfig(t *testing.T) {
	home := t.TempDir()
	pinned, fromEnv := filepath.Join(home, "pinned.json"), filepath.Join(home, "env.json")
	for path, content := range map[string]string{
		pinned:  `{"version":2,"state":{"db":"~/pinned.db"}}`,
		fromEnv: `{"version":2,"state":{"db":"~/env.db"}}`,
	} {
		writeFile(t, path, content)
	}
	for _, stateEnv := range []string{"", "/env/state.db"} {
		t.Run("state="+stateEnv, func(t *testing.T) {
			env := &paths.MapEnv{Values: map[string]string{paths.EnvConfig: fromEnv, paths.EnvStateDB: stateEnv}}
			restore := UseConfigPath(pinned)
			defer restore()
			state, cache, err := StatePathsFrom(env, home)
			want := filepath.Join(home, "pinned.db")
			if stateEnv != "" {
				want = stateEnv
			}
			if err != nil || state != want || cache != paths.DefaultCacheDB(home) {
				t.Fatalf("pinned paths=%q,%q err=%v, want %q", state, cache, err, want)
			}
			restoreNested := UseConfigPath(fromEnv)
			restoreNested()
			var wg sync.WaitGroup
			for range 16 {
				wg.Go(func() {
					restoreSame := UseConfigPath(pinned)
					defer restoreSame()
					got, _, readErr := StatePathsFrom(env, home)
					if readErr != nil || got != want {
						t.Errorf("concurrent pinned state=%q err=%v, want %q", got, readErr, want)
					}
				})
			}
			wg.Wait()
			restore()
			state, _, err = StatePathsFrom(env, home)
			want = filepath.Join(home, "env.db")
			if stateEnv != "" {
				want = stateEnv
			}
			if err != nil || state != want {
				t.Fatalf("restored state=%q err=%v, want %q", state, err, want)
			}
		})
	}
}

// Every engine's dependency row probes the binary the runtime is configured
// to launch, OpenCode included: a doctor or install preflight that probed the
// default name would vouch for a binary pfm never runs.
func TestDepsOptionsProbesEveryConfiguredEngineBinary(t *testing.T) {
	var runtime Runtime
	runtime.Paths.Home = "/jail/home"
	runtime.Config.Claude.Binary = "/opt/example/claude-pinned"
	runtime.Config.Codex.Binary = "/opt/example/codex-pinned"
	runtime.Config.OpenCode.Binary = "/opt/example/opencode-pinned"
	runtime.Config.OMP.Binary = "/opt/example/omp-pinned"
	got := map[pfmengine.ID]string{}
	for _, entry := range deps.Registry(runtime.DepsOptions()) {
		if entry.Engine != "" {
			got[entry.Engine] = entry.Command
		}
	}
	want := map[pfmengine.ID]string{
		pfmengine.Claude:   "/opt/example/claude-pinned",
		pfmengine.Codex:    "/opt/example/codex-pinned",
		pfmengine.OpenCode: "/opt/example/opencode-pinned",
		pfmengine.OMP:      "/opt/example/omp-pinned",
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("engine row commands = %v, want %v", got, want)
	}
	// The memory limit's commands are probed only while it has one.
	for limit, omit := range map[int]bool{0: true, 24: false} {
		runtime.Config.Chat.MemoryLimitGB = limit
		if got := runtime.DepsOptions().OmitChatMemory; got != omit {
			t.Errorf("limit %d GB: OmitChatMemory = %t, want %t", limit, got, omit)
		}
	}
}
