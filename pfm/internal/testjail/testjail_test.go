package testjail

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"syscall"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// keepAmbientChild marks the re-exec'd child that stands in for cmd/pfm's attach
// helper: it runs Run with KeepAmbientIdentity set.
const keepAmbientChild = "PFM_TEST_KEEP_AMBIENT_CHILD"

func TestMain(m *testing.M) {
	KeepAmbientIdentity = os.Getenv(keepAmbientChild) == "1"
	UnsetXDGConfigHome = os.Getenv(unsetXDGChild) == "1"
	os.Exit(Run(m))
}

// A `go` child (the self-update rebuild in internal/update, a `go run`) derives
// GOCACHE, GOPATH and GOMODCACHE from HOME when they are unset. Every jail rehomes HOME, so the
// cache would land under the jail root and a child still compiling at teardown
// makes RemoveAll fail with "directory not empty" — the flake
// TestKillSelfResolveAndInternalCLI showed under load (5/6 red). Run pins all
// three before any jail exists: each must be set and sit outside every jail root.
func TestRunKeepsTestScratchUnderTMPDIR(t *testing.T) {
	dir := t.TempDir()
	if got, want := filepath.Dir(filepath.Dir(dir)), paths.TempRoot(); got != want {
		t.Fatalf("t.TempDir() = %s, under %s; want TMPDIR %s (GOTMPDIR=%q)",
			dir, got, want, os.Getenv("GOTMPDIR"))
	}
}

// The operator's ~/.local/bin holds pfm's own `claude` launcher shim; a jailed
// test that resolves a binary through PATH must never reach it. Run strips it
// before the first test, so the live process PATH carries no such entry.
func TestRunScrubsTheOperatorLocalBinFromPATH(t *testing.T) {
	home, err := paths.OSEnv{}.Home()
	if err != nil {
		t.Fatalf("user home: %v", err)
	}
	operatorBin := filepath.Join(home, ".local", "bin")
	for _, entry := range filepath.SplitList(os.Getenv("PATH")) {
		if entry != "" && filepath.Clean(entry) == operatorBin {
			t.Fatalf("PATH %q still holds the operator's %s", os.Getenv("PATH"), operatorBin)
		}
	}
}

func TestPinGoDirsPreservesConfiguredGoCacheDirectories(t *testing.T) {
	configured := map[string]string{
		"GOCACHE":    filepath.Join(string(filepath.Separator), "configured", "build-cache"),
		"GOPATH":     filepath.Join(string(filepath.Separator), "configured", "go-path"),
		"GOMODCACHE": filepath.Join(string(filepath.Separator), "configured", "module-cache"),
	}
	for name, value := range configured {
		t.Setenv(name, value)
	}
	t.Setenv("TEST_TELEMETRY_DIR", filepath.Join(string(filepath.Separator), "configured", "telemetry"))
	if code := pinGoDirs(false); code != 0 {
		t.Fatalf("pin Go directories code=%d", code)
	}
	for name, want := range configured {
		if got := os.Getenv(name); got != want {
			t.Errorf("%s=%q, want configured directory %q", name, got, want)
		}
	}
}

// Run keeps child tools' XDG files inside the package jail.
func TestRunPinsXDGConfigHomeInsideTheJail(t *testing.T) {
	home := os.Getenv(paths.EnvHome)
	if home == "" {
		t.Fatal("PFM_HOME is unset — Run's own jail did not pin it")
	}
	if xdg, want := os.Getenv("XDG_CONFIG_HOME"), filepath.Join(home, ".config"); xdg != want {
		t.Fatalf("XDG_CONFIG_HOME = %q, want %q under the jailed PFM_HOME", xdg, want)
	}
}

func TestRunPinsSIDDirInsideTheJail(t *testing.T) {
	home := os.Getenv(paths.EnvHome)
	sid := os.Getenv(paths.EnvSIDDir)
	if sid != filepath.Join(home, "sid") {
		t.Fatalf("%s=%q, want sid directory under jail home %q", paths.EnvSIDDir, sid, home)
	}
	if info, err := os.Stat(sid); err != nil || !info.IsDir() {
		t.Fatalf("sid directory %q: %v, %v", sid, info, err)
	}
}

