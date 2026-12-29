//go:build e2e

package e2e

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// githubPluginsEnv names the folder standing in for the plugin folders GitHub
// serves the professor marketplace from: {folder}/{plugin}. The fence has no
// network, so `plugin install` copies a plugin's files from there, as real
// Claude copies its download into the install path; a plugin with no folder
// there installs an empty one, since only flights' tracetree kit is read.
// Every install then holds a healthy libexec/doctor unless its folder serves
// one, as every released plugin ships its own doctor that pfm doctor runs.
const githubPluginsEnv = "PFM_E2E_GITHUB_PLUGINS"

// TestClaudePluginInstallFixture is run by the jailed Claude stub for plugin
// commands. It writes enabledPlugins in settings.json and the plugin install
// records, and installs each plugin's files from githubPluginsEnv's folder.
func TestClaudePluginInstallFixture(t *testing.T) {
	if os.Getenv("PFM_E2E_CLAUDE_PLUGIN") != "1" {
		t.Skip("Claude plugin fixture subprocess only")
	}
	home := os.Getenv(e2eHomeEnv)
	// testjail.Run clears ambient CLAUDE_CONFIG_DIR before a fixture test.
	dir := os.Getenv("PFM_E2E_PLUGIN_CONFIG_DIR")
	if home == "" || dir == "" {
		t.Fatal("plugin fixture requires a private home and config dir")
	}
	relative, err := filepath.Rel(home, dir)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(os.PathSeparator)) {
		t.Fatalf("plugin fixture escaped its private home: %s", dir)
	}
	separator := -1
	for index, arg := range os.Args {
		if arg == "--" {
			separator = index
			break
		}
	}
	if separator < 0 || separator+1 >= len(os.Args) {
		t.Fatal("plugin fixture missing argv")
	}
	args := os.Args[separator+1:]
	pluginsDir := filepath.Join(dir, "plugins")
	if len(args) >= 4 && args[0] == "plugin" && args[1] == "marketplace" && args[2] == "add" {
		if err := os.MkdirAll(pluginsDir, 0o700); err != nil {
			t.Fatal(err)
		}
		return
	}
	if len(args) >= 4 && args[0] == "plugin" && args[1] == "marketplace" &&
		(args[2] == "remove" || args[2] == "update") {
		return
	}
	// An update moves the record of a plugin of the local marketplace to its copy's version; a GitHub one has
	// the fixture's one version.
	if len(args) >= 3 && args[0] == "plugin" && args[1] == "update" {
		if _, version := localPluginCopy(t, home, args[2]); version != "" {
			updatePluginRecordVersion(t, filepath.Join(pluginsDir, "installed_plugins.json"), args[2], version)
		}
		return
	}
	if len(args) == 3 && args[0] == "plugin" && args[1] == "list" && args[2] == "--json" {
		listEnabledPlugins(t, filepath.Join(dir, "settings.json"))
		return
	}
	if len(args) < 3 || args[0] != "plugin" || (args[1] != "install" && args[1] != "uninstall") {
		t.Fatalf("unexpected plugin command: %v", args)
	}
	id, uninstall := args[2], args[1] == "uninstall"
	// Claude records the scope of every install, user unless --scope names another.
	scope := "user"
	for index := 3; index+1 < len(args); index++ {
		if args[index] == "--scope" {
			scope = args[index+1]
		}
	}
	settingsPath := filepath.Join(dir, "settings.json")
	raw, err := os.ReadFile(settingsPath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	settings := map[string]any{}
	if err == nil {
		if err := json.Unmarshal(raw, &settings); err != nil {
			t.Fatal(err)
		}
	}
	enabled, _ := settings["enabledPlugins"].(map[string]any)
	if enabled == nil {
		enabled = map[string]any{}
	}
	if uninstall {
		delete(enabled, id)
	} else {
		enabled[id] = true
	}
	settings["enabledPlugins"] = enabled
	updated, err := json.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settingsPath, append(updated, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	installPath := filepath.Join(pluginsDir, "cache", id)
	if err := os.RemoveAll(installPath); err != nil {
		t.Fatal(err)
	}
	if !uninstall {
		if local, _ := localPluginCopy(t, home, id); local != "" {
			if err := os.CopyFS(installPath, os.DirFS(local)); err != nil {
				t.Fatal(err)
			}
		}
		if err := installGitHubPluginFiles(installPath, id); err != nil {
			t.Fatal(err)
		}
	}
	recordPath := filepath.Join(pluginsDir, "installed_plugins.json")
	record := struct {
		Plugins map[string][]map[string]string `json:"plugins"`
	}{Plugins: map[string][]map[string]string{}}
	if raw, err := os.ReadFile(recordPath); err == nil {
		if err := json.Unmarshal(raw, &record); err != nil {
			t.Fatal(err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if record.Plugins == nil {
		record.Plugins = map[string][]map[string]string{}
	}
	if uninstall {
		delete(record.Plugins, id)
	} else {
		record.Plugins[id] = []map[string]string{{"installPath": installPath, "scope": scope}}
		if _, version := localPluginCopy(t, home, id); version != "" {
			record.Plugins[id][0]["version"] = version
		}
	}
	updated, err = json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(recordPath, append(updated, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
}

// localPluginCopy is plugin id's copy in the professor-dev marketplace pfm keeps
// on a checkout host, and the version it names; both empty with no copy.
func localPluginCopy(t *testing.T, home, id string) (dir, version string) {
	t.Helper()
	name, _, _ := strings.Cut(id, "@")
	dir = filepath.Join(home, ".local", "share", "professor-dev", "plugins", name)
	raw, err := os.ReadFile(filepath.Join(dir, ".claude-plugin", "plugin.json"))
	if errors.Is(err, os.ErrNotExist) {
		return "", ""
	}
	manifest := struct {
		Version string `json:"version"`
	}{}
	if err := errors.Join(err, json.Unmarshal(raw, &manifest)); err != nil {
		t.Fatal(err)
	}
	return dir, manifest.Version
}

// listEnabledPlugins prints on one line the enabled plugins of settings, none
// where the file is missing; the stub cuts the test's own lines off it.
func listEnabledPlugins(t *testing.T, settings string) {
	t.Helper()
	raw, err := os.ReadFile(settings)
	if errors.Is(err, os.ErrNotExist) {
		raw = []byte("{}")
	} else if err != nil {
		t.Fatal(err)
	}
	var held struct {
		EnabledPlugins map[string]bool `json:"enabledPlugins"`
	}
	if err := json.Unmarshal(raw, &held); err != nil {
		t.Fatal(err)
	}
	list := []map[string]any{}
	for id, enabled := range held.EnabledPlugins {
		list = append(list, map[string]any{"id": id, "version": "1.0.0", "enabled": enabled})
	}
	printed, err := json.Marshal(list)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Println(string(printed))
}

func updatePluginRecordVersion(t *testing.T, record, id, version string) {
	t.Helper()
	raw, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	installed := struct {
		Plugins map[string][]map[string]string `json:"plugins"`
	}{}
	if err := json.Unmarshal(raw, &installed); err != nil {
		t.Fatal(err)
	}
	for _, entry := range installed.Plugins[id] {
		entry["version"] = version
	}
	updated, err := json.Marshal(installed)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(record, append(updated, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
}

// installGitHubPluginFiles fills installPath with plugin id's files from
// githubPluginsEnv's folder, or leaves it an empty folder when that folder
// holds none for the plugin, then gives it a healthy libexec/doctor where the
// folder served none.
func installGitHubPluginFiles(installPath, id string) error {
	root := os.Getenv(githubPluginsEnv)
	if root == "" {
		return fmt.Errorf("plugin fixture requires %s", githubPluginsEnv)
	}
	name, _, _ := strings.Cut(id, "@")
	source := filepath.Join(root, name)
	if _, err := os.Stat(source); errors.Is(err, fs.ErrNotExist) {
		if err := os.MkdirAll(installPath, 0o700); err != nil {
			return fmt.Errorf("create %s: %w", installPath, err)
		}
	} else if err != nil {
		return fmt.Errorf("inspect %s: %w", source, err)
	} else if err := os.CopyFS(installPath, os.DirFS(source)); err != nil {
		return fmt.Errorf("copy %s to %s: %w", source, installPath, err)
	}
	doctor := filepath.Join(installPath, "libexec", "doctor")
	if _, err := os.Stat(doctor); err == nil {
		return nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("inspect %s: %w", doctor, err)
	}
	if err := os.MkdirAll(filepath.Dir(doctor), 0o700); err != nil {
		return fmt.Errorf("create %s: %w", filepath.Dir(doctor), err)
	}
	body := "#!/bin/sh\necho 'ok " + name + ": e2e plugin healthy'\n"
	if err := testjail.WriteExecutable(doctor, []byte(body), 0o755); err != nil {
		return fmt.Errorf("write %s: %w", doctor, err)
	}
	return nil
}

func (h *e2eHarness) newHome(binary string) string {
	h.t.Helper()
	home := testjail.ShortRoot(h.t)
	for _, relative := range []string{
		".claude", ".cc/1", ".cc/2", ".cc/3",
		".codex", ".config", "proc", "cgroup", "tmux", "tmp", ".local/bin",
	} {
		if err := os.MkdirAll(filepath.Join(home, relative), 0o700); err != nil {
			h.t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(home, ".claude", "settings.json"), []byte("{}\n"), 0o600); err != nil {
		h.t.Fatal(err)
	}
	projects := filepath.Join(home, ".claude", "projects")
	if err := os.MkdirAll(projects, 0o700); err != nil {
		h.t.Fatal(err)
	}
	for id := 1; id <= len(managedSettings); id++ {
		path := filepath.Join(projects, fmt.Sprintf("fixture-%d.jsonl", id))
		if err := os.WriteFile(
			path,
			[]byte(fmt.Sprintf("{\"type\":\"fixture\",\"account\":%d}\n", id)),
			0o600,
		); err != nil {
			h.t.Fatal(err)
		}
	}
	if err := copyFile(binary, filepath.Join(home, e2eCanonicalPFM), 0o755); err != nil {
		h.t.Fatalf("stage pfm binary: %v", err)
	}
	testBinary, err := os.Executable()
	if err != nil {
		h.t.Fatal(err)
	}
	// Named a real vMAJOR.MINOR.PATCH string (matching the fixture's own
	// --version output below) rather than an arbitrary "fixture": pfm's
	// launcher now selects the versions/ candidate by parsed semantic
	// version, in Go, and an unparsed name is never chosen (see
	// internal/installer/claude_versions.go).
	native := filepath.Join(home, ".local", "share", "claude", "versions", "2.1.238")
	launcherEvidence := filepath.Join(home, "launcher-evidence")
	githubPlugins, err := filepath.Abs(filepath.Join("testdata", "github-plugins"))
	if err != nil {
		h.t.Fatal(err)
	}
	if _, err := os.Stat(githubPlugins); err != nil {
		h.t.Fatalf("stage the plugin folders GitHub serves: %v", err)
	}
	body := "#!/bin/sh\n" +
		"if [ \"${1-}\" = -p ]; then exec env PFM_E2E_CLAUDE_CAPTURE=1 " + shellQuoteFixture(testBinary) + " -test.run '^TestClaudeHarnessCaptureFixture$' -- \"$@\"; fi\n" +
		"if [ \"${1-}\" = plugin ] && [ \"${2-}\" = list ]; then PFM_E2E_CLAUDE_PLUGIN=1 " +
		"PFM_E2E_PLUGIN_CONFIG_DIR=\"$CLAUDE_CONFIG_DIR\" " + shellQuoteFixture(testBinary) +
		" -test.run '^TestClaudePluginInstallFixture$' -- \"$@\" | grep '^\\['; exit; fi\n" +
		"if [ \"${1-}\" = plugin ]; then exec env PFM_E2E_CLAUDE_PLUGIN=1 " +
		"PFM_E2E_PLUGIN_CONFIG_DIR=\"$CLAUDE_CONFIG_DIR\" " +
		githubPluginsEnv + "=" + shellQuoteFixture(githubPlugins) + " " + shellQuoteFixture(testBinary) +
		" -test.run '^TestClaudePluginInstallFixture$' -- \"$@\"; fi\n" +
		"if [ \"${1-}\" = --version ]; then printf '2.1.238 (Claude Code)\\n'; exit 0; fi\n" +
		"printf '%s\\n' \"${TMUX%%,*}\" \"$@\" > " + shellQuoteFixture(launcherEvidence) + "\n" +
		"exit 5\n"
	if err := os.MkdirAll(filepath.Dir(native), 0o700); err != nil {
		h.t.Fatal(err)
	}
	if err := testjail.WriteExecutable(native, []byte(body), 0o700); err != nil {
		h.t.Fatal(err)
	}
	if err := os.Symlink(native, filepath.Join(home, e2eCanonicalClaude)); err != nil {
		h.t.Fatal(err)
	}
	codex := filepath.Join(home, ".local", "bin", "codex")
	codexBody := "#!/bin/sh\n" +
		"if [ \"${1-}\" = app-server ]; then exec env PFM_E2E_CODEX_HOOK_FIXTURE=1 " + shellQuoteFixture(testBinary) + " -test.run '^TestCodexHookAPIFixture$'; fi\n" + `
if [ "${1-}" = --version ]; then printf 'codex-cli 0.149.0\n'; exit 0; fi
if [ "${1-}" = doctor ] && [ "${2-}" = --help ]; then printf 'usage: codex doctor\n'; exit 0; fi
if [ "${1-}" = doctor ]; then printf 'healthy\n'; exit 0; fi
if [ "$*" = 'mcp list --json' ]; then
	if grep -q '^\[mcp_servers.crosschat\]' "$CODEX_HOME/config.toml"; then
		printf '[{"name":"crosschat","enabled":true,"transport":{"command":"crosschat"}}]\n'
	else
		printf '[]\n'
	fi
	exit 0
fi
if [ "${1-}" = queue ] && [ "${2-}" = --help ]; then printf 'usage: codex queue\n'; exit 0; fi
exit 2
`
	if err := testjail.WriteExecutable(codex, []byte(codexBody), 0o700); err != nil {
		h.t.Fatal(err)
	}
	auth := filepath.Join(home, ".codex", "auth.json")
	if err := os.WriteFile(
		auth,
		[]byte(`{"tokens":{"access_token":"fixture-token","account_id":"fixture-account"}}`+"\n"),
		0o600,
	); err != nil {
		h.t.Fatal(err)
	}
	roots := make([]string, 0, len(managedSettings))
	for _, relative := range managedSettings {
		roots = append(roots, filepath.Join(home, filepath.Dir(relative), "projects"))
	}
	config := pfmconfig.Defaults(home, roots)
	content, err := pfmconfig.Marshal(config, false)
	if err != nil {
		h.t.Fatalf("marshal target-shape config: %v", err)
	}
	if err := os.WriteFile(filepath.Join(home, "pfm.config.json"), content, 0o600); err != nil {
		h.t.Fatal(err)
	}
	stageSchedulerFixtures(h.t, home)
	return home
}

func shellQuoteFixture(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}

func (h *e2eHarness) oldShapeHome(binary string) string {
	h.t.Helper()
	home := h.newHome(binary)
	for index, relative := range managedSettings {
		account := filepath.Dir(filepath.Join(home, relative))
		if err := os.MkdirAll(filepath.Join(account, "projects"), 0o700); err != nil {
			h.t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(home, relative), []byte("{}\n"), 0o600); err != nil {
			h.t.Fatal(err)
		}
		name := fmt.Sprintf("fixture-%d.jsonl", index+1)
		if err := os.Rename(
			filepath.Join(home, ".claude", "projects", name),
			filepath.Join(account, "projects", name),
		); err != nil {
			h.t.Fatal(err)
		}
	}
	return home
}

// refusalSnapshot includes directories and modes as well as file bytes and links.
func (h *e2eHarness) refusalSnapshot(home string) surfaceSnapshot {
	h.t.Helper()
	snapshot := surfaceSnapshot{}
	err := filepath.WalkDir(home, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(home, path)
		if err != nil {
			return err
		}
		value := info.Mode().String()
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			value += ":" + target
		case !info.IsDir():
			body, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			value += fmt.Sprintf(":%x", sha256.Sum256(body))
		}
		snapshot[filepath.ToSlash(relative)] = value
		return nil
	})
	if err != nil {
		h.t.Fatalf("snapshot refused home: %v", err)
	}
	return snapshot
}
