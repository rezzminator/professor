package statusline

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/usagehook"
)

// A login default is no engine signal; a real Claude seat still names itself by its session id.
func TestEngineFromEnvironment(t *testing.T) {
	const dir = "/home/test/.cc/1"
	login := map[string]string{"CLAUDE_CONFIG_DIR": dir, claudelaunch.ConfigDirDefaultEnv: dir}
	seat := map[string]string{
		"CLAUDE_CONFIG_DIR": dir, claudelaunch.ConfigDirDefaultEnv: dir, "CLAUDE_CODE_SESSION_ID": "s",
	}
	for _, row := range []struct {
		name string
		env  map[string]string
		want pfmengine.ID
	}{
		{"neither set", map[string]string{}, ""},
		{"codex session variable", map[string]string{"CODEX_THREAD_ID": "set"}, pfmengine.Codex},
		{"claude home variable", map[string]string{"CLAUDE_CONFIG_DIR": "set"}, pfmengine.Claude},
		{"login default", login, ""},
		{"explicit", map[string]string{"CLAUDE_CONFIG_DIR": dir}, pfmengine.Claude},
		{"login default inside a Claude seat", seat, pfmengine.Claude},
	} {
		t.Run(row.name, func(t *testing.T) {
			got, err := EngineFromEnvironment(func(key string) string { return row.env[key] })
			if got != row.want || (row.want == "" && !errors.Is(err, ErrNoEngineInEnvironment)) ||
				(row.want != "" && err != nil) {
				t.Fatalf("EngineFromEnvironment(%q) = (%q, %v), want %q", row.env, got, err, row.want)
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
	must(t, err)
	if runtime.Engine != pfmengine.Codex || runtime.ConfigDir != codexHome {
		t.Fatalf("DefaultRuntime() engine=%q account home=%q, want codex/%q",
			runtime.Engine, runtime.ConfigDir, codexHome)
	}
}

func TestUnmatchedAccountHasNoBadge(t *testing.T) {
	unknownDir := Runtime{
		Home: t.TempDir(), ConfigDir: filepath.Join(t.TempDir(), "unmatched"),
		AccountDirs: map[string]int{filepath.Join(t.TempDir(), "account-one"): 1},
	}
	if badge, account := accountBadge(unknownDir); badge != "" || account != 0 {
		t.Errorf("unknown account badge=%q account=%d, want empty/0", badge, account)
	}
	if badge, account := accountBadgeForID(
		Runtime{AccountEmojis: map[int]string{1: "🥇"}},
		2,
	); badge != "" ||
		account != 0 {
		t.Errorf("missing configured account badge=%q account=%d, want empty/0", badge, account)
	}
}

// Each row renders one payload and asserts the whole screen.
func TestRenderScreens(t *testing.T) {
	for _, row := range []struct {
		name    string
		account int // the ConfigDir's account, 0 for none
		now     time.Time
		sockets []string
		procNet bool // sockets are listed in proc/net/unix, all but the grave one
		engine  pfmengine.ID
		payload string
		want    string
	}{
		{
			name: "claude account 4 does not render codex usage", account: 4, payload: `{}`,
			want: `🍀 ● Claude·effort unknown │ ~ │ · ·
🟢 ▱▱▱▱▱▱▱▱ ················ ?%      ?/? ctx unknown │ ⏳ 0s │ Σ $? · ? in · ? out · ? tools
▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱ codex-7d: no data
`,
		},
		{
			name: "the fable weekly window and symbol", now: time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC),
			payload: `{"model":{"display_name":"Fable"},"rate_limits":{"limits":[{"kind":"weekly_scoped","percent":22.6,` +
				`"resets_at":"2030-01-07T08:00:00Z","scope":{"model":{"display_name":" fAbLe "}},"is_active":true}]}}`,
			want: `✦ Fable·effort unknown │ ~ │ · ·
🟢 ▱▱▱▱▱▱▱▱ ················ ?%      ?/? ctx unknown │ ⏳ 0s │ Σ $? · ? in · ? out · ? tools
▱▱▱▱▱▱▱▱ 5h-used:— │ ▰▱▱▱▱ 7d-fable-used:23% ↻6d8h │ ▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱ 7d-used:—
▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱ codex-7d: no data
`,
		},
		{
			name:    "unknown top-level windows are dropped",
			payload: `{"rate_limits":{"seven_day_nimbus_quill":{"used_percentage":17,"resets_at":1800086400},"plan_type":"fixture"}}`,
			want: `● Claude·effort unknown │ ~ │ · ·
🟢 ▱▱▱▱▱▱▱▱ ················ ?%      ?/? ctx unknown │ ⏳ 0s │ Σ $? · ? in · ? out · ? tools
▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱ codex-7d: no data
`,
		},
		{
			name: "native identity, metrics and sky", account: 1, now: time.Unix(1_786_838_400, 0),
			sockets: []string{"probe-cc-one", "probe-cc-two", "probe-cx-one"},
			payload: `{"model":{"display_name":"Opus 4"},"workspace":{"current_dir":"/work/sample"},
  "context_window":{"used_percentage":42.9,"total_input_tokens":12345,"total_output_tokens":678,
    "current_usage":{"cache_read_input_tokens":8000,"cache_creation_input_tokens":2000,"input_tokens":345}},
  "cost":{"total_cost_usd":3.42,"total_duration_ms":332000},"effort":{"level":"high"},"thinking":{"enabled":true},
  "session_name":"BUILDER:1","session_id":"11111111-1111-4111-8111-111111111111"}`,
			want: "🥇 ◆ Opus 4·▰▰▰ high │ sample │ 🔖 BUILDER:1 │ ·2 ·1\n🟢 ▰▰▰▱▱▱▱▱ ··············· 43%  10.3K/? ctx unknown │ ⏳ 5m32s │ Σ $3.42 · ? in · ? out · ? tools\n▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱ codex-7d: no data\n",
		},
		{
			name: "only the sockets present in proc are counted on linux", account: 1,
			sockets: []string{"probe-cc-live", "probe-cc-grave", "probe-cx-live", "probe-ox-live"}, procNet: true,
			payload: `{"model":{"display_name":"Claude"}}`,
			want: `🥇 ● Claude·effort unknown │ ~ │ ·1 ·1 ·1
🟢 ▱▱▱▱▱▱▱▱ ················ ?%      ?/? ctx unknown │ ⏳ 0s │ Σ $? · ? in · ? out · ? tools
▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱ codex-7d: no data
`,
		},
	} {
		t.Run(row.name, func(t *testing.T) {
			root := t.TempDir()
			runtime := jailRuntime(root)
			if row.account != 0 {
				runtime.ConfigDir = filepath.Join(root, ".cc", strconv.Itoa(row.account))
			}
			if row.account == 4 {
				runtime.AccountDirs = map[string]int{runtime.ConfigDir: 4}
				runtime.AccountEmojis = map[int]string{4: "🍀"}
			}
			if !row.now.IsZero() {
				runtime.Now = func() time.Time { return row.now }
			}
			if row.sockets != nil {
				runtime.Env = map[string]string{"PFM_TEST_PROBE_SOCKETS": "1"}
			}
			proc := []string{"Num RefCount Protocol Flags Type St Inode Path"}
			for i, socket := range row.sockets {
				path := writeFile(t, filepath.Join(runtime.TmuxDir, socket), "")
				if !strings.HasSuffix(socket, "-grave") {
					proc = append(proc, fmt.Sprintf("%d: 2 0 00010000 0001 01 %d %s", i, i+1, path))
				}
			}
			if row.procNet {
				writeLines(t, filepath.Join(runtime.ProcRoot, "net", "unix"), proc...)
			}
			wantText(t, "screen", screen(t, runtime, row.payload), row.want)
		})
	}
}

// The snapshot written for the Limits tab carries the account's identity and every window the
// payload did: a 0% reading is real, and a host whose credentials sit in the OS keychain reads
// the scoped Fable window nowhere else.
func TestStatuslineQuotaSnapshot(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	five := now.Add(4 * time.Hour).Unix()
	seven := now.Add(6 * 24 * time.Hour).Unix()
	spend := now.Add(20 * 24 * time.Hour).Unix()
	fable := now.Add(5 * 24 * time.Hour).UTC()
	type window struct {
		UsedPercentage float64 `json:"used_percentage"`
		ResetsAt       int64   `json:"resets_at"`
	}
	type snapshot struct {
		Account          int               `json:"acct"`
		ConfigDir        string            `json:"config_dir"`
		TS               int64             `json:"ts"`
		FiveHourUsed     *int64            `json:"five_hour_used"`
		FiveHourResetsAt int64             `json:"five_hour_resets_at"`
		FableUsed        int64             `json:"fable_used"`
		FableResetsAt    int64             `json:"fable_resets_at"`
		Windows          map[string]window `json:"windows"`
	}
	render := func(t *testing.T, payload string) (snapshot, string, string) {
		t.Helper()
		root := t.TempDir()
		runtime := jailRuntime(root)
		runtime.ConfigDir = filepath.Join(root, ".cc", "2")
		runtime.AccountDirs = map[string]int{runtime.ConfigDir: 2}
		runtime.Now = func() time.Time { return now }
		if _, account := accountBadge(runtime); account != 2 {
			t.Fatalf("accountBadge(config 2)=%d, want 2", account)
		}
		screen(t, runtime, payload)
		var got snapshot
		readJSON(t, filepath.Join(runtime.RateLimitDir, "acct-2.the-session.json"), &got)
		return got, runtime.RateLimitDir, runtime.ConfigDir
	}
	flat := func(fivePct, sevenPct int, extra string) string {
		return fmt.Sprintf(`{"model":{"display_name":"Opus 4"},"session_id":"the-session","rate_limits":{`+
			`"five_hour":{"used_percentage":%d,"resets_at":%d},"seven_day":{"used_percentage":%d,"resets_at":%d}%s}}`,
			fivePct, five, sevenPct, seven, extra)
	}
	limits := func(percent int) string {
		return fmt.Sprintf(`,"limits":[{"kind":"weekly_scoped","scope":{"model":{"display_name":"Fable"}},`+
			`"percent":%d,"resets_at":%q,"is_active":true}]`, percent, fable.Format(time.RFC3339))
	}

	t.Run("account config identity", func(t *testing.T) {
		got, _, configDir := render(t, flat(31, 47, ""))
		if got.Account != 2 || got.ConfigDir != configDir || got.TS != now.Unix() {
			t.Fatalf("quota snapshot identity=%#v, want account 2 config %q at %d", got, configDir, now.Unix())
		}
	})
	t.Run("the scoped fable window", func(t *testing.T) {
		got, _, _ := render(t, flat(31, 47, limits(62)))
		if got.FiveHourUsed == nil || *got.FiveHourUsed != 31 || got.FableUsed != 62 ||
			got.FableResetsAt != fable.Unix() {
			t.Fatalf("snapshot=%#v, want five_hour 31 and Fable 62 resetting at %d", got, fable.Unix())
		}
	})
	// A null window and a non-window key (model_scoped) neither fail the render nor land.
	t.Run("a zero five-hour reading and every window", func(t *testing.T) {
		extra := fmt.Sprintf(`,"spend_limit":{"used_percentage":12.5,"resets_at":%d},"seven_day_sonnet":null,`+
			`"seven_day_opus":{"used_percentage":3,"resets_at":%d},"model_scoped":[{"model":"opus","used_percentage":3}]`,
			spend, seven)
		got, rateDir, configDir := render(t, flat(0, 0, extra+limits(0)))
		want := map[string]window{
			"five_hour": {0, five}, "seven_day": {0, seven}, "spend_limit": {12.5, spend},
			"seven_day_opus": {3, seven}, "seven_day_fable": {0, fable.Unix()},
		}
		if fmt.Sprint(got.Windows) != fmt.Sprint(want) {
			t.Fatalf("snapshot windows=%v, want exactly %v", got.Windows, want)
		}
		if got.FiveHourUsed == nil || *got.FiveHourUsed != 0 || got.FiveHourResetsAt != five {
			t.Fatalf(
				"legacy five-hour keys=%v/%d, want 0 resetting at %d",
				got.FiveHourUsed,
				got.FiveHourResetsAt,
				five,
			)
		}
		usage, _, found, err := usagehook.ReadStatuslineSnapshot(rateDir, 2, configDir, now, time.Minute)
		if err != nil || !found || usage.FiveHour.Utilization == nil || *usage.FiveHour.Utilization != 0 {
			t.Fatalf("read back found=%v err=%v five_hour=%v, want the 0%% reading", found, err, usage.FiveHour)
		}
	})
}

func TestStatuslineCapturedInputGoldens(t *testing.T) {
	for _, sample := range []struct {
		name    string
		fixture string
		account int
		engine  pfmengine.ID
		env     map[string]string
	}{
		{"primary", "primary", 1, pfmengine.Claude, map[string]string{"PFM_TEST_PROBE_SOCKETS": "1"}},
		{"codex", "gpt", 4, pfmengine.Codex, map[string]string{
			"PFM_TEST_PROBE_SOCKETS": "1", "ANTHROPIC_MODEL": "gpt-5.6-sol[1m]",
		}},
	} {
		t.Run(sample.name, func(t *testing.T) {
			root := t.TempDir()
			now := time.Unix(1_786_838_400, 0)
			runtime := jailRuntime(root)
			runtime.Now = func() time.Time { return now }
			runtime.ConfigDir = filepath.Join(root, ".cc", strconv.Itoa(sample.account))
			runtime.Engine, runtime.Env, runtime.Prices = sample.engine, sample.env, testPrices(t)
			must(t, os.MkdirAll(filepath.Join(runtime.ProcRoot, "net"), 0o700))
			for _, socket := range []string{"probe-cc-one", "probe-cc-two", "probe-cx-one"} {
				writeFile(t, filepath.Join(runtime.TmuxDir, socket), "")
			}
			quota := ""
			if sample.account == 4 {
				quota = `{"primary":{"usedPercent":31.6,"windowDurationMins":300,"resetsAt":1786845600},` +
					`"secondary":{"usedPercent":70.5,"windowDurationMins":10080,"resetsAt":1787443200},"planType":"plus"}`
			}
			runtime.Source = codexHeld(now, quota, 5*time.Minute)
			// A captured input cannot ship the machine path of its transcript; the jail supplies one.
			raw := strings.ReplaceAll(string(mustFixture(t, "render-"+sample.fixture+".json")),
				"__TRANSCRIPT__", writeGoldenTranscript(t, root, now.Add(-12*time.Minute), sample.engine))
			// An existing directory that is no checkout: no git segment.
			for _, name := range []string{"sample", "proxy"} {
				must(t, os.MkdirAll(filepath.Join(root, "work", name), 0o700))
			}
			raw = strings.ReplaceAll(raw, `"/work/`, `"`+root+`/work/`)
			if sample.engine == pfmengine.Claude {
				cacheLaunch(t, root, "11111111-1111-4111-8111-111111111111", true)
			}
			got, err := Render(context.Background(), []byte(raw), runtime)
			must(t, err)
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

// writeGoldenTranscript anchors the cache window at a fixed offset with a one-turn transcript.
func writeGoldenTranscript(t *testing.T, root string, turn time.Time, engine pfmengine.ID) string {
	t.Helper()
	stamp := turn.UTC().Format(time.RFC3339Nano)
	lines := []string{`{"type":"assistant","timestamp":"` + stamp +
		`","message":{"model":"claude-opus-4-1","usage":{"input_tokens":1000,"cache_read_input_tokens":419000}}}`}
	if engine == pfmengine.Codex {
		lines = []string{
			`{"type":"assistant","timestamp":"` + stamp + `"}`,
			`{"payload":{"type":"token_count","info":{"last_token_usage":{"total_tokens":136000},"model_context_window":272000}}}`,
		}
	}
	return writeLines(t, filepath.Join(root, "transcript.jsonl"), lines...)
}

// The harness reports an empty window right after a compaction: the gauge is an estimate from the
// cached floor plus postTokens, whatever model is then selected, and Claude Code re-appending the
// last reply with zeroed usage after the boundary never turns it into 0.
func TestRenderUsesPostCompactFloorEstimateInsteadOfStaleSelfReport(t *testing.T) {
	const reply = `{"type":"assistant","isSidechain":false,"message":{"id":"msg_reply","model":"claude-opus-4-1",` +
		`"usage":{"input_tokens":1000,"cache_read_input_tokens":699000,"cache_creation_input_tokens":0,"output_tokens":1000}}}`
	const replayed = `{"type":"assistant","isSidechain":false,"message":{"id":"msg_reply","model":"claude-opus-4-1",` +
		`"usage":{"input_tokens":0,"cache_read_input_tokens":0,"cache_creation_input_tokens":0,"output_tokens":0}}}`
	const boundary = `{"type":"system","subtype":"compact_boundary","compactMetadata":{"postTokens":150000}}`
	for _, row := range []struct {
		name, model string
		replayed    []string
	}{
		{name: "same model", model: "claude-opus-4-1"},
		{name: "model switched after it", model: "claude-sonnet-4-5"},
		{name: "1M variant of the model", model: "claude-opus-4-1[1m]"},
		{name: "reply replayed after the boundary", model: "claude-opus-4-1", replayed: []string{replayed}},
	} {
		t.Run(row.name, func(t *testing.T) {
			root := t.TempDir()
			path := writeLines(
				t,
				filepath.Join(root, "session.jsonl"),
				append([]string{reply, boundary}, row.replayed...)...)
			xdgCache := filepath.Join(root, "xdg-cache")
			writeFile(t, filepath.Join(xdgCache, "pfm-statusline", "claude-work-sample.txt"), "50000\n")
			runtime := jailRuntime(root)
			runtime.Env = map[string]string{"XDG_CACHE_HOME": xdgCache}
			got := screen(t, runtime, `{"model":{"id":"`+row.model+`","display_name":"Opus 4"},"cwd":"/work/sample",
  "context_window":{"context_window_size":1000000,"used_percentage":0,
    "current_usage":{"input_tokens":0,"cache_read_input_tokens":0,"cache_creation_input_tokens":0}},
  "transcript_path":`+jsonText(path)+`}`)
			wantText(t, "~20% post-compact gauge", got, `◆ Opus 4·effort unknown │ sample │ · ·
🟢 ▰▰▱▱▱▱▱▱ ·············· ~20% 200.0K/1.0M │ ⏳ 0s │ Σ $? · 700.0K in · 1.0K out · 0 tools
▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱ codex-7d: no data
`)
		})
	}
}

func TestRenderMarksCompactBoundaryEstimateWithoutPostTokens(t *testing.T) {
	root := t.TempDir()
	path := writeLines(
		t,
		filepath.Join(root, "session.jsonl"),
		`{"type":"assistant","message":{"model":"claude-opus-4-1","usage":{"input_tokens":1000,"cache_read_input_tokens":699000}}}`,
		`{"type":"system","subtype":"compact_boundary","compactMetadata":{}}`,
	)
	got := screen(t, jailRuntime(root), `{"model":{"id":"claude-opus-4-1","display_name":"Opus 4"},"cwd":"/work/sample",
  "context_window":{"context_window_size":1000000,"used_percentage":77},"transcript_path":`+jsonText(path)+`}`)
	wantText(t, "estimated prior occupancy", got, `◆ Opus 4·effort unknown │ sample │ · ·
⚡ ▰▰▰▰▰▰▱▱ ·············· ~70% 700.0K/1.0M │ ⏳ 0s │ Σ $? · 700.0K in · 0 out · 0 tools
▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱ codex-7d: no data
`)
}

func TestRenderUsesMeasuredTranscriptAndCachesFloorWithPromptCount(t *testing.T) {
	root := t.TempDir()
	path := writeLines(
		t,
		filepath.Join(root, "session.jsonl"),
		`{"type":"user","message":{"content":"first"}}`,
		`{"type":"assistant","isSidechain":false,"message":{"model":"claude-opus-4-1","usage":{"input_tokens":1000,"cache_read_input_tokens":249000}}}`,
		`{"type":"user","message":{"content":"second"}}`,
	)
	runtime := jailRuntime(root)
	runtime.Prices = testPrices(t)
	got := screen(t, runtime, `{"model":{"display_name":"Opus 4"},"cwd":"/work/sample",
  "context_window":{"context_window_size":1000000,"used_percentage":77,"current_usage":{"input_tokens":1000}},
  "transcript_path":`+jsonText(path)+`}`)
	if !strings.Contains(got, "25%") || strings.Contains(got, "77%") ||
		!strings.Contains(got, "25% 250.0K/1.0M │ ⏳ 0s │ Σ $0.39 · 250.0K in · 0 out · 0 tools") {
		t.Fatalf("measured transcript gauge or prompt count missing:\n%q", got)
	}
	floor, err := os.ReadFile(filepath.Join(root, ".cache", "pfm-statusline", "claude-work-sample.txt"))
	if err != nil || string(floor) != "250000\n" {
		t.Fatalf("cached floor = %q, %v; want 250000", floor, err)
	}
}

func TestDefaultUnknownCacheWindowRendersInfinity(t *testing.T) {
	root := t.TempDir()
	cacheLaunch(t, root, "S", true)
	path := writeLines(
		t,
		filepath.Join(root, "session.jsonl"),
		`{"type":"assistant","message":{"usage":{"input_tokens":1000}}}`,
	)
	// The record makes a new 1h chat's empty anchor explicit.
	segment := cacheWindowSegment(jailRuntime(root), time.Now(), path, -1, nil, "S")
	wantText(t, "unknown default cache window", stripANSICodes(segment), " │ 💾1h∞")
}

func TestCodexSegmentDoesNotOverwriteTranscriptGauge(t *testing.T) {
	root := t.TempDir()
	path := writeLines(
		t,
		filepath.Join(root, "rollout.jsonl"),
		`{"payload":{"type":"token_count","info":{"last_token_usage":{"total_tokens":68000},"model_context_window":272000}}}`,
	)
	runtime := jailRuntime(root)
	runtime.Engine, runtime.Env = pfmengine.Codex, map[string]string{"ANTHROPIC_MODEL": "gpt-5.6-sol"}
	got := screen(t, runtime, `{"context_window":{"context_window_size":1000000,"used_percentage":77,`+
		`"current_usage":{"input_tokens":136000}},"transcript_path":`+jsonText(path)+`}`)
	wantText(t, "Codex gauge from the transcript", got, `● sol-5.6·effort unknown │ ~ │ · ·
🟢 ▰▰▱▱▱▱▱▱ ··············· 25%  68.0K/272.0K │ ⏳ 0s │ 💾–
ChatGPT quota missing
`)
}

func TestCodexEngineOwnsCodexUsageIndependentOfAccountID(t *testing.T) {
	r := parityRuntime(t)
	r.Engine = pfmengine.Codex
	r.AccountDirs = map[string]int{r.ConfigDir: 2}
	got := screen(t, r, `{"model":{"id":"gpt-6.1-sol"},"context_window":{"current_usage":{"input_tokens":165000}},`+
		`"cost":{"total_cost_usd":99}}`)
	wantText(t, "Codex render", got, `● sol-6.1·effort unknown │ ~ │ ·1 ·
🟢 ▰▰▰▱▱▱▱▱ ··············· 33% 165.0K/500.0K │ ⏳ 0s │ 💾–
ChatGPT quota missing
`)
}

// The cache window never reports "could not measure" with the pixels of "there is none"; the
// readable rows stop an always-on marker from passing.
func TestCacheWindowSaysSoWhenTheTranscriptCannotBeRead(t *testing.T) {
	root := t.TempDir()
	cacheLaunch(t, root, "S", false)
	now := time.Unix(1_786_838_400, 0)
	live := writeLines(t, filepath.Join(root, "live.jsonl"),
		`{"type":"user","timestamp":"`+now.Add(-2*time.Minute).UTC().Format(time.RFC3339Nano)+`"}`)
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
			runtime := jailRuntime(root)
			runtime.CacheDir = filepath.Join(t.TempDir(), "cache")
			must(t, os.MkdirAll(runtime.CacheDir, 0o700))
			runtime.Now = func() time.Time { return now }
			if testcase.columns != 0 {
				runtime.Columns = testcase.columns
			}
			model := testcase.model
			if model == "" {
				model = `{"display_name":"Opus 4"}`
			}
			got := screen(t, runtime, `{"session_id":"S","model":`+model+`,"workspace":{"current_dir":"/work/sample"},`+
				`"context_window":{"used_percentage":10},"transcript_path":`+jsonText(testcase.path)+`}`)
			wantText(t, "render", got, testcase.want)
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
