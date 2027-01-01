package installer

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/paths"
)

// Every trace a renamed plugin's user carries is named with its repair.
func TestPluginRenameGaps(t *testing.T) {
	retired := map[string][]string{"handoff-compaction": {"forward-compaction@professor"}}
	for _, testCase := range []struct {
		name, config, settings, local string
		stateDir, oldCheckout         bool
		want                          []ClaudePluginGap
		wantErr                       bool
		ignored                       []string
		kept                          []KeptRetiredPlugin
	}{
		{
			name: "every trace", stateDir: true, oldCheckout: true,
			config:   `{"claude":{"plugins":["forward-compaction"],"env":{"FORWARD_COMPACTION_DEBUG":"1"}}}`,
			settings: `{"env":{"FORWARD_COMPACTION_LIMIT":"9","OTHER":"x"}}`,
			want: []ClaudePluginGap{
				{
					Problem: "forward-compaction was renamed handoff-compaction but its old checkout {home}/clone/plugins/forward-compaction is still in the clone",
					Fix:     "run pfm update: it moves the checkout out of the clone when it holds no change, unpushed commit or stash, and otherwise says why it stays",
				},
				{
					Problem: "forward-compaction was renamed handoff-compaction but its state folder {home}/.local/state/forward-compaction remains",
					Fix:     "run pfm install --yes: it merges it into {home}/.local/state/handoff-compaction",
				},
				{
					Problem: "{home}/pfm.config.json still names renamed plugins: claude.plugins: forward-compaction → handoff-compaction; claude.env: FORWARD_COMPACTION_DEBUG → HANDOFF_COMPACTION_DEBUG",
					Fix:     "run pfm install --yes: it renames them, keeping a backup",
				},
				{
					Problem: "{home}/.claude/settings.json sets FORWARD_COMPACTION_LIMIT in env, a renamed plugin's old variable",
					Fix:     "rename it HANDOFF_COMPACTION_LIMIT there by hand; the plugin honours the old name until then",
				},
			},
		},
		{
			name:     "local settings",
			settings: `{}`,
			local:    `{"env":{"FORWARD_COMPACTION_LIMIT":"9"}}`,
			want: []ClaudePluginGap{{
				Problem: "{home}/.claude/settings.local.json sets FORWARD_COMPACTION_LIMIT in env, a renamed plugin's old variable",
				Fix:     "rename it HANDOFF_COMPACTION_LIMIT there by hand; the plugin honours the old name until then",
			}},
		},
		{
			name:     "migrated",
			config:   `{"claude":{"plugins":["handoff-compaction"],"env":{"HANDOFF_COMPACTION_DEBUG":"1"}}}`,
			settings: `{"env":{"HANDOFF_COMPACTION_LIMIT":"9"}}`,
		},
		{
			name: "an ignored plugin's traces are not named", stateDir: true, oldCheckout: true,
			ignored:  []string{"handoff-compaction"},
			config:   `{"claude":{"plugins":["forward-compaction"],"env":{"FORWARD_COMPACTION_DEBUG":"1"}}}`,
			settings: `{"env":{"FORWARD_COMPACTION_LIMIT":"9"}}`,
		},
		{
			name: "a kept plugin's state folder and old variables are not named", stateDir: true,
			config:   `{"claude":{"plugins":["handoff-compaction"],"env":{"FORWARD_COMPACTION_DEBUG":"1"}}}`,
			settings: `{"env":{"FORWARD_COMPACTION_LIMIT":"9"}}`,
			kept:     []KeptRetiredPlugin{{ID: "forward-compaction@professor", Successor: "handoff-compaction"}},
		},
		{name: "settings unreadable", settings: `{"env":`, wantErr: true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			home := t.TempDir()
			store := filepath.Join(home, ".claude")
			configPath := filepath.Join(home, "pfm.config.json")
			writeFixture(t, filepath.Join(store, "settings.json"), testCase.settings)
			if testCase.local != "" {
				writeFixture(t, filepath.Join(store, "settings.local.json"), testCase.local)
			}
			if testCase.config != "" {
				writeFixture(t, configPath, testCase.config)
			}
			if testCase.oldCheckout {
				writeFixture(
					t,
					filepath.Join(home, "clone", "plugins", "forward-compaction", ".git"),
					"gitdir: ../../.git/modules/forward-compaction",
				)
			}
			if testCase.stateDir {
				writeFixture(t, filepath.Join(home, ".local", "state", "forward-compaction", "notes.json"), "{}")
			}
			got, err := PluginRenameGaps(
				&paths.MapEnv{},
				home,
				filepath.Join(home, "clone"),
				configPath,
				[]string{store},
				retired,
				testCase.kept,
				testCase.ignored...)
			if (err != nil) != testCase.wantErr {
				t.Fatalf("err = %v, want error %v", err, testCase.wantErr)
			}
			fill := strings.NewReplacer("{home}", home)
			var want []ClaudePluginGap
			for _, gap := range testCase.want {
				want = append(want, ClaudePluginGap{Problem: fill.Replace(gap.Problem), Fix: fill.Replace(gap.Fix)})
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("gaps\n got %#v\nwant %#v", got, want)
			}
		})
	}
}
