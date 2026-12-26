package hostcheck

import (
	"path/filepath"
	"syscall"
	"testing"
)

const (
	hookModulesFlag = "tengu_plugin_hooks_modules"
	hookModulesOff  = `{"cachedGrowthBookFeatures":{"` + hookModulesFlag + `":false}}`
)

// installRecord writes dir's installed_plugins.json, one plugin id per install path.
func installRecord(t *testing.T, dir string, idPaths ...string) {
	t.Helper()
	plugins := ""
	for i := 0; i < len(idPaths); i += 2 {
		if i > 0 {
			plugins += ","
		}
		plugins += `"` + idPaths[i] + `":[{"scope":"user","installPath":"` + idPaths[i+1] + `"}]`
	}
	writeFile(t, filepath.Join(dir, "plugins", "installed_plugins.json"),
		`{"version":2,"plugins":{`+plugins+`}}`)
}

// installModulePlugin records thinking-harder@professor, whose hooks.json declares modules.
func installModulePlugin(t *testing.T, dir string) {
	t.Helper()
	installPath := filepath.Join(dir, "plugins", "cache", "thinking-harder")
	writeFile(t, filepath.Join(installPath, "hooks", "hooks.json"), `{"modules":["./plugin.ts"]}`)
	installRecord(t, dir, "thinking-harder@professor", installPath)
}

// installDirectoryPlugin records thinking-harder@professor as installed from a snapshot
// without hook modules while professor is a directory marketplace whose folder
// ./plugins/thinking-harder declares them (or not): Claude Code runs the folder.
func installDirectoryPlugin(t *testing.T, dir string, folderModules bool, manifest string) (root, snapshot string) {
	t.Helper()
	root = filepath.Join(t.TempDir(), "professor")
	snapshot = filepath.Join(dir, "plugins", "cache", "professor", "thinking-harder")
	writeFile(t, filepath.Join(snapshot, "hooks", "hooks.json"), `{"hooks":{}}`)
	if folderModules {
		writeFile(t, filepath.Join(root, "plugins", "thinking-harder", "hooks", "hooks.json"),
			`{"modules":["./plugin.ts"]}`)
	}
	if manifest != "" {
		writeFile(t, filepath.Join(root, ".claude-plugin", "marketplace.json"), manifest)
	}
	installRecord(t, dir, "thinking-harder@professor", snapshot)
	writeFile(t, filepath.Join(dir, "plugins", "known_marketplaces.json"),
		`{"professor":{"source":{"source":"directory","path":"`+root+`"}}}`)
	return root, snapshot
}

const listedManifest = `{"name":"professor","plugins":[{"name":"thinking-harder","source":"./plugins/thinking-harder"}]}`

// hookOffRow is the cached-false warning at statePath, naming installed (" (installed: …)" or "").
func hookOffRow(statePath, installed string) Row {
	return warn(checkFunctionHookModules, statePath,
		"cachedGrowthBookFeatures."+hookModulesFlag+" is false: Claude Code loads no function-hook plugin "+
			"module in this account"+installed+"; a gateway host never refreshes this GrowthBook cache, and "+
			"CLAUDE_CODE_ENABLE_FUNCTION_HOOKS=1 does not override a cached false",
		"with no Claude chat running in this account (pfm chat ls), set cachedGrowthBookFeatures."+
			hookModulesFlag+" to true in "+statePath+", then start a new chat; "+
			"a later GrowthBook fetch that serves false undoes it")
}

func unparsableRow(path, decodeError, unknown string) Row {
	return warn(checkFunctionHookModules, path,
		"cannot parse "+path+": "+decodeError+" — "+unknown,
		"repair the JSON in "+path+", then rerun pfm doctor")
}

const installedThinking = " (installed: thinking-harder@professor)"

