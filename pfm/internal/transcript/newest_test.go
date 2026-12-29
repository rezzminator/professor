package transcript

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// TestAReadingIsNeverDatedBeforeTheNewestRecordItRead (D7): an engine that
// ends its turn between a read's stat and its read of the bytes hands the read
// the turn's last record. The reading must date the transcript no earlier
// than that record: dated by the stat before it, a turn that ended this
// instant reads as idle since the tool call before it, and a watch announces
// IDLE before --idle-after has run.
func TestAReadingIsNeverDatedBeforeTheNewestRecordItRead(t *testing.T) {
	const working = `{"type":"user","message":{"content":"run the suite"}}` + "\n" +
		`{"type":"assistant","message":{"model":"claude-a","content":[{"type":"tool_use","name":"Bash",` +
		`"input":{"command":"go test"}}]}}` + "\n"
	const finished = `{"type":"assistant","message":{"model":"claude-a",` +
		`"content":[{"type":"text","text":"finished"}]}}` + "\n"
	for _, test := range []struct {
		name string
		read func(t *testing.T, path string, race func()) Reading
	}{
		{name: "the whole read", read: func(t *testing.T, path string, race func()) Reading {
			race()
			reading, err := ReadNewest(context.Background(), path, string(pfmengine.Claude), TextCap)
			if err != nil {
				t.Fatal(err)
			}
			return reading
		}},
		{name: "a first incremental read", read: func(t *testing.T, path string, race func()) Reading {
			race()
			reading, err := new(Reader).Read(context.Background(), path, string(pfmengine.Claude), TextCap)
			if err != nil {
				t.Fatal(err)
			}
			return reading
		}},
		{name: "a resumed incremental read", read: func(t *testing.T, path string, race func()) Reading {
			reader := new(Reader)
			if _, err := reader.Read(context.Background(), path, string(pfmengine.Claude), TextCap); err != nil {
				t.Fatal(err)
			}
			race()
			reading, err := reader.Read(context.Background(), path, string(pfmengine.Claude), TextCap)
			if err != nil {
				t.Fatal(err)
			}
			return reading
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "chat.jsonl")
			if err := os.WriteFile(path, []byte(working), 0o600); err != nil {
				t.Fatal(err)
			}
			writer := &readerWriter{t: t, path: path, engine: pfmengine.Claude}
			// The tool call has run for 150 seconds when the turn ends.
			race := func() {
				quiet := time.Now().Add(-150 * time.Second)
				if err := os.Chtimes(path, quiet, quiet); err != nil {
					t.Fatal(err)
				}
				appended := false
				betweenStatAndRead = func(string) {
					if !appended {
						appended = true
						writer.appendBytes([]byte(finished))
					}
				}
				t.Cleanup(func() { betweenStatAndRead = func(string) {} })
			}
			reading := test.read(t, path, race)
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if !reading.HasLast || reading.Last.Text != "finished" {
				t.Fatalf("newest entry %+v (has %v); the read missed the record appended under it", reading.Last,
					reading.HasLast)
			}
			if ended := info.ModTime().UnixNano(); reading.Meta.ModifiedUnixNS < ended {
				t.Fatalf("reading dated %v, %v before the turn's last record it read",
					time.Unix(0, reading.Meta.ModifiedUnixNS), time.Duration(ended-reading.Meta.ModifiedUnixNS))
			}
		})
	}
}
