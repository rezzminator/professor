package statusline

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/usagehook"
)

func TestEngineFromEnvironmentRefusesMissingEngine(t *testing.T) {
	_, err := EngineFromEnvironment(func(string) string { return "" })
	if !errors.Is(err, ErrNoEngineInEnvironment) {
		t.Fatalf("EngineFromEnvironment(empty) error = %v, want ErrNoEngineInEnvironment", err)
	}
}

func TestEngineFromEnvironmentUsesDescriptorVariables(t *testing.T) {
	for _, testCase := range []struct {
		name string
		key  string
		want pfmengine.ID
	}{
		{name: "session", key: "CODEX_THREAD_ID", want: pfmengine.Codex},
		{name: "home", key: "CLAUDE_CONFIG_DIR", want: pfmengine.Claude},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			got, err := EngineFromEnvironment(func(key string) string {
				if key == testCase.key {
					return "set"
				}
				return ""
			})
			if err != nil || got != testCase.want {
				t.Fatalf("EngineFromEnvironment(%s) = (%q, %v), want (%q, nil)", testCase.key, got, err, testCase.want)
			}
		})
	}
}

func TestDefaultRuntimeUsesTheCodexSeatsOwnHome(t *testing.T) {
	home := t.TempDir()
	codexHome := filepath.Join(home, ".codex-2")
	t.Setenv("PFM_HOME", home)
	t.Setenv("CODEX_HOME", codexHome)
	t.Setenv("CODEX_THREAD_ID", "thread-2")
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, "claude-must-not-win"))
	runtime, err := DefaultRuntime(pfmengine.Codex)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.Engine != pfmengine.Codex || runtime.ConfigDir != codexHome {
		t.Fatalf(
			"DefaultRuntime() engine=%q account home=%q, want codex/%q",
			runtime.Engine,
			runtime.ConfigDir,
			codexHome,
		)
	}
}

func TestUnknownConfigDirHasNoAccountBadge(t *testing.T) {
	runtime := Runtime{
		Home:        t.TempDir(),
		ConfigDir:   filepath.Join(t.TempDir(), "unmatched"),
		AccountDirs: map[string]int{filepath.Join(t.TempDir(), "account-one"): 1},
	}
	badge, account := accountBadge(runtime)
	if badge != "" || account != 0 {
		t.Fatalf("unknown account badge=%q account=%d, want empty/0", badge, account)
	}
}

func TestMissingConfiguredAccountHasNoFallbackBadge(t *testing.T) {
	badge, account := accountBadgeForID(Runtime{
		AccountEmojis: map[int]string{1: "🥇"},
	}, 2)
	if badge != "" || account != 0 {
		t.Fatalf("missing configured account badge=%q account=%d, want empty/0", badge, account)
	}
}

func TestClaudeAccountFourDoesNotRenderCodexUsage(t *testing.T) {
	root := t.TempDir()
	configDir := filepath.Join(root, ".cc", "4")
	got, err := Render(context.Background(), []byte(`{}`), Runtime{
		Now:           time.Now,
		Home:          root,
		ConfigDir:     configDir,
		CacheDir:      filepath.Join(root, "cache"),
		RateLimitDir:  filepath.Join(root, "rates"),
		SIDDir:        filepath.Join(root, "sid"),
		TmuxDir:       filepath.Join(root, "tmux"),
		ProcRoot:      filepath.Join(root, "proc"),
		Columns:       120,
		UID:           1000,
		AccountDirs:   map[string]int{configDir: 4},
		AccountEmojis: map[int]string{4: "🍀"},
		Env:           map[string]string{},
		Command:       quietRunner{},
	})
	if err != nil {
		t.Fatal(err)
	}
	plain := regexp.MustCompile(`\x1b\[[0-9;]*m`).ReplaceAllString(got, "")
	if plain != `🍀 ● Claude·effort unknown │ ~ │ · ·
🟢 ▱▱▱▱▱▱▱▱ ················ ?%      ?/? ctx unknown │ ⏳ 0s │ Σ $? · ? in · ? out · ? tools
▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱ codex-7d: no data
` {
		t.Fatalf("Claude account 4 rendered Codex usage: %q", plain)
	}
}

