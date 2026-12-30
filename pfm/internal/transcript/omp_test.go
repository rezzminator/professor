package transcript

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	ompSlotLine   = `{"type":"title","v":1,"title":"Prune the roses","source":"user","updatedAt":"2026-10-04T08:00:00.000Z","pad":"  "}`
	ompHeaderLine = `{"type":"session","version":3,"id":"0199a000-0000-7000-8000-000000000001","timestamp":"2026-10-04T08:00:00.000Z","cwd":"/work/garden","title":"Old name","titleSource":"auto"}`
)

func writeOMP(t *testing.T, lines ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "2026-10-04T08-00-00-000Z_0199a000-0000-7000-8000-000000000001.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// ompLineOf is a message entry: id under parent, the message's members after its role.
func ompLineOf(id, parent, second, members string) string {
	quoted := "null"
	if parent != "" {
		quoted = `"` + parent + `"`
	}
	return `{"type":"message","id":"` + id + `","parentId":` + quoted + `,"timestamp":"2026-10-04T08:00:` + second +
		`.000Z","message":{` + members + `}}`
}

func condensedLines(entries []Entry) string {
	lines := make([]string, len(entries))
	for at, entry := range entries {
		lines[at] = Condensed(entry)
	}
	return strings.Join(lines, "\n")
}

// ompRewound is a chat that went back: b1 and b2 are the branch it left, and a
// side call hangs off an old entry without moving the active leaf.
func ompRewound() []string {
	return []string{
		ompSlotLine,
		ompHeaderLine,
		ompLineOf(
			"a1",
			"",
			"01",
			`"role":"user","content":[{"type":"text","text":"cut the roses"}],"attribution":"user"`,
		),
		ompLineOf(
			"b1",
			"a1",
			"02",
			`"role":"assistant","content":[{"type":"text","text":"left behind"}],"model":"m1","stopReason":"stop","usage":{"input":1,"output":1}`,
		),
		ompLineOf("b2", "b1", "03", `"role":"user","content":"never asked","attribution":"user"`),
		ompLineOf(
			"a2",
			"a1",
			"04",
			`"role":"assistant","content":[{"type":"text","text":"cutting"},{"type":"toolCall","id":"t1","name":"bash","arguments":{"command":"snip"}}],"model":"m2","stopReason":"toolUse","usage":{"input":10,"output":5,"cacheRead":30,"cacheWrite":2}`,
		),
		ompLineOf(
			"a3",
			"a2",
			"05",
			`"role":"toolResult","toolCallId":"t1","toolName":"bash","content":[{"type":"text","text":"ok"}],"isError":false`,
		),
		`{"type":"model_usage","id":"s1","parentId":"b2","timestamp":"2026-10-04T08:00:06.000Z","activeLeafId":"a3","purpose":"title"}`,
	}
}

func TestIsOMPLine(t *testing.T) {
	for line, want := range map[string]bool{
		ompSlotLine:   true,
		ompHeaderLine: true,
		`{"type":"moon_phase","id":"a","parentId":null}`: true,
		`{"type":"title","title":"Prune the roses"}`:     false,
		`{"type":"session","id":"a"}`:                    false,
		`{"type":"user","uuid":"a","parentUuid":null}`:   false,
		`{"type":"message","parentId":null}`:             false,
		`["title"]`:                                      false,
		``:                                               false,
	} {
		if got := IsOMPLine([]byte(line)); got != want {
			t.Errorf("IsOMPLine(%s) = %v, want %v", line, got, want)
		}
	}
}
