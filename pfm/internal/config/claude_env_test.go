package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/paths"
)

// TestClaudeEnvKey pins claude.env: a machine-wide map of upper-snake
// variable names to string values, empty when unset, refused at account scope,
// and written back only when the file set it (a v0.79.0 pfm refuses the key).
func TestClaudeEnvKey(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(t.TempDir(), FileName)
	for _, tc := range []struct {
		name, content string
		want          map[string]string
		source        Source
		err           string
	}{
		{
			name:    "absent key is unset",
			content: `{"version":2}`,
			want:    nil, source: SourceDefault,
		},
		{
			name:    "null is absent",
			content: `{"version":2,"claude":{"env":null}}`,
			want:    nil, source: SourceDefault,
		},
		{
			name:    "upper-snake names with string values",
			content: `{"version":2,"claude":{"env":{"HANDOFF_COMPACTION_CEILING_NATIVE":"1","THINKING_HARDER_MODEL":"opus","X9":""}}}`,
			want: map[string]string{
				"HANDOFF_COMPACTION_CEILING_NATIVE": "1", "THINKING_HARDER_MODEL": "opus", "X9": "",
			}, source: SourceFile,
		},
		{
			name:    "an empty object",
			content: `{"version":2,"claude":{"env":{}}}`,
			want:    map[string]string{}, source: SourceFile,
		},
		{
			name:    "a lower-case name",
			content: `{"version":2,"claude":{"env":{"thinking_harder_model":"opus"}}}`,
			err:     `claude.env name "thinking_harder_model" must be upper snake: A-Z, 0-9 and _, starting with a letter`,
		},
		{
			name:    "a name starting with a digit",
			content: `{"version":2,"claude":{"env":{"9LIVES":"1"}}}`,
			err:     `claude.env name "9LIVES" must be upper snake: A-Z, 0-9 and _, starting with a letter`,
		},
		{
			name:    "a name with a dash",
			content: `{"version":2,"claude":{"env":{"SUB-AGENT":"1"}}}`,
			err:     `claude.env name "SUB-AGENT" must be upper snake: A-Z, 0-9 and _, starting with a letter`,
		},
		{
			name:    "a null value",
			content: `{"version":2,"claude":{"env":{"THINKING_HARDER_MODEL":null}}}`,
			err:     `claude.env.THINKING_HARDER_MODEL must be a string, got null`,
		},
		{
			name:    "a number value",
			content: `{"version":2,"claude":{"env":{"THINKING_HARDER_TURNS_TO_READ":4}}}`,
			err:     `claude.env.THINKING_HARDER_TURNS_TO_READ must be a string, got 4`,
		},
		{
			name:    "a boolean value",
			content: `{"version":2,"claude":{"env":{"THINKING_HARDER_SAVE_ROUNDS":true}}}`,
			err:     `claude.env.THINKING_HARDER_SAVE_ROUNDS must be a string, got true`,
		},
		{
			name:    "a variable the launch sets from claude.cache1h",
			content: `{"version":2,"claude":{"env":{"CACHE_LIVE_CONTROL_MAIN_TTL":"1h"}}}`,
			err:     `claude.env.CACHE_LIVE_CONTROL_MAIN_TTL is set on every launch from claude.cache1h: set that key instead`,
		},
		{
			name:    "a variable the launch discards as inherited state",
			content: `{"version":2,"claude":{"env":{"CACHE_LIVE_CONTROL_AGENTS_TTL":"1h"}}}`,
			err:     `claude.env.CACHE_LIVE_CONTROL_AGENTS_TTL is discarded on every launch as inherited state: set CACHE_LIVE_CONTROL_SUBAGENT_TTL instead`,
		},
		{
			name:    "a home pfm resolves from its own environment",
			content: `{"version":2,"claude":{"env":{"CALLMETER_HOME":"/x"}}}`,
			err:     `claude.env.CALLMETER_HOME is read by pfm itself, which builds callmeter's binary under it: export it where pfm runs instead`,
		},
		{
			name:    "engine-sync's home",
			content: `{"version":2,"claude":{"env":{"ENGINE_SYNC_HOME":"/x"}}}`,
			err:     `claude.env.ENGINE_SYNC_HOME is read by pfm itself, which runs engine-sync from it: export it where pfm runs instead`,
		},
		{
			name:    "not an object",
			content: `{"version":2,"claude":{"env":["A=1"]}}`,
			err:     `claude.env must be an object of variable names to string values, got ["A=1"]`,
		},
		{
			name: "an account may not set it",
			content: `{"version":2,"accounts":[{"id":1,"configDir":"` + filepath.Join(home, ".cc", "1") +
				`","claude":{"env":{"THINKING_HARDER_MODEL":"opus"}}}]}`,
			err: `accounts[0].env is machine-wide: set claude.env`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			must(t, os.WriteFile(path, []byte(tc.content), 0o600))
			loaded, err := Load(path, home, nil)
			if tc.err != "" {
				wantEqual(t, "error", errText(err), "config "+path+": "+tc.err)
				return
			}
			must(t, err)
			wantEqual(t, "env", loaded.Claude.Env, tc.want)
			wantEqual(t, "source", loaded.Source(KeyClaudeEnv), tc.source)
			got, found := writtenClaude(t, loaded)["env"]
			if tc.source == SourceDefault {
				if found {
					t.Fatalf("Marshal wrote the unset env map: %#v", got)
				}
				return
			}
			want := map[string]any{}
			for key, value := range tc.want {
				want[key] = value
			}
			wantEqual(t, "Marshal env", got, any(want))
		})
	}
}

// TestEffectiveClaudeEnvHandsCallmeterTheCostLedger pins the ledger handoff:
// only while callmeter is a claude.plugins entry, and never over a value
// claude.env names itself.
func TestEffectiveClaudeEnvHandsCallmeterTheCostLedger(t *testing.T) {
	env := &paths.MapEnv{Values: map[string]string{paths.EnvCostLedgerDir: "/ledger/dir"}}
	callmeter := []ClaudePlugin{{ID: "callmeter"}}
	other := []ClaudePlugin{{ID: "thinking-harder"}}
	for _, tc := range []struct {
		name    string
		plugins []ClaudePlugin
		env     map[string]string
		home    string
		want    map[string]string
	}{
		{"callmeter listed", callmeter, nil, "/h", map[string]string{CallmeterCostLedgerDirEnv: "/ledger/dir"}},
		{
			"callmeter by marketplace id",
			[]ClaudePlugin{{ID: "callmeter@professor"}},
			nil, "/h",
			map[string]string{CallmeterCostLedgerDirEnv: "/ledger/dir"},
		},
		{"callmeter absent", other, map[string]string{"X": "1"}, "/h", map[string]string{"X": "1"}},
		{
			"claude.env names it", callmeter,
			map[string]string{CallmeterCostLedgerDirEnv: "/mine"},
			"/h",
			map[string]string{CallmeterCostLedgerDirEnv: "/mine"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			machine := Config{Claude: Claude{Plugins: tc.plugins, Env: tc.env}}
			wantEqual(t, "env", machine.EffectiveClaudeEnv(env, tc.home), tc.want)
		})
	}
}