func TestStatuslineRendersFableRateAndSymbol(t *testing.T) {
	got, err := Render(context.Background(), []byte(`{
  "model":{"display_name":"Fable"},
  "rate_limits":{"limits":[{"kind":"weekly_scoped","percent":22.6,"resets_at":"2030-01-07T08:00:00Z","scope":{"model":{"display_name":" fAbLe "}},"is_active":true}]}
}`), Runtime{
		Home: t.TempDir(), Columns: 120, UID: 1000, Command: quietRunner{},
		Now: func() time.Time { return time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatal(err)
	}
	plain := regexp.MustCompile(`\x1b\[[0-9;]*m`).ReplaceAllString(got, "")
	if plain != `✦ Fable·effort unknown │ ~ │ · ·
🟢 ▱▱▱▱▱▱▱▱ ················ ?%      ?/? ctx unknown │ ⏳ 0s │ Σ $? · ? in · ? out · ? tools
▱▱▱▱▱▱▱▱ 5h-used:— │ ▰▱▱▱▱ 7d-fable-used:23% ↻6d8h │ ▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱ 7d-used:—
▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱ codex-7d: no data
` {
		t.Fatalf("fable statusline=%q", plain)
	}
}

func TestStatuslineQuotaSnapshotCarriesAccountConfigIdentity(t *testing.T) {
	root := t.TempDir()
	configDir := filepath.Join(root, ".cc", "2")
	rateDir := filepath.Join(root, "rates")
	now := time.Now().Truncate(time.Second)
	runtime := Runtime{
		Now: func() time.Time { return now }, Home: root, ConfigDir: configDir,
		CacheDir: filepath.Join(root, "cache"), RateLimitDir: rateDir,
		SIDDir: filepath.Join(root, "sid"), TmuxDir: filepath.Join(root, "tmux"),
		ProcRoot: filepath.Join(root, "proc"), Columns: 120, UID: 1000,
		AccountDirs: map[string]int{configDir: 2}, Env: map[string]string{}, Command: quietRunner{},
	}
	if _, account := accountBadge(runtime); account != 2 {
		t.Fatalf("accountBadge(config 2)=%d, want 2", account)
	}
	input := []byte(fmt.Sprintf(`{
  "model":{"display_name":"Opus 4"},
  "session_id":"account-two-session",
  "rate_limits":{
    "five_hour":{"used_percentage":31,"resets_at":%d},
    "seven_day":{"used_percentage":47,"resets_at":%d}
  }
}`, now.Add(4*time.Hour).Unix(), now.Add(6*24*time.Hour).Unix()))
	_, err := Render(context.Background(), input, runtime)
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(filepath.Join(rateDir, "acct-2.account-two-session.json"))
	if err != nil {
		entries, _ := os.ReadDir(rateDir)
		t.Fatalf("read account 2 quota snapshot: %v; entries=%v", err, entries)
	}
	var snapshot struct {
		Account   int    `json:"acct"`
		ConfigDir string `json:"config_dir"`
		TS        int64  `json:"ts"`
	}
	if err := json.Unmarshal(body, &snapshot); err != nil {
		t.Fatal(err)
	}
	if snapshot.Account != 2 || snapshot.ConfigDir != configDir || snapshot.TS != now.Unix() {
		t.Fatalf("quota snapshot identity=%#v, want account 2 config %q at %d", snapshot, configDir, now.Unix())
	}
}

func TestStatuslineDropsUnknownTopLevelWindows(t *testing.T) {
	got, err := Render(context.Background(), []byte(`{
  "rate_limits":{
    "seven_day_nimbus_quill":{"used_percentage":17,"resets_at":1800086400},
    "plan_type":"fixture"
  }
}`), Runtime{
		Home: t.TempDir(), Columns: 120, UID: 1000, Command: quietRunner{},
	})
	if err != nil {
		t.Fatal(err)
	}
	plain := regexp.MustCompile(`\x1b\[[0-9;]*m`).ReplaceAllString(got, "")
	if plain != `● Claude·effort unknown │ ~ │ · ·
🟢 ▱▱▱▱▱▱▱▱ ················ ?%      ?/? ctx unknown │ ⏳ 0s │ Σ $? · ? in · ? out · ? tools
▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱ codex-7d: no data
` {
		t.Fatalf("unknown top-level key rendered as a window: %q", plain)
	}
}

type quietRunner struct{}

func (quietRunner) Output(
	context.Context,
	string,
	...string,
) ([]byte, error) {
	return nil, nil
}

func TestStatuslineCapturedInputGoldens(t *testing.T) {
	for _, sample := range []struct {
		name    string
		fixture string
		account int
		engine  string
		env     map[string]string
	}{
		{name: "primary", fixture: "primary", account: 1, engine: "claude", env: map[string]string{"PFM_TEST_PROBE_SOCKETS": "1"}},
		{name: "codex", fixture: "gpt", account: 4, engine: "codex", env: map[string]string{
			"PFM_TEST_PROBE_SOCKETS": "1",
			"ANTHROPIC_MODEL":        "gpt-5.6-sol[1m]",
		}},
	} {
		t.Run(sample.name, func(t *testing.T) {
			root := t.TempDir()
			now := time.Unix(1_786_838_400, 0)
			cacheDir := filepath.Join(root, "cache")
			tmuxDir := filepath.Join(root, "tmux")
			procRoot := filepath.Join(root, "proc")
			for _, directory := range []string{cacheDir, tmuxDir, filepath.Join(procRoot, "net")} {
				if err := os.MkdirAll(directory, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			for _, socket := range []string{"probe-cc-one", "probe-cc-two", "probe-cx-one"} {
				if err := os.WriteFile(filepath.Join(tmuxDir, socket), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if sample.account == 4 {
				writeGoldenCache(
					t,
					filepath.Join(cacheDir, "cc-gpt-usage-1000.json"),
					`{"primary":{"usedPercent":31.6,"windowDurationMins":300,"resetsAt":1786845600},"secondary":{"usedPercent":70.5,"windowDurationMins":10080,"resetsAt":1787443200},"planType":"plus"}`,
					now,
				)
			}
			raw, err := os.ReadFile(filepath.Join("testdata", "render-"+sample.fixture+".json"))
			if err != nil {
				t.Fatal(err)
			}
			// A captured input cannot ship the transcript path it was captured
			// with — that is a machine home path, which never enters a tracked
			// file. The jail supplies one instead, so the golden exercises the
			// cache window on the path that renders a WINDOW; the broken states
			// are pinned separately by the regression test below.
			raw = []byte(strings.ReplaceAll(
				string(raw),
				"__TRANSCRIPT__",
				writeGoldenTranscript(t, root, now.Add(-12*time.Minute), sample.engine),
			))
			if sample.engine == "claude" {
				cacheLaunch(t, root, "11111111-1111-4111-8111-111111111111", true)
			}
			engineID, parseErr := pfmengine.Parse(sample.engine)
			if parseErr != nil {
				t.Fatal(parseErr)
			}
			got, err := Render(context.Background(), raw, Runtime{
				Now:          func() time.Time { return now },
				Home:         root,
				ConfigDir:    filepath.Join(root, ".cc", strconv.Itoa(sample.account)),
				CacheDir:     cacheDir,
				RateLimitDir: filepath.Join(root, "rates"),
				SIDDir:       filepath.Join(root, "sid"),
				TmuxDir:      tmuxDir,
				ProcRoot:     procRoot,
				Columns:      120,
				UID:          1000,
				Engine:       engineID,
				Env:          sample.env,
				Command:      quietRunner{},
				Prices:       testPrices(t),
			})
			if err != nil {
				t.Fatal(err)
			}
			want, err := os.ReadFile(filepath.Join("testdata", "render-"+sample.fixture+".golden"))
			if err != nil {
				t.Fatalf("golden is missing; captured output is:\n%s", strconv.Quote(got))
			}
			if quoted := strconv.Quote(got) + "\n"; quoted != string(want) {
				t.Fatalf("statusline visual drift:\n got %s\nwant %s", quoted, want)
			}
		})
	}
}

// writeGoldenTranscript lays down a one-turn transcript inside the jail and
// returns its path, so a golden can anchor the cache window at a fixed offset.
func writeGoldenTranscript(t *testing.T, root string, turn time.Time, engine string) string {
	t.Helper()
	path := filepath.Join(root, "transcript.jsonl")
	body := `{"type":"assistant","timestamp":"` + turn.UTC().Format(time.RFC3339Nano) + `"}` + "\n"
	if engine == "codex" {
		body += `{"payload":{"type":"token_count","info":{"last_token_usage":{"total_tokens":136000},"model_context_window":272000}}}` + "\n"
	} else {
		body = `{"type":"assistant","timestamp":"` + turn.UTC().
			Format(time.RFC3339Nano) +
			`","message":{"model":"claude-opus-4-1","usage":{"input_tokens":1000,"cache_read_input_tokens":419000}}}` + "\n"
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func writeGoldenCache(t *testing.T, path, body string, now time.Time) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	stamp := now.Add(-5 * time.Minute)
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
}

func TestRenderCarriesNativeIdentityMetricsAndSky(t *testing.T) {
	root := t.TempDir()
	tmuxDir := filepath.Join(root, "tmux")
	if err := os.MkdirAll(tmuxDir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"probe-cc-one", "probe-cc-two", "probe-cx-one"} {
		if err := os.WriteFile(filepath.Join(tmuxDir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	input := []byte(`{
  "model":{"display_name":"Opus 4"},
  "workspace":{"current_dir":"/work/sample"},
  "context_window":{
    "used_percentage":42.9,
    "total_input_tokens":12345,
    "total_output_tokens":678,
    "current_usage":{"cache_read_input_tokens":8000,"cache_creation_input_tokens":2000,"input_tokens":345}
  },
  "cost":{"total_cost_usd":3.42,"total_duration_ms":332000},
  "effort":{"level":"high"},
  "thinking":{"enabled":true},
  "session_name":"BUILDER:1",
  "session_id":"11111111-1111-4111-8111-111111111111"
}`)
	runtime := Runtime{
		Now:          func() time.Time { return time.Unix(1_786_838_400, 0) },
		Home:         root,
		ConfigDir:    filepath.Join(root, ".cc", "1"),
		CacheDir:     filepath.Join(root, "cache"),
		RateLimitDir: filepath.Join(root, "rates"),
		SIDDir:       filepath.Join(root, "sid"),
		TmuxDir:      tmuxDir,
		ProcRoot:     filepath.Join(root, "proc"),
		Columns:      120,
		UID:          1000,
		Env:          map[string]string{"PFM_TEST_PROBE_SOCKETS": "1"},
		Command:      quietRunner{},
	}
	got, err := Render(context.Background(), input, runtime)
	if err != nil {
		t.Fatal(err)
	}
	plain := regexp.MustCompile(`\x1b\[[0-9;]*m`).ReplaceAllString(got, "")
	if want := "🥇 ◆ Opus 4·▰▰▰ high │ sample │ 🔖 BUILDER:1 │ ·2 ·1\n🟢 ▰▰▰▱▱▱▱▱ ··············· 43%  10.3K/? ctx unknown │ ⏳ 5m32s │ Σ $3.42 · ? in · ? out · ? tools\n▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱ codex-7d: no data\n"; plain != want {
		t.Fatalf("render = %q, want %q", plain, want)
	}
}

func TestRenderUsesPostCompactFloorEstimateInsteadOfStaleSelfReport(t *testing.T) {
	// The harness reports an empty window right after a compaction; a model
	// switched there (/model after /compact) must not hand the gauge to it.
	for name, model := range map[string]string{
		"same model":              "claude-opus-4-1",
		"model switched after it": "claude-sonnet-4-5",
		"1M variant of the model": "claude-opus-4-1[1m]",
	} {
		t.Run(name, func(t *testing.T) {
			renderPostCompactEstimate(t, model)
		})
	}
	// Claude Code re-appends the last reply after the boundary, same
	// message.id, usage zeroed: the gauge keeps its estimate, never shows 0.
	t.Run("reply replayed after the boundary", func(t *testing.T) {
		renderPostCompactEstimate(t, "claude-opus-4-1",
			`{"type":"assistant","isSidechain":false,"message":{"id":"msg_reply","model":"claude-opus-4-1",`+
				`"usage":{"input_tokens":0,"cache_read_input_tokens":0,"cache_creation_input_tokens":0,"output_tokens":0}}}`)
	})
}

// renderPostCompactEstimate renders a transcript compacted after one reply,
// replayed lines appended after the boundary, and asserts the whole line.
func renderPostCompactEstimate(t *testing.T, model string, replayed ...string) {
	t.Helper()
	root := t.TempDir()
	transcriptPath := filepath.Join(root, "session.jsonl")
	transcriptLines := append([]string{
		`{"type":"assistant","isSidechain":false,"message":{"id":"msg_reply","model":"claude-opus-4-1",` +
			`"usage":{"input_tokens":1000,"cache_read_input_tokens":699000,"cache_creation_input_tokens":0,"output_tokens":1000}}}`,
		`{"type":"system","subtype":"compact_boundary","compactMetadata":{"postTokens":150000}}`,
	}, replayed...)
	transcriptBody := strings.Join(append(transcriptLines, ""), "\n")
	if err := os.WriteFile(transcriptPath, []byte(transcriptBody), 0o600); err != nil {
		t.Fatal(err)
	}

	xdgCache := filepath.Join(root, "xdg-cache")
	floorDir := filepath.Join(xdgCache, "pfm-statusline")
	if err := os.MkdirAll(floorDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(floorDir, "claude-work-sample.txt"), []byte("50000\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	encodedTranscriptPath, err := json.Marshal(transcriptPath)
	if err != nil {
		t.Fatal(err)
	}
	input := []byte(`{
  "model":{"id":"` + model + `","display_name":"Opus 4"},
  "cwd":"/work/sample",
  "context_window":{"context_window_size":1000000,"used_percentage":0,
    "current_usage":{"input_tokens":0,"cache_read_input_tokens":0,"cache_creation_input_tokens":0}},
  "transcript_path":` + string(encodedTranscriptPath) + `
}`)
	got, err := Render(context.Background(), input, Runtime{
		Home:     root,
		CacheDir: filepath.Join(root, "cache"),
		TmuxDir:  filepath.Join(root, "tmux"),
		ProcRoot: filepath.Join(root, "proc"),
		Columns:  120,
		UID:      1000,
		Env:      map[string]string{"XDG_CACHE_HOME": xdgCache},
		Command:  quietRunner{},
	})
	if err != nil {
		t.Fatal(err)
	}
	plain := regexp.MustCompile(`\x1b\[[0-9;]*m`).ReplaceAllString(got, "")
	if plain != `◆ Opus 4·effort unknown │ sample │ · ·
🟢 ▰▰▱▱▱▱▱▱ ·············· ~20% 200.0K/1.0M │ ⏳ 0s │ Σ $? · 700.0K in · 1.0K out · 0 tools
▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱ codex-7d: no data
` {
		t.Fatalf(
			"post-compact gauge is not the floor + postTokens estimate, want ~20%% 200.0K:\n%q",
			plain,
		)
	}
}

func TestRenderMarksCompactBoundaryEstimateWithoutPostTokens(t *testing.T) {
	root := t.TempDir()
	transcriptPath := filepath.Join(root, "session.jsonl")
	transcriptBody := strings.Join([]string{
		`{"type":"assistant","message":{"model":"claude-opus-4-1","usage":{"input_tokens":1000,"cache_read_input_tokens":699000}}}`,
		`{"type":"system","subtype":"compact_boundary","compactMetadata":{}}`,
		"",
	}, "\n")
	if err := os.WriteFile(transcriptPath, []byte(transcriptBody), 0o600); err != nil {
		t.Fatal(err)
	}
	encodedPath, err := json.Marshal(transcriptPath)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Render(context.Background(), []byte(`{
  "model":{"id":"claude-opus-4-1","display_name":"Opus 4"},
  "cwd":"/work/sample",
  "context_window":{"context_window_size":1000000,"used_percentage":77},
  "transcript_path":`+string(encodedPath)+`
}`), Runtime{
		Home: root, CacheDir: filepath.Join(root, "cache"), TmuxDir: filepath.Join(root, "tmux"),
		ProcRoot: filepath.Join(root, "proc"), Columns: 120, UID: 1000, Env: map[string]string{},
		Command: quietRunner{},
	})
	if err != nil {
		t.Fatal(err)
	}
	plain := regexp.MustCompile(`\x1b\[[0-9;]*m`).ReplaceAllString(got, "")
	if plain != `◆ Opus 4·effort unknown │ sample │ · ·
⚡ ▰▰▰▰▰▰▱▱ ·············· ~70% 700.0K/1.0M │ ⏳ 0s │ Σ $? · 700.0K in · 0 out · 0 tools
▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱ codex-7d: no data
` {
		t.Fatalf("compact boundary without postTokens did not mark the prior occupancy as estimated:\n%q", plain)
	}
}

func TestRenderUsesMeasuredTranscriptAndCachesFloorWithPromptCount(t *testing.T) {
	root := t.TempDir()
	transcriptPath := filepath.Join(root, "session.jsonl")
	transcriptBody := strings.Join([]string{
		`{"type":"user","message":{"content":"first"}}`,
		`{"type":"assistant","isSidechain":false,"message":{"model":"claude-opus-4-1","usage":{"input_tokens":1000,"cache_read_input_tokens":249000}}}`,
		`{"type":"user","message":{"content":"second"}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(transcriptPath, []byte(transcriptBody), 0o600); err != nil {
		t.Fatal(err)
	}
	encodedPath, err := json.Marshal(transcriptPath)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Render(context.Background(), []byte(`{
  "model":{"display_name":"Opus 4"},
  "cwd":"/work/sample",
  "context_window":{"context_window_size":1000000,"used_percentage":77,"current_usage":{"input_tokens":1000}},
  "transcript_path":`+string(encodedPath)+`
}`), Runtime{
		Home: root, CacheDir: filepath.Join(root, "cache"), TmuxDir: filepath.Join(root, "tmux"),
		ProcRoot: filepath.Join(root, "proc"), Columns: 120, UID: 1000, Env: map[string]string{},
		Command: quietRunner{}, Prices: testPrices(t),
	})
	if err != nil {
		t.Fatal(err)
	}
	plain := regexp.MustCompile(`\x1b\[[0-9;]*m`).ReplaceAllString(got, "")
	if !strings.Contains(plain, "25%") || strings.Contains(plain, "77%") ||
		!strings.Contains(plain, "25% 250.0K/1.0M │ ⏳ 0s │ Σ $0.39 · 250.0K in · 0 out · 0 tools") {
		t.Fatalf("measured transcript gauge or prompt count missing:\n%q", plain)
	}
	floor, err := os.ReadFile(filepath.Join(root, ".cache", "pfm-statusline", "claude-work-sample.txt"))
	if err != nil || string(floor) != "250000\n" {
		t.Fatalf("cached floor = %q, %v; want 250000", floor, err)
	}
}

func TestDefaultUnknownCacheWindowRendersInfinity(t *testing.T) {
	root := t.TempDir()
	cacheLaunch(t, root, "S", true)
	transcriptPath := filepath.Join(root, "session.jsonl")
	if err := os.WriteFile(
		transcriptPath,
		[]byte(`{"type":"assistant","message":{"usage":{"input_tokens":1000}}}`+"\n"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	// The record makes a new 1h chat's empty anchor explicit.
	segment := cacheWindowSegment(
		Runtime{Home: root, CacheDir: filepath.Join(root, "cache"), Env: map[string]string{}},
		time.Now(),
		transcriptPath,
		-1,
		nil,
		"S",
	)
	plain := regexp.MustCompile(`\x1b\[[0-9;]*m`).ReplaceAllString(segment, "")
	if plain != " │ 💾1h∞" {
		t.Fatalf("unknown default cache window = %q, want 1h∞", plain)
	}
}

func TestCodexSegmentDoesNotOverwriteTranscriptGauge(t *testing.T) {
	root := t.TempDir()
	transcriptPath := filepath.Join(root, "rollout.jsonl")
	transcriptBody := `{"payload":{"type":"token_count","info":{"last_token_usage":{"total_tokens":68000},"model_context_window":272000}}}` + "\n"
	if err := os.WriteFile(transcriptPath, []byte(transcriptBody), 0o600); err != nil {
		t.Fatal(err)
	}
	encodedPath, err := json.Marshal(transcriptPath)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Render(context.Background(), []byte(`{
  "context_window":{"context_window_size":1000000,"used_percentage":77,"current_usage":{"input_tokens":136000}},
  "transcript_path":`+string(encodedPath)+`
}`), Runtime{
		Home: root, CacheDir: filepath.Join(root, "cache"), TmuxDir: filepath.Join(root, "tmux"),
		ProcRoot: filepath.Join(root, "proc"), Columns: 120, UID: 1000, Engine: pfmengine.Codex,
		Env: map[string]string{"ANTHROPIC_MODEL": "gpt-5.6-sol"}, Command: quietRunner{},
	})
	if err != nil {
		t.Fatal(err)
	}
	plain := regexp.MustCompile(`\x1b\[[0-9;]*m`).ReplaceAllString(got, "")
	if plain != `● sol-5.6·effort unknown │ ~ │ · ·
🟢 ▰▰▱▱▱▱▱▱ ··············· 25%  68.0K/272.0K │ ⏳ 0s │ 💾–
ChatGPT quota missing
` {
		t.Fatalf("Codex overwrote transcript gauge:\n%q", plain)
	}
}

func TestCodexEngineOwnsCodexUsageIndependentOfAccountID(t *testing.T) {
	r := parityRuntime(t)
	r.Engine = pfmengine.Codex
	r.AccountDirs = map[string]int{r.ConfigDir: 2}
	got, err := Render(
		context.Background(),
		[]byte(
			`{"model":{"id":"gpt-6.1-sol"},"context_window":{"current_usage":{"input_tokens":165000}},"cost":{"total_cost_usd":99}}`,
		),
		r,
	)
	if err != nil {
		t.Fatal(err)
	}
	plain := stripANSICodes(got)
	if plain != `● sol-6.1·effort unknown │ ~ │ ·1 ·
🟢 ▰▰▰▱▱▱▱▱ ··············· 33% 165.0K/500.0K │ ⏳ 0s │ 💾–
ChatGPT quota missing
` {
		t.Fatalf("Codex render: %s", plain)
	}
}

func TestFleetSnapshotCountsOnlySocketsPresentInProcOnLinux(t *testing.T) {
	root := t.TempDir()
	tmuxDir := filepath.Join(root, "tmux")
	procNet := filepath.Join(root, "proc", "net")
	if err := os.MkdirAll(tmuxDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(procNet, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"probe-cc-live", "probe-cc-grave", "probe-cx-live", "probe-ox-live"} {
		if err := os.WriteFile(filepath.Join(tmuxDir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	proc := "Num RefCount Protocol Flags Type St Inode Path\n" +
		"0: 2 0 00010000 0001 01 1 " + filepath.Join(tmuxDir, "probe-cc-live") + "\n" +
		"1: 2 0 00010000 0001 01 2 " + filepath.Join(tmuxDir, "probe-cx-live") + "\n" +
		"2: 2 0 00010000 0001 01 3 " + filepath.Join(tmuxDir, "probe-ox-live") + "\n"
	if err := os.WriteFile(filepath.Join(procNet, "unix"), []byte(proc), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := Render(context.Background(), []byte(`{"model":{"display_name":"Claude"}}`), Runtime{
		Home: root, ConfigDir: filepath.Join(root, ".cc", "1"), CacheDir: filepath.Join(root, "cache"),
		TmuxDir: tmuxDir, ProcRoot: filepath.Join(root, "proc"), UID: 1000,
		Env: map[string]string{"PFM_TEST_PROBE_SOCKETS": "1"}, Command: quietRunner{},
	})
	if err != nil {
		t.Fatal(err)
	}
	plain := regexp.MustCompile(`\x1b\[[0-9;]*m`).ReplaceAllString(got, "")
	if plain != `🥇 ● Claude·effort unknown │ ~ │ ·1 ·1 ·1
🟢 ▱▱▱▱▱▱▱▱ ················ ?%      ?/? ctx unknown │ ⏳ 0s │ Σ $? · ? in · ? out · ? tools
▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱ codex-7d: no data
` {
		t.Fatalf("graveyard socket affected live fleet count: %q", plain)
	}
}

// TestCacheWindowSaysSoWhenTheTranscriptCannotBeRead pins the one thing this
// segment must never do: report "I could not measure the cache window" with the
// same pixels as "this statusline has no cache window". Both halves matter, so
// the readable case is asserted alongside the broken ones — a marker that is
// always on says nothing either.
func TestCacheWindowSaysSoWhenTheTranscriptCannotBeRead(t *testing.T) {
	root := t.TempDir()
	cacheLaunch(t, root, "S", false)
	now := time.Unix(1_786_838_400, 0)
	live := filepath.Join(root, "live.jsonl")
	turn := `{"type":"user","timestamp":"` +
		now.Add(-2*time.Minute).UTC().Format(time.RFC3339Nano) + `"}` + "\n"
	if err := os.WriteFile(live, []byte(turn), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, testcase := range []struct {
		name    string
		path    string
		model   string
		columns int
		want    string
	}{
		{
			name: "a gateway model's transcript that cannot be read", path: root, model: `{"id":"gpt-6-sol"}`,
			want: "● sol-6·effort unknown │ sample │ · ·\n🟢 ▰▱▱▱▱▱▱▱ ··············· 10%      ?/? ctx missing │ ⏳ 0s │ Σ $? · ? in · ? out · ? tools │ 💾!\n▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱ codex-7d: no data\n",
		},
		{name: "a readable transcript anchors the window", path: live, want: "◆ Opus 4·effort unknown │ sample │ · ·\n🟢 ▰▱▱▱▱▱▱▱ ··············· 10%      ?/? ctx unknown │ ⏳ 0s │ Σ $0.00 · 0 in · 0 out · 0 tools │ 💾5m✓3m00s\n▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱ codex-7d: no data\n"},
		{name: "a path with no file behind it", path: filepath.Join(root, "gone.jsonl"), want: "◆ Opus 4·effort unknown │ sample │ · ·\n🟢 ▰▱▱▱▱▱▱▱ ··············· 10%      ?/? ctx unknown │ ⏳ 0s │ Σ $? · ? in · ? out · ? tools │ 💾5m!\n▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱ codex-7d: no data\n"},
		{name: "no path at all", path: "", want: "◆ Opus 4·effort unknown │ sample │ · ·\n🟢 ▰▱▱▱▱▱▱▱ ··············· 10%      ?/? ctx unknown │ ⏳ 0s │ Σ $? · ? in · ? out · ? tools │ 💾5m!\n▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱ codex-7d: no data\n"},
		{name: "a path that is a directory", path: root, want: "◆ Opus 4·effort unknown │ sample │ · ·\n🟢 ▰▱▱▱▱▱▱▱ ··············· 10%      ?/? ctx unknown │ ⏳ 0s │ Σ $? · ? in · ? out · ? tools │ 💾5m!\n▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱ codex-7d: no data\n"},
		{name: "a narrow pane keeps the timer", path: live, columns: 97, want: "◆ Opus 4·effort unknown │ sample │ · ·\n🟢 ▰▱▱▱▱▱▱▱  10%      ?/? ctx unknown │ ⏳ 0s │ Σ $0.00 · 0 in · 0 out · 0 tools │ 💾5m✓3m00s\n▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱ codex-7d: no data\n"},
	} {
		t.Run(testcase.name, func(t *testing.T) {
			columns := testcase.columns
			if columns == 0 {
				columns = 120
			}
			cacheDir := filepath.Join(t.TempDir(), "cache")
			if err := os.MkdirAll(cacheDir, 0o700); err != nil {
				t.Fatal(err)
			}
			encoded, err := json.Marshal(testcase.path)
			if err != nil {
				t.Fatal(err)
			}
			model := testcase.model
			if model == "" {
				model = `{"display_name":"Opus 4"}`
			}
			input := []byte(`{"session_id":"S","model":` + model + `,` +
				`"workspace":{"current_dir":"/work/sample"},` +
				`"context_window":{"used_percentage":10},` +
				`"transcript_path":` + string(encoded) + `}`)
			got, err := Render(context.Background(), input, Runtime{
				Now:      func() time.Time { return now },
				Home:     root,
				CacheDir: cacheDir,
				TmuxDir:  filepath.Join(root, "tmux"),
				ProcRoot: filepath.Join(root, "proc"),
				Columns:  columns,
				UID:      1000,
				Env:      map[string]string{},
				Command:  quietRunner{},
			})
			if err != nil {
				t.Fatal(err)
			}
			plain := regexp.MustCompile(`\x1b\[[0-9;]*m`).ReplaceAllString(got, "")
			if plain != testcase.want {
				t.Errorf("render = %q, want %q", plain, testcase.want)
			}
		})
	}
}

// The scoped Fable window is resolved into data.RateLimits.Windows before
// recordRateLimits runs, but the snapshot writer only ever copied the two
// flat windows out of that map. A host whose Limits tab reads nothing BUT
// this snapshot (credentials in the OS keychain, so no usage-API path) could
// therefore never show Fable, however faithfully it was rendered inline.
func TestStatuslineQuotaSnapshotCarriesTheScopedFableWindow(t *testing.T) {
	root := t.TempDir()
	configDir := filepath.Join(root, ".cc", "2")
	rateDir := filepath.Join(root, "rates")
	now := time.Now().Truncate(time.Second)
	fableResets := now.Add(5 * 24 * time.Hour).UTC()
	runtime := Runtime{
		Now: func() time.Time { return now }, Home: root, ConfigDir: configDir,
		CacheDir: filepath.Join(root, "cache"), RateLimitDir: rateDir,
		SIDDir: filepath.Join(root, "sid"), TmuxDir: filepath.Join(root, "tmux"),
		ProcRoot: filepath.Join(root, "proc"), Columns: 120, UID: 1000,
		AccountDirs: map[string]int{configDir: 2}, Env: map[string]string{}, Command: quietRunner{},
	}
	input := []byte(fmt.Sprintf(`{
  "model":{"display_name":"Fable 5.1"},
  "session_id":"fable-session",
  "rate_limits":{
    "five_hour":{"used_percentage":31,"resets_at":%d},
    "seven_day":{"used_percentage":47,"resets_at":%d},
    "limits":[{"kind":"weekly_scoped","scope":{"model":{"display_name":"Fable"}},"percent":62,"resets_at":%q,"is_active":true}]
  }
}`, now.Add(4*time.Hour).Unix(), now.Add(6*24*time.Hour).Unix(), fableResets.Format(time.RFC3339)))
	if _, err := Render(context.Background(), input, runtime); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(filepath.Join(rateDir, "acct-2.fable-session.json"))
	if err != nil {
		t.Fatalf("read account 2 quota snapshot: %v", err)
	}
	var snapshot struct {
		FiveHourUsed  int64 `json:"five_hour_used"`
		FableUsed     int64 `json:"fable_used"`
		FableResetsAt int64 `json:"fable_resets_at"`
	}
	if err := json.Unmarshal(body, &snapshot); err != nil {
		t.Fatal(err)
	}
	if snapshot.FiveHourUsed != 31 || snapshot.FableUsed != 62 || snapshot.FableResetsAt != fableResets.Unix() {
		t.Fatalf("snapshot=%#v, want five_hour 31 and Fable 62 resetting at %d", snapshot, fableResets.Unix())
	}
}

// 0% is a real reading: a fresh five-hour window at 0% used to write no
// snapshot at all, so the usage door fell through to the endpoint on exactly
// the seats that had just started. The snapshot now carries every window the
// stdin payload did under `windows` — scoped Fable and the gateway's
// spend_limit included — beside the flat keys an older build's reader
// expects, and a null window or a non-window key (model_scoped) neither fails
// the render nor lands as a window.
func TestStatuslineQuotaSnapshotRecordsAZeroFiveHourReadingAndEveryWindow(t *testing.T) {
	root := t.TempDir()
	configDir := filepath.Join(root, ".cc", "2")
	rateDir := filepath.Join(root, "rates")
	now := time.Now().Truncate(time.Second)
	fiveReset := now.Add(4 * time.Hour).Unix()
	sevenReset := now.Add(6 * 24 * time.Hour).Unix()
	spendReset := now.Add(20 * 24 * time.Hour).Unix()
	fableReset := now.Add(5 * 24 * time.Hour).UTC()
	runtime := Runtime{
		Now: func() time.Time { return now }, Home: root, ConfigDir: configDir,
		CacheDir: filepath.Join(root, "cache"), RateLimitDir: rateDir,
		SIDDir: filepath.Join(root, "sid"), TmuxDir: filepath.Join(root, "tmux"),
		ProcRoot: filepath.Join(root, "proc"), Columns: 120, UID: 1000,
		AccountDirs: map[string]int{configDir: 2}, Env: map[string]string{}, Command: quietRunner{},
	}
	input := []byte(fmt.Sprintf(`{
  "model":{"display_name":"Opus 4"},
  "session_id":"fresh-session",
  "rate_limits":{
    "five_hour":{"used_percentage":0,"resets_at":%d},
    "seven_day":{"used_percentage":0,"resets_at":%d},
    "spend_limit":{"used_percentage":12.5,"resets_at":%d},
    "seven_day_sonnet":null,
    "seven_day_opus":{"used_percentage":3,"resets_at":%d},
    "model_scoped":[{"model":"opus","used_percentage":3}],
    "limits":[{"kind":"weekly_scoped","scope":{"model":{"display_name":"Fable"}},"percent":0,"resets_at":%q,"is_active":true}]
  }
}`, fiveReset, sevenReset, spendReset, sevenReset, fableReset.Format(time.RFC3339)))
	if _, err := Render(context.Background(), input, runtime); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(filepath.Join(rateDir, "acct-2.fresh-session.json"))
	if err != nil {
		t.Fatalf("read account 2 quota snapshot: %v", err)
	}
	type window struct {
		UsedPercentage float64 `json:"used_percentage"`
		ResetsAt       int64   `json:"resets_at"`
	}
	var snapshot struct {
		FiveHourUsed     *int64            `json:"five_hour_used"`
		FiveHourResetsAt int64             `json:"five_hour_resets_at"`
		Windows          map[string]window `json:"windows"`
	}
	if err := json.Unmarshal(body, &snapshot); err != nil {
		t.Fatal(err)
	}
	want := map[string]window{
		"five_hour":       {0, fiveReset},
		"seven_day":       {0, sevenReset},
		"spend_limit":     {12.5, spendReset},
		"seven_day_opus":  {3, sevenReset},
		"seven_day_fable": {0, fableReset.Unix()},
	}
	if len(snapshot.Windows) != len(want) {
		t.Fatalf("snapshot windows=%v, want exactly %v", snapshot.Windows, want)
	}
	for key, expected := range want {
		if got, ok := snapshot.Windows[key]; !ok || got != expected {
			t.Fatalf("snapshot window %s=%v (present=%v), want %v", key, got, ok, expected)
		}
	}
	if snapshot.FiveHourUsed == nil || *snapshot.FiveHourUsed != 0 || snapshot.FiveHourResetsAt != fiveReset {
		t.Fatalf(
			"legacy five-hour keys=%v/%d, want 0 resetting at %d",
			snapshot.FiveHourUsed, snapshot.FiveHourResetsAt, fiveReset,
		)
	}
	usage, _, found, err := usagehook.ReadStatuslineSnapshot(rateDir, 2, configDir, now, time.Minute)
	if err != nil || !found || usage.FiveHour.Utilization == nil || *usage.FiveHour.Utilization != 0 {
		t.Fatalf("read back found=%v err=%v five_hour=%v, want the 0%% reading", found, err, usage.FiveHour)
	}
}

// TestEngineFromEnvironmentIgnoresTheLoginDefault: the login default is no
// engine signal; a real Claude seat still names itself by its session id.
func TestEngineFromEnvironmentIgnoresTheLoginDefault(t *testing.T) {
	const dir = "/home/test/.cc/1"
	for _, test := range []struct {
		name string
		env  map[string]string
		want pfmengine.ID
	}{
		{"neither set", map[string]string{}, ""},
		{"login default", map[string]string{"CLAUDE_CONFIG_DIR": dir, claudelaunch.ConfigDirDefaultEnv: dir}, ""},
		{"explicit", map[string]string{"CLAUDE_CONFIG_DIR": dir}, pfmengine.Claude},
		{"login default inside a Claude seat", map[string]string{
			"CLAUDE_CONFIG_DIR": dir, claudelaunch.ConfigDirDefaultEnv: dir, "CLAUDE_CODE_SESSION_ID": "s",
		}, pfmengine.Claude},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := EngineFromEnvironment(func(key string) string { return test.env[key] })
			if got != test.want || (test.want == "") != errors.Is(err, ErrNoEngineInEnvironment) {
				t.Fatalf("EngineFromEnvironment(%q) = (%q, %v), want %q", test.env, got, err, test.want)
			}
		})
	}
}

// A render whose caller named no SID directory writes its breadcrumb where
// every hook and resolver reads it — PFM_SID_DIR, else the host-wide
// rendezvous — never under its own cache directory or TMPDIR.
func TestNormalizedSIDDirIsTheSharedRendezvous(t *testing.T) {
	cache := t.TempDir()
	for _, row := range []struct {
		name string
		env  map[string]string
		want string
	}{
		{"named", map[string]string{"PFM_SID_DIR": "/jail/sid", "TMPDIR": "/jail/tmp"}, "/jail/sid"},
		{"unnamed", map[string]string{"TMPDIR": "/jail/tmp"}, "/tmp/cc-sid"},
	} {
		t.Run(row.name, func(t *testing.T) {
			got := Runtime{Home: t.TempDir(), CacheDir: cache, Env: row.env}.normalized().SIDDir
			if got != row.want {
				t.Fatalf("SIDDir = %q, want %q", got, row.want)
			}
		})
	}
}