func TestFunctionHookModules(t *testing.T) {
	const loadsUnknown = "which folder Claude Code loads plugin thinking-harder@professor from, " +
		"and so its hook modules, is unknown"
	tests := []struct {
		name  string
		state string // .claude.json text; "" writes none
		check func(t *testing.T, env Env, dir, statePath string)
	}{
		{
			"cached false warns with cause and fix", hookModulesOff,
			func(t *testing.T, env Env, dir, statePath string) {
				installModulePlugin(t, dir)
				assertHooks(t, env, hookOffRow(statePath, installedThinking))
			},
		},
		{
			"cached true is clean", `{"cachedGrowthBookFeatures":{"` + hookModulesFlag + `":true}}`,
			func(t *testing.T, env Env, dir, _ string) {
				installModulePlugin(t, dir)
				assertHooks(t, env)
			},
		},
		// An unset flag, or no state file at all, loads the modules.
		{"no state file is clean", "", func(t *testing.T, env Env, dir, _ string) {
			installModulePlugin(t, dir)
			assertHooks(t, env)
		}},
		{
			"unset flag is clean", `{"cachedGrowthBookFeatures":{"other":true}}`,
			func(t *testing.T, env Env, dir, _ string) {
				installModulePlugin(t, dir)
				assertHooks(t, env)
			},
		},
		{"unreadable state file", "", func(t *testing.T, env Env, _, statePath string) {
			makeDir(t, statePath) // a directory: the read fails, also for root
			assertUnreadable(t, detect(t, checkFunctionHookModules, env),
				checkFunctionHookModules, statePath, syscall.EISDIR)
		}},
		{
			"unparsable state file", `{"cachedGrowthBookFeatures":`,
			func(t *testing.T, env Env, _, statePath string) {
				assertHooks(t, env, unparsableRow(statePath, "unexpected end of JSON input",
					"whether Claude Code loads function-hook plugin modules in this account is unknown"))
			},
		},
		{"unreadable plugin record", hookModulesOff, func(t *testing.T, env Env, dir, _ string) {
			record := filepath.Join(dir, "plugins", "installed_plugins.json")
			makeDir(t, record)
			assertUnreadable(t, detect(t, checkFunctionHookModules, env),
				checkFunctionHookModules, record, syscall.EISDIR)
		}},
		{
			"directory marketplace reads its folder, not the snapshot", hookModulesOff,
			func(t *testing.T, env Env, dir, statePath string) {
				installDirectoryPlugin(t, dir, true, listedManifest)
				assertHooks(t, env, hookOffRow(statePath, installedThinking))
			},
		},
		{
			"directory folder without modules names no plugin", hookModulesOff,
			func(t *testing.T, env Env, dir, statePath string) {
				_, snapshot := installDirectoryPlugin(t, dir, false, listedManifest)
				writeFile(t, filepath.Join(snapshot, "hooks", "hooks.json"), `{"modules":["./old.ts"]}`)
				assertHooks(t, env, hookOffRow(statePath, ""))
			},
		},
		{
			"github marketplace reads the install path", hookModulesOff,
			func(t *testing.T, env Env, dir, statePath string) {
				installModulePlugin(t, dir)
				writeFile(t, filepath.Join(dir, "plugins", "known_marketplaces.json"),
					`{"professor":{"source":{"source":"github","repo":"owner/professor"}}}`)
				assertHooks(t, env, hookOffRow(statePath, installedThinking))
			},
		},
		{
			"directory marketplace without a manifest", hookModulesOff,
			func(t *testing.T, env Env, dir, statePath string) {
				root, _ := installDirectoryPlugin(t, dir, true, "")
				manifest := filepath.Join(root, ".claude-plugin", "marketplace.json")
				assertHooks(t, env,
					warn(checkFunctionHookModules, manifest, manifest+" does not exist — "+loadsUnknown,
						"rerun pfm install so the marketplace folder "+root+" is rebuilt"),
					hookOffRow(statePath, ""))
			},
		},
		{
			"directory marketplace not listing the plugin", hookModulesOff,
			func(t *testing.T, env Env, dir, statePath string) {
				root, _ := installDirectoryPlugin(t, dir, true,
					`{"plugins":[{"name":"other","source":"./plugins/other"}]}`)
				manifest := filepath.Join(root, ".claude-plugin", "marketplace.json")
				assertHooks(t, env,
					warn(checkFunctionHookModules, manifest,
						manifest+" lists no folder source for plugin thinking-harder — "+loadsUnknown,
						"rerun pfm install so the marketplace lists thinking-harder"),
					hookOffRow(statePath, ""))
			},
		},
		{
			"unparsable known marketplaces", hookModulesOff,
			func(t *testing.T, env Env, dir, _ string) {
				installModulePlugin(t, dir)
				known := filepath.Join(dir, "plugins", "known_marketplaces.json")
				writeFile(t, known, `{nope`)
				assertHooks(t, env, unparsableRow(known,
					"invalid character 'n' looking for beginning of object key string",
					"which marketplaces run their plugins from a folder is unknown"))
			},
		},
		// One plugin whose hooks.json cannot be parsed costs that plugin alone.
		{
			"unparsable plugin hooks keeps its siblings", hookModulesOff,
			func(t *testing.T, env Env, dir, statePath string) {
				good := filepath.Join(dir, "plugins", "cache", "thinking-harder")
				bad := filepath.Join(dir, "plugins", "cache", "broken")
				writeFile(t, filepath.Join(good, "hooks", "hooks.json"), `{"modules":["./plugin.ts"]}`)
				badHooks := filepath.Join(bad, "hooks", "hooks.json")
				writeFile(t, badHooks, `{"modules":`)
				installRecord(t, dir, "thinking-harder@professor", good, "broken@professor", bad)
				assertHooks(t, env,
					unparsableRow(badHooks, "unexpected end of JSON input",
						"whether plugin broken@professor carries hook modules is unknown"),
					hookOffRow(statePath, installedThinking))
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			env := fixtureEnv(t)
			dir := env.Accounts[0].ConfigDir
			statePath := filepath.Join(dir, ".claude.json")
			if test.state != "" {
				writeFile(t, statePath, test.state)
			}
			test.check(t, env, dir, statePath)
		})
	}
}

func assertHooks(t *testing.T, env Env, want ...Row) {
	t.Helper()
	assertRows(t, detect(t, checkFunctionHookModules, env), want...)
}
