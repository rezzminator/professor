package hookentry

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/spawn"
)

// The seat of an ended omp keeps the chat /new had moved it to, by omp's note for the pane's terminal; an older note
// is another omp's, and a seat of another engine or another supervisor is left alone.
func TestKeepEndedOMPSession(t *testing.T) {
	const first, second = "019f0000-0000-7000-8000-00000000000a", "019f0000-0000-7000-8000-00000000000b"
	started := time.Unix(1_800_000_000, 0)
	for _, test := range []struct {
		name    string
		engine  pfmengine.ID
		noted   time.Duration
		another bool
		want    string
	}{
		{name: "moved", engine: pfmengine.OMP, noted: time.Minute, want: second},
		{name: "an earlier omp's note", engine: pfmengine.OMP, noted: -time.Minute, want: first},
		{name: "another supervisor's seat", engine: pfmengine.OMP, noted: time.Minute, another: true, want: first},
		{name: "another engine", engine: pfmengine.Codex, noted: time.Minute, want: first},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, home := context.Background(), t.TempDir()
			root := filepath.Join(home, "agent")
			note, at := filepath.Join(root, "terminal-sessions", "ttys009"), started.Add(test.noted)
			file := filepath.Join(root, "sessions", "-fixture", "2030-01-02T03-04-05-006Z_"+second+".jsonl")
			if err := errors.Join(os.MkdirAll(filepath.Dir(note), 0o700),
				os.WriteFile(note, []byte("/fixture\n"+file+"\n"), 0o600), os.Chtimes(note, at, at)); err != nil {
				t.Fatal(err)
			}
			db := fleetdb.OpenSharedState(ctx, paths.Values{StateDB: filepath.Join(home, "pfm.db")})
			seat := fleetdb.Seat{
				SeatID:        "seat",
				SessionID:     first,
				Engine:        string(test.engine),
				Backend:       spawn.BackendHerdr,
				State:         "live",
				HerdrSocket:   "/run/herdr.sock",
				HerdrPane:     "w1:p1",
				SeatHostPID:   50,
				SeatHostStart: 9,
			}
			if err := db.PutSeat(ctx, seat); err != nil {
				t.Fatal(err)
			}
			host := seat
			if test.another {
				host.SeatHostPID = 51
			}
			var stderr bytes.Buffer
			kept := keepEndedOMPSession(ctx, db, host, []string{root}, "/dev/ttys009", started, &stderr)
			stored, _, err := db.Seat(ctx, "seat")
			if err = errors.Join(err, db.Close()); err != nil {
				t.Fatal(err)
			}
			if kept.SessionID != test.want || stored.SessionID != test.want || (stderr.Len() != 0) != test.another {
				t.Errorf(
					"kept %s, recorded %s, said %q; want %s",
					kept.SessionID,
					stored.SessionID,
					stderr.String(),
					test.want,
				)
			}
		})
	}
}
