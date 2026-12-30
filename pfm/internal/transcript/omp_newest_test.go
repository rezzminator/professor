package transcript

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// ompRecord is the next record of a session file: most hang off the record
// before, some off an older one (a rewind), a few off none; a side record
// leaves an older leaf, no leaf or itself active.
func (writer *readerWriter) ompRecord() []byte {
	older := func(newest int) string { return fmt.Sprintf(`"e%d"`, 1+writer.random.Intn(newest)) }
	parent := fmt.Sprintf(`"e%d"`, writer.serial-1)
	switch roll := writer.random.Intn(20); {
	case roll < 4 && writer.serial > 1:
		parent = older(writer.serial - 1)
	case roll < 5:
		parent = "null"
	}
	members := []string{
		`"type":"message","message":{"role":"user","content":"ask %d","attribution":"user"}`,
		`"type":"message","message":{"role":"assistant","content":[{"type":"text","text":"say %d"}],"model":"m",` +
			`"stopReason":"stop","usage":{"input":7,"output":1}}`,
		`"type":"message","message":{"role":"assistant","content":[{"type":"text","text":"look"},{"type":"toolCall",` +
			`"id":"t","name":"bash","arguments":{"n":%d}}],"stopReason":"toolUse"}`,
		`"type":"message","message":{"role":"toolResult","toolCallId":"t","content":"ok %d"}`,
		`"type":"model_change","model":"p/m%d"`,
		`"type":"model_usage","purpose":"title %d","activeLeafId":` + older(writer.serial),
		`"type":"model_usage","purpose":"title %d","activeLeafId":null`,
		`"type":"message","message":{"role":"user","content":"aside %d"},"activeLeafId":` + older(writer.serial),
	}
	return fmt.Appendf(nil, `{"id":"e%d","parentId":%s,"timestamp":"2026-10-04T08:00:00.000Z",`+
		members[writer.random.Intn(len(members))]+"}\n", writer.serial, parent, writer.serial)
}

// TestReaderFollowsTheActiveBranch: each step appends to one session file, and
// the newest entry read is the active branch's, as a whole read's is.
func TestReaderFollowsTheActiveBranch(t *testing.T) {
	side := func(id, leaf string) string {
		return `{"type":"model_usage","id":"` + id + `","parentId":"a1","timestamp":"2026-10-04T08:01:00.000Z",` +
			`"purpose":"title","activeLeafId":` + leaf + `}`
	}
	said := func(id, parent, text string) string {
		return ompLineOf(id, parent, "30", `"role":"assistant","content":"`+text+`","stopReason":"stop"`)
	}
	for _, row := range []struct {
		name  string
		steps [][2]string // what is appended, the newest entry then
	}{
		{"a rewind, then the next message", [][2]string{
			{strings.Join(ompRewound()[:4], "\n") + "\n", "A left behind"},
			{side("s1", `"a1"`) + "\n", "U cut the roses"},
			{said("c1", "a1", "cut") + "\n", "A cut"},
			{side("s2", `"b1"`) + "\n", "A left behind"},
		}},
		{"a rewind not yet written whole", [][2]string{
			{strings.Join(ompRewound()[:4], "\n") + "\n", "A left behind"},
			{side("s1", `"a1"`)[:40], "A left behind"},
			{side("s1", `"a1"`)[40:], "U cut the roses"},
			{"\n", "U cut the roses"},
			{said("c1", "a1", "cut"), "A cut"},
		}},
		{"a rewind before the first entry", [][2]string{
			{strings.Join(ompRewound()[:4], "\n") + "\n", "A left behind"},
			{side("s1", "null") + "\n", ""},
			{said("c1", "", "anew") + "\n", "A anew"},
		}},
		{"a leaf the file lacks", [][2]string{
			{strings.Join(ompRewound()[:4], "\n") + "\n" + side("s1", `"gone"`) + "\n", "A left behind"},
		}},
		{"a parent the file lacks", [][2]string{
			{strings.Join(ompRewound()[:4], "\n") + "\n", "A left behind"},
			{ompLineOf("d1", "gone", "31", `"role":"toolResult","content":"ok"`) + "\n", "A left behind"},
		}},
		{"a file older than entry ids", [][2]string{
			{ompHeaderLine + "\n" + `{"type":"message","message":{"role":"user","content":"first"}}` + "\n", "U first"},
			{`{"type":"message","message":{"role":"user","content":"second"}}` + "\n", "U second"},
		}},
	} {
		t.Run(row.name, func(t *testing.T) {
			writer := &readerWriter{t: t, path: filepath.Join(t.TempDir(), "chat.jsonl"), engine: pfmengine.OMP}
			reader := new(Reader)
			for at, step := range row.steps {
				writer.appendBytes([]byte(step[0]))
				reading, err := reader.Read(context.Background(), writer.path, string(pfmengine.OMP), TextCap)
				if got := Condensed(reading.Last); err != nil || got != step[1] || reading.HasLast != (got != "") {
					t.Errorf("step %d: newest %q (%v), %v; want %q", at, got, reading.HasLast, err, step[1])
				}
				assertReadsWhole(t, reader, writer.path, pfmengine.OMP, fmt.Sprintf("step %d", at))
			}
		})
	}
}