// TestRunPinsSourceRepoDiscoveryToAnEmptyDirectory pins the door that keeps every test off the
// checkout it runs from: PFM_SOURCE_REPO and the jail home's marker name one empty directory of the
// run, in the armed unit binary and the jail binary alike.
func TestRunPinsSourceRepoDiscoveryToAnEmptyDirectory(t *testing.T) {
	home := os.Getenv(paths.EnvHome)
	want := filepath.Join(home, "PFM_SOURCE_REPO")
	marker, markerErr := paths.ReadSourceRepoMarker(home)
	entries, readErr := os.ReadDir(want)
	got := fmt.Sprintf(
		"env=%s marker=%s %v entries=%d %v",
		os.Getenv("PFM_SOURCE_REPO"),
		marker,
		markerErr,
		len(entries),
		readErr,
	)
	if wantText := fmt.Sprintf("env=%s marker=%s <nil> entries=0 <nil>", want, want); got != wantText {
		t.Fatalf("source repository pin = %q, want %q", got, wantText)
	}
	root := Fleet(t)
	if marker, err := paths.ReadSourceRepoMarker(filepath.Join(root, "home")); err != nil || marker != want {
		t.Fatalf("fleet marker = %q, %v; want %q", marker, err, want)
	}
}

func TestEveryJailPinsAndSeedsPFMConfig(t *testing.T) {
	check := func(home, configPath string, extra map[string]any) {
		t.Helper()
		if configPath != filepath.Join(home, "pfm.config.json") {
			t.Fatalf("PFM_CONFIG=%q, want a config under %q", configPath, home)
		}
		body, err := os.ReadFile(configPath)
		if err != nil {
			t.Fatalf("seeded config = %q error %v", body, err)
		}
		var got map[string]any
		if err := json.Unmarshal(body, &got); err != nil {
			t.Fatalf("parse seeded config = %q: %v", body, err)
		}
		want := map[string]any{
			"version": float64(2),
			"claude":  map[string]any{"systemPrompt": "production"},
		}
		for key, value := range extra {
			want[key] = value
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("seeded config = %q, want %v", body, want)
		}
	}
	check(os.Getenv(paths.EnvHome), os.Getenv(paths.EnvConfig), nil)
	for _, builder := range []struct {
		build func(testing.TB) string
		extra map[string]any
	}{{Fleet, nil}, {InstalledHome, map[string]any{}}} {
		root := builder.build(t)
		home := filepath.Join(root, "home")
		if builder.extra != nil {
			builder.extra["accounts"] = []any{map[string]any{
				"id": float64(1), "configDir": config.DefaultAccountDir(home, 1),
			}}
		}
		check(home, os.Getenv(paths.EnvConfig), builder.extra)
	}
	_, environment := FleetEnv(t)
	var envHome, envConfig string
	for _, entry := range environment {
		if value, ok := strings.CutPrefix(entry, paths.EnvHome+"="); ok {
			envHome = value
		}
		if value, ok := strings.CutPrefix(entry, paths.EnvConfig+"="); ok {
			envConfig = value
		}
	}
	check(envHome, envConfig, nil)
	runtime := CleanHome(
		t,
		[]string{"projects", "file-history", "tasks", "session-env"},
		map[string]string{"settings.json": "{}\n"},
	)
	check(runtime.Paths.Home, os.Getenv(paths.EnvConfig), map[string]any{"ask": map[string]any{"engine": "claude"}})
}

// TestRunScrubsAmbientIdentity pins the jail's own scrub: an executor's shell
// carries a live tmux pane, chat socket, host Claude/Codex session id, or
// systemd service invocation id, and none of it may reach a jailed test — a
// test that needs one sets it back with t.Setenv.
func TestRunScrubsAmbientIdentity(t *testing.T) {
	for _, name := range []string{
		"TMUX",
		"TMUX_PANE",
		"CHAT_CALL_SOCKET",
		"CLAUDE_CODE_SESSION_ID",
		"CODEX_THREAD_ID",
		"INVOCATION_ID",
	} {
		if value := os.Getenv(name); value != "" {
			t.Fatalf("%s=%q after Run — ambient identity leaked into the jail", name, value)
		}
	}
}

// TestFleetPinsXDGConfigHomeInsideTheJail pins the per-test-fleet door.
func TestFleetPinsXDGConfigHomeInsideTheJail(t *testing.T) {
	root := Fleet(t)
	want := filepath.Join(root, "home", ".config")
	if got := os.Getenv("XDG_CONFIG_HOME"); got != want {
		t.Fatalf("XDG_CONFIG_HOME=%q, want %q under the fleet root", got, want)
	}
}

// TestCleanHomePinsXDGConfigHomeInsideTheJail pins the CleanHome door.
func TestCleanHomePinsXDGConfigHomeInsideTheJail(t *testing.T) {
	runtime := CleanHome(
		t,
		[]string{"projects", "file-history", "tasks", "session-env"},
		map[string]string{"settings.json": "{}\n"},
	)
	want := filepath.Join(runtime.Paths.Home, ".config")
	if got := os.Getenv("XDG_CONFIG_HOME"); got != want {
		t.Fatalf("XDG_CONFIG_HOME=%q, want %q under the CleanHome jail", got, want)
	}
}

