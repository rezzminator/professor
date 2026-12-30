package tokens

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// ompClock is minutes after 2026-09-21T04:00Z, two hours before goldenNow.
func ompClock(minute int) string {
	return time.UnixMilli(openCodeT0).UTC().Add(time.Duration(minute) * time.Minute).Format("2006-01-02T15:04:05.000Z")
}

func ompUsageOf(input, output, read, write, hour int64, cost float64) string {
	return fmt.Sprintf(`"usage":{"input":%d,"output":%d,"cacheRead":%d,"cacheWrite":%d,"reasoningTokens":5,`+
		`"cttl":{"ephemeral1h":%d},"cost":{"total":%v}}`, input, output, read, write, hour, cost)
}

func ompReply(id string, minute int, provider, model, usage string) string {
	return fmt.Sprintf(`{"type":"message","id":%q,"parentId":null,"timestamp":%q,"message":{"role":"assistant",`+
		`"content":[],"provider":%q,"model":%q,%s}}`, id, ompClock(minute), provider, model, usage)
}

func ompSide(id string, minute int, provider, model, usage string) string {
	return fmt.Sprintf(`{"type":"model_usage","id":%q,"parentId":null,"timestamp":%q,"purpose":"title","provider":%q,`+
		`"model":%q,%s}`, id, ompClock(minute), provider, model, usage)
}

func writeOMPUsage(t *testing.T, path, id, cwd string, minute int, lines ...string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	header := fmt.Sprintf(`{"type":"session","version":3,"id":%q,"timestamp":%q,"cwd":%q}`, id, ompClock(minute), cwd)
	if err := os.WriteFile(path, []byte(header+"\n"+strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	at := time.UnixMilli(openCodeT0).Add(time.Duration(minute) * time.Minute)
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

// seedOMPUsage writes a chat with a side call and a sub-agent, a fork that
// repeats the chat's reply, a chat on an unpriced model, one partly on it, one
// in another project and one older than the window.
func seedOMPUsage(t *testing.T, root string) {
	t.Helper()
	dir := filepath.Join(root, "sessions", "-work-garden")
	file := func(minute int, id string) string {
		return filepath.Join(dir, strings.NewReplacer(":", "-", ".", "-").Replace(ompClock(minute))+"_"+id+".jsonl")
	}
	reply := ompReply("e1", 1, "anthropic", "claude-sonnet-5", ompUsageOf(1_000_000, 100_000, 0, 1_000_000, 400_000, 7))
	chat := file(0, "chat-one")
	writeOMPUsage(t, chat, "chat-one", "/work/garden", 0, reply,
		ompSide("e2", 2, "anthropic", "claude-sonnet-5", ompUsageOf(100_000, 0, 0, 0, 0, 0.25)),
		ompReply("e3", 3, "anthropic", "claude-sonnet-5", ompUsageOf(0, 0, 0, 0, 0, 0)),
		`{"type":"message","id":"cut","par`)
	writeOMPUsage(t, filepath.Join(strings.TrimSuffix(chat, ".jsonl"), "BedSurvey.jsonl"), "child", "/work/garden", 2,
		`{"type":"session_init","id":"i1","parentId":null,"timestamp":"`+ompClock(2)+`","agent":"scout"}`,
		ompReply("e4", 3, "openai-codex", "gpt-5.6-sol", ompUsageOf(100_000, 10_000, 100_000, 0, 0, 0)))
	writeOMPUsage(t, file(5, "fork-one"), "fork-one", "/work/garden", 5, reply,
		ompReply("e5", 6, "anthropic", "claude-sonnet-5", ompUsageOf(10_000, 0, 0, 0, 0, 0.5)))
	writeOMPUsage(t, file(7, "unpriced"), "unpriced", "/work/garden", 7,
		ompReply("e6", 8, "acme", "moon-1", ompUsageOf(900, 100, 0, 0, 0, 0.75)))
	writeOMPUsage(t, file(9, "partly"), "partly", "/work/garden", 9,
		ompReply("e7", 10, "anthropic", "claude-sonnet-5", ompUsageOf(200_000, 0, 0, 0, 0, 0.1)),
		ompSide("e8", 11, "acme", "moon-1", ompUsageOf(90, 10, 0, 0, 0, 0.2)))
	writeOMPUsage(t, file(12, "elsewhere"), "elsewhere", "/work/pond", 12, ompReply("e9", 12, "anthropic",
		"claude-sonnet-5", ompUsageOf(1, 1, 0, 0, 0, 0)))
	writeOMPUsage(t, file(-9000, "old"), "old", "/work/garden", -9000, ompReply("e0", -9000, "anthropic",
		"claude-sonnet-5", ompUsageOf(1, 1, 0, 0, 0, 0)))
}

func TestOMPRefusals(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "absent")
	for _, row := range []struct {
		args   []string
		code   int
		stderr string
	}{
		{
			[]string{"--omp", "--omp-root", missing},
			1,
			"no omp sessions could be read: " + filepath.Join(missing, "sessions") + " is missing",
		},
		{[]string{"--omp"}, 1, "no omp root is configured; pass --omp-root DIR"},
		{[]string{"--omp", "--opencode"}, 2, "--omp is its own mode: it takes no --opencode"},
		{[]string{"--omp", "--tree", "abc"}, 2, "--omp is its own mode: it takes no --tree"},
		{[]string{"--omp-root", missing}, 2, "--omp-root reads omp only: pass --omp with it"},
	} {
		code, stdout, stderr := auditWith(t, Options{}, append(row.args, "--prices", fixture(t, "model-cost.json"))...)
		if code != row.code || stdout != "" || stderr != "pfm tokens: "+row.stderr+"\n" {
			t.Errorf("%v: exit %d stdout %q stderr %q; want %d, %q", row.args, code, stdout, stderr, row.code,
				row.stderr)
		}
	}
}
