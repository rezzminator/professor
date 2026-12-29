package installer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/enginesync"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// engineSyncSubject names engine-sync in the doctor rows it reports and in those about its own files.
const engineSyncSubject = "engine-sync"

// ReportEngineSyncVersions diagnoses competing plugin and stable-link writers without changing them. The
// two-versions row names the Claude seats (the store and accountDirs) that run the plugin unpinned; with every
// such seat pinned to the stable binary the plugin's cached version writes nothing, and the row stays silent.
// runner runs each engine-sync binary it probes; nil is the real one.
func ReportEngineSyncVersions(
	w io.Writer,
	home string,
	env paths.Env,
	accountDirs []string,
	runner deps.Runner,
) (warnings, failures int) {
	rows := doctorRows{w: w}
	stable := enginesync.StablePath(env, home)
	if _, err := os.Stat(stable); errors.Is(err, fs.ErrNotExist) {
		return rows.warnings, rows.failures
	} else if err != nil {
		rows.fail(engineSyncSubject, "inspect stable %s: %v", stable, err)
		return rows.warnings, rows.failures
	}
	probe := func(binary string) (string, error) {
		selected := &paths.MapEnv{HomeDir: home, Values: map[string]string{enginesync.EnvBin: binary}}
		return (enginesync.Runner{Env: selected, Home: home, Exec: runner}).Version(context.Background())
	}
	stableVersion, err := probe(stable)
	if err != nil {
		rows.fail(engineSyncSubject, "%v", err)
		return rows.warnings, rows.failures
	}
	versions := filepath.Join(enginesync.DataHome(env, home), "versions")
	entries, err := os.ReadDir(versions)
	if errors.Is(err, fs.ErrNotExist) {
		return rows.warnings, rows.failures
	}
	if err != nil {
		rows.fail(engineSyncSubject, "inspect cache %s: %v", versions, err)
		return rows.warnings, rows.failures
	}
	cachedVersions := map[string]string{}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if _, err := enginesync.CompareVersions(entry.Name(), entry.Name()); err != nil {
			rows.warn(engineSyncSubject, "cache %s not probed: %v",
				filepath.Join(versions, entry.Name()), err)
			continue
		}
		binary := filepath.Join(versions, entry.Name(), "engine-sync")
		info, err := os.Lstat(binary)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			rows.fail(engineSyncSubject, "inspect cache %s: %v", binary, err)
			continue
		}
		if !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
			continue
		}
		version, err := probe(binary)
		if err != nil {
			rows.fail(engineSyncSubject, "cache %s: %v", binary, err)
			continue
		}
		cachedVersions[entry.Name()] = version
		order, err := enginesync.CompareVersions(stableVersion, version)
		if err != nil {
			rows.fail(engineSyncSubject, "%v", err)
			continue
		}
		if order < 0 {
			rows.warn(
				engineSyncSubject,
				"stable link moved backwards: stable %s at %s, cached %s at %s — start a new Claude session so the engine-sync plugin wrapper moves the stable link forward; inspect any FORCE=1 downgrade",
				stableVersion,
				stable,
				version,
				binary,
			)
		}
	}
	repo, cloned, err := RecordedGlobalClone(home)
	if err != nil {
		rows.fail(engineSyncSubject, "resolve plugin clone: %v", err)
		return rows.warnings, rows.failures
	}
	if !cloned {
		return rows.warnings, rows.failures
	}
	manifest := filepath.Join(repo, "plugins", "engine-sync", "plugins", "engine-sync", ".claude-plugin", "plugin.json")
	data, err := os.ReadFile(manifest)
	if errors.Is(err, fs.ErrNotExist) {
		return rows.warnings, rows.failures
	}
	if err != nil {
		rows.fail(engineSyncSubject, "read plugin manifest %s: %v", manifest, err)
		return rows.warnings, rows.failures
	}
	var plugin struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(data, &plugin); err != nil {
		rows.fail(engineSyncSubject, "parse plugin manifest %s: %v", manifest, err)
		return rows.warnings, rows.failures
	}
	cached, exists := cachedVersions[plugin.Version]
	if !exists || cached == stableVersion {
		return rows.warnings, rows.failures
	}
	unpinned := unpinnedEngineSyncSeats(&rows, stable, append([]string{ClaudeStore(home)}, accountDirs...))
	if len(unpinned) != 0 {
		rows.warn(
			engineSyncSubject,
			"two versions can write the same roots: stable %s at %s; plugin cache %s at %s; seats running the plugin without ENGINE_SYNC_BIN on the stable binary: %s — set ENGINE_SYNC_BIN to the stable binary for the plugin seat or disable that seat on this development host",
			stableVersion,
			stable,
			cached,
			filepath.Join(versions, plugin.Version, "engine-sync"),
			strings.Join(unpinned, ", "),
		)
	}
	return rows.warnings, rows.failures
}

// unpinnedEngineSyncSeats names each seat whose settings.json enables an
// engine-sync@* plugin while its env.ENGINE_SYNC_BIN is not the stable binary:
// the cleaned stable path, or any spelling that resolves to the same target
// (the wrapper runs whatever the pin resolves to). A stable path that cannot be
// resolved leaves only its cleaned spelling, and the cause rides each unpinned
// seat. Seats sharing one settings.json (an account links the store's) are
// judged once; a missing file enables nothing; one that is not a regular file,
// or cannot be read or parsed, is a FAIL row naming it, and the other seats are
// still judged.
func unpinnedEngineSyncSeats(rows *doctorRows, stable string, seats []string) (unpinned []string) {
	resolved, resolveErr := filepath.EvalSymlinks(stable)
	isStable := func(bin string) bool {
		if filepath.Clean(bin) == filepath.Clean(stable) {
			return true
		}
		// A pin that does not resolve is unusable to the wrapper too: unpinned.
		target, err := filepath.EvalSymlinks(bin)
		return resolveErr == nil && err == nil && target == resolved
	}
	unresolved := ""
	if resolveErr != nil {
		unresolved = "; stable unresolved: " + resolveErr.Error()
	}
	seen := map[string]bool{}
	for _, seat := range seats {
		path := filepath.Join(seat, claudeSettingsName)
		physical := paths.PhysicalPath(path)
		if seen[physical] {
			continue
		}
		seen[physical] = true
		document, err := readClaudeSettings(path)
		if err != nil {
			rows.fail(engineSyncSubject, "seat settings: %v", err)
			continue
		}
		if !engineSyncPluginEnabled(document) {
			continue
		}
		env, _ := document["env"].(map[string]any)
		value, set := env[enginesync.EnvBin]
		bin, isString := value.(string)
		switch {
		case !set:
			unpinned = append(unpinned, path+" ("+enginesync.EnvBin+" unset"+unresolved+")")
		case !isString || !isStable(bin):
			unpinned = append(unpinned, fmt.Sprintf("%s (%s=%v%s)", path, enginesync.EnvBin, value, unresolved))
		}
	}
	return unpinned
}

// engineSyncPluginEnabled reports whether document's enabledPlugins turns on
// an engine-sync plugin from any marketplace.
func engineSyncPluginEnabled(document map[string]any) bool {
	enabled, _ := document["enabledPlugins"].(map[string]any)
	for id, value := range enabled {
		if strings.HasPrefix(id, "engine-sync@") && value == true {
			return true
		}
	}
	return false
}