func TestCleanHomeStagesOneSessionStoreAndManagedCleanup(t *testing.T) {
	runtime := CleanHome(
		t,
		[]string{"projects", "file-history", "tasks", "session-env"},
		map[string]string{"settings.json": "{}\n"},
	)
	home := runtime.Paths.Home
	if got := os.Getenv(paths.EnvClaudeRoots); got != filepath.Join(home, ".claude", "projects") {
		t.Fatalf("Claude roots=%q", got)
	}
	for _, entry := range []string{"projects", "file-history", "tasks", "session-env"} {
		store := filepath.Join(home, ".claude", entry)
		if info, err := os.Stat(store); err != nil || !info.IsDir() {
			t.Fatalf("store %s = %v, %v", store, info, err)
		}
		for _, account := range []string{"1", "2"} {
			link := filepath.Join(home, ".cc", account, entry)
			if target, err := os.Readlink(link); err != nil || target != store {
				t.Fatalf("%s → %q, %v; want %s", link, target, err, store)
			}
		}
	}

	for _, id := range []int{1, 2} {
		link := filepath.Join(config.DefaultAccountDir(home, id), "settings.json")
		if target, err := os.Readlink(link); err != nil || target != filepath.Join(home, ".claude", "settings.json") {
			t.Fatalf("settings link=%q error=%v", target, err)
		}
	}
	managed := filepath.Join(runtime.Paths.ManagedSettingsDir, "pfm.json")
	if raw, err := os.ReadFile(
		managed,
	); err != nil ||
		strings.TrimSpace(string(raw)) != `{"cleanupPeriodDays":36500,"prependPlugins":[]}` {
		t.Fatalf("managed settings=%q error=%v", raw, err)
	}
	if raw, err := os.ReadFile(
		filepath.Join(home, ".zshrc"),
	); err != nil ||
		!strings.Contains(string(raw), checkoutRoot()+"/pfm/internal/installer/assets/shim/pfm.zsh") {
		t.Fatalf("clone source line=%q error=%v", raw, err)
	}
}

func TestStageAccountLinks(t *testing.T) {
	home := t.TempDir()
	accountDir := filepath.Join(t.TempDir(), "account")
	entries := []string{"existing", "created"}
	existing := filepath.Join(home, ".claude", entries[0])
	if err := os.MkdirAll(existing, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".claude", "history.jsonl"), []byte("keep history"), 0o600); err != nil {
		t.Fatal(err)
	}
	StageAccountLinks(
		t,
		home,
		accountDir,
		entries,
		map[string]string{"settings.json": "{}\n", "history.jsonl": "replace history"},
	)
	if raw, err := os.ReadFile(
		filepath.Join(accountDir, "history.jsonl"),
	); err != nil ||
		string(raw) != "keep history" {
		t.Fatalf("existing file=%q error=%v", raw, err)
	}
	raw, err := os.ReadFile(filepath.Join(accountDir, "settings.json"))
	if err != nil || string(raw) != "{}\n" {
		t.Fatalf("file seed=%q error=%v", raw, err)
	}
	info, err := os.Stat(filepath.Join(home, ".claude", "settings.json"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("file mode=%v error=%v", info, err)
	}
	if target, err := os.Readlink(
		filepath.Join(accountDir, "settings.json"),
	); err != nil ||
		target != filepath.Join(home, ".claude", "settings.json") {
		t.Fatalf("file link=%q error=%v", target, err)
	}
	for _, entry := range entries {
		store := filepath.Join(home, ".claude", entry)
		if info, err := os.Stat(store); err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
			t.Fatalf("store %s = %v, %v; want a 0700 directory", store, info, err)
		}
		link := filepath.Join(accountDir, entry)
		if target, err := os.Readlink(link); err != nil || target != store {
			t.Fatalf("%s → %q, %v; want %s", link, target, err, store)
		}
		if resolved, err := filepath.EvalSymlinks(link); err != nil || resolved != store {
			t.Fatalf("resolve %s = %q, %v; want %s", link, resolved, err, store)
		}
	}
}

