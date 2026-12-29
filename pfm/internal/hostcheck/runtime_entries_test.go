package hostcheck

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// stopHookSettings writes the store settings whose one Stop hook runs command.
func stopHookSettings(t *testing.T, env Env, command string) {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"hooks": map[string]any{"Stop": []any{
		map[string]any{"hooks": []any{map[string]any{"type": "command", "command": command}}},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(env.Store, "settings.json"), string(raw))
}

func TestUnclassifiedPreservesEvidencedRuntimeEntries(t *testing.T) {
	const logging = "#!/bin/sh\nLOG=\"$HOME/.claude/custom-hook.log\"\necho hello >> \"$LOG\"\n"
	for _, test := range []struct {
		name, body, suffix string
		linked             bool
	}{
		{"regular", logging, "", false},
		{"symlinked scripts dir", logging, "", true},
		{"command writes a new output", logging, `; printf hello >> "$HOME/.claude/new.log"`, false},
		{
			"zsh script", "#!/bin/zsh\nfiles=(/tmp/*.txt(N))\nprintf '%s' $files\n",
			`; printf hello >> "$HOME/.claude/custom-hook.log"`, false,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			env := fixtureEnv(t)
			for _, name := range strings.Fields("debug daemon.lock daemon.status.json tmp chrome dev-mods " +
				"keybindings.json engine-sync.json fixture-plugin custom-hook.log future-entry") {
				writeFile(t, filepath.Join(env.Store, name), "data")
			}
			scripts := filepath.Join(env.Store, "scripts")
			target := scripts
			if test.linked {
				target = filepath.Join(env.Home, "operator-hooks")
			}
			writeFile(t, filepath.Join(target, "hook.sh"), test.body)
			if test.linked {
				if err := os.Symlink(target, scripts); err != nil {
					t.Fatal(err)
				}
			}
			stopHookSettings(t, env, filepath.Join(scripts, "hook.sh")+test.suffix)
			installRecord(t, env.Store, "fixture-plugin@market", "")
			assertRows(t, detect(t, "unclassified", env),
				warn("unclassified", filepath.Join(env.Store, "future-entry"), unclassifiedProblem, unclassifiedFix))
		})
	}
}

func TestRuntimeEvidenceRejectsMalformedOrUnresolvedProvenance(t *testing.T) {
	for _, tc := range []struct{ name, registry, script string }{
		{
			"malformed registry", `{"plugins":{"fixture-plugin@market":null}}`,
			"#!/bin/sh\nLOG=\"$UNSET/.claude/custom.log\"\n",
		},
		{"missing registry object", `{}`, "#!/bin/sh\nLOG=\"$(printf /tmp)/custom.log\"\n"},
		{"script parse failure", `{"plugins":{}}`, "#!/bin/sh\necho \"\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := fixtureEnv(t)
			script := filepath.Join(env.Home, "hook.sh")
			writeFile(t, script, tc.script)
			stopHookSettings(t, env, script)
			writeFile(t, filepath.Join(env.Store, "plugins", "installed_plugins.json"), tc.registry)
			writeFile(t, filepath.Join(env.Store, "fixture-plugin"), "data")
			writeFile(t, filepath.Join(env.Store, "custom.log"), "data")
			rows := detect(t, "unclassified", env)
			reported := map[string]bool{}
			unread := false
			for _, row := range rows {
				reported[filepath.Base(row.Path)] = true
				unread = unread || strings.Contains(row.Problem, "UNREADABLE")
			}
			if !reported["fixture-plugin"] || !reported["custom.log"] || !unread {
				t.Fatalf("malformed evidence must remain visible: %+v", rows)
			}
		})
	}
}