func TestInstalledHomeStagesCloneSourceLine(t *testing.T) {
	root := InstalledHome(t)
	path := filepath.Join(root, "home", ".zshrc")
	raw, err := os.ReadFile(path)
	if got, want := strings.ReplaceAll(
		fmt.Sprint(err, " ", string(raw)),
		checkoutRoot(),
		"{checkout}",
	), "<nil> [[ -r \"{checkout}/pfm/internal/installer/assets/shim/pfm.zsh\" ]] && source \"{checkout}/pfm/internal/installer/assets/shim/pfm.zsh\"\n"; got != want {
		t.Fatalf(".zshrc = %q, want %q", got, want)
	}
}

func TestRunCreatesDefaultAccountDir(t *testing.T) {
	dir := config.DefaultAccountDir(os.Getenv(paths.EnvHome), 1)
	info, err := os.Lstat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !info.IsDir() || info.Mode().Perm() != 0o700 {
		t.Fatalf("account dir %s: mode %v, want real directory (0700)", dir, info.Mode())
	}
}

func TestJailHomeSetupFailure(t *testing.T) {
	base := filepath.Join(t.TempDir(), "blocked")
	if err := os.WriteFile(base, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	cleanup, err := jailHome(base)
	defer cleanup()
	got := regexp.MustCompile(`pfm-jail-home-\d+`).ReplaceAllString(rooted(t, fmt.Sprint(err)), "pfm-jail-home-{n}")
	want := "create jailed home under {root}/001/blocked: mkdir {root}/001/blocked/pfm-jail-home-{n}: not a directory"
	if got != want || !errors.Is(err, syscall.ENOTDIR) {
		t.Fatalf("jail setup error = %q, want %q (ENOTDIR)", got, want)
	}
}

func TestInstalledHomeUsesAnAccountDirectory(t *testing.T) {
	root := InstalledHome(t)
	runtime, err := config.LoadRuntime("")
	if err != nil {
		t.Fatal(err)
	}
	want := config.DefaultAccountDir(filepath.Join(root, "home"), 1)
	if len(runtime.Config.Accounts) != 1 || runtime.Config.Accounts[0].ConfigDir != want {
		t.Fatalf("accounts=%+v want=%s", runtime.Config.Accounts, want)
	}
	info, err := os.Lstat(want)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
		t.Fatalf("account=%v error=%v", info, err)
	}
	if got := os.Getenv(paths.EnvClaudeRoots); got != filepath.Join(root, "claude") {
		t.Fatalf("roots=%s", got)
	}
}

func TestStageClaudePlugins(t *testing.T) {
	store := filepath.Join(t.TempDir(), ".claude")
	if err := os.MkdirAll(store, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(store, "settings.json"), []byte(`{"keep":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	StageClaudePlugins(t, store, []string{"fixture@market"})
	doctor := filepath.Join(store, "plugins", "cache", "fixture@market", "libexec", "doctor")
	if info, err := os.Stat(doctor); err != nil || info.Mode().Perm() != 0o755 {
		t.Fatalf("staged doctor %s: %v, want an executable file (mode 0755)", doctor, err)
	}
	raw, err := os.ReadFile(filepath.Join(store, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	var settings struct {
		Keep           bool
		EnabledPlugins map[string]bool
	}
	if err := json.Unmarshal(raw, &settings); err != nil {
		t.Fatal(err)
	}
	if !settings.Keep || !settings.EnabledPlugins["fixture@market"] {
		t.Fatalf("settings=%s", raw)
	}
	raw, err = os.ReadFile(filepath.Join(store, "plugins", "installed_plugins.json"))
	if err != nil {
		t.Fatal(err)
	}
	var record struct {
		Plugins map[string][]struct{ InstallPath string }
	}
	if err := json.Unmarshal(raw, &record); err != nil {
		t.Fatal(err)
	}
	entries := record.Plugins["fixture@market"]
	if len(entries) != 1 {
		t.Fatalf("record=%s", raw)
	}
	if info, err := os.Stat(entries[0].InstallPath); err != nil || !info.IsDir() {
		t.Fatalf("install=%v error=%v", info, err)
	}
}

// TestRunClearsTheLoginDefault: a host whose login shell exports the login
// default (CLAUDE_CONFIG_DIR plus its sentinel) must not reach a jailed test.
func TestRunClearsTheLoginDefault(t *testing.T) {
	for _, name := range []string{"CLAUDE_CONFIG_DIR", "PFM_CLAUDE_CONFIG_DIR_DEFAULT"} {
		if value := os.Getenv(name); value != "" {
			t.Errorf("%s=%q survived testjail.Run", name, value)
		}
	}
}

// BenchmarkInstalledHome builds the installed fleet a benchmark of an installed home stands on:
// Fleet and InstalledHome take a testing.TB.
func BenchmarkInstalledHome(b *testing.B) {
	for b.Loop() {
		InstalledHome(b)
	}
}
