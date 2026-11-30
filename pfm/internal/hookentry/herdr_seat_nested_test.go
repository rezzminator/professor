package hookentry

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/gather"
)

func TestHerdrNestedReporter(t *testing.T) {
	type process struct {
		pid, parent int
		argv        string // "" writes no command line
	}
	const hook, host = 700, 100
	pfmHook := "/fixture/pfm\x00internal\x00herdr-state\x00working\x00"
	seatHost := "/fixture/pfm\x00internal\x00seat-host\x00seat\x00"
	cases := []struct {
		name     string
		engine   string
		reporter pfmengine.ID
		procs    []process
		want     bool
		wantErr  string
	}{
		{
			name: "codex under the seat's claude", engine: "cc", reporter: pfmengine.Codex,
			procs: []process{
				{hook, 600, pfmHook},
				{600, 500, "/usr/bin/codex\x00exec\x00"},
				{500, 200, "/bin/bash\x00-c\x00"},
				{200, host, "claude\x00"},
				{host, 1, seatHost},
			},
			want: true,
		},
		{
			name: "claude under the seat's codex", engine: "cx", reporter: pfmengine.Claude,
			procs: []process{
				{hook, 600, pfmHook},
				{600, 500, "/opt/claude/versions/2.1.0\x00-p\x00"},
				{500, host, "/usr/bin/codex\x00"},
				{host, 1, seatHost},
			},
			want: true,
		},
		{
			name: "codex under a shell of the seat, no claude between", engine: "cc", reporter: pfmengine.Codex,
			procs: []process{
				{hook, 600, pfmHook}, {600, 500, "/usr/bin/codex\x00"}, {500, host, "/bin/sh\x00"}, {host, 1, seatHost},
			},
			want: false,
		},
		{
			name: "claude below the reporter's codex", engine: "cc", reporter: pfmengine.Codex,
			procs: []process{
				{hook, 600, pfmHook}, {600, 500, "claude\x00"}, {500, host, "/usr/bin/codex\x00"}, {host, 1, seatHost},
			},
			want: false,
		},
		{
			name: "seat's claude with no reporter engine process", engine: "cc", reporter: pfmengine.Codex,
			procs: []process{{hook, 200, pfmHook}, {200, host, "claude\x00"}, {host, 1, seatHost}},
			want:  false,
		},
		{
			name: "claude above the supervisor only", engine: "cc", reporter: pfmengine.Codex,
			procs: []process{
				{hook, 600, pfmHook}, {600, host, "/usr/bin/codex\x00"}, {host, 50, seatHost}, {50, 1, "claude\x00"},
			},
			want: false,
		},
		{
			name: "ancestry outside the supervisor", engine: "cc", reporter: pfmengine.Codex,
			procs: []process{
				{hook, 600, pfmHook}, {600, 200, "/usr/bin/codex\x00"}, {200, 1, "claude\x00"},
			},
			wantErr: "reporter ancestry does not reach seat seat supervisor 100",
		},
		{
			name: "ancestor exited mid-walk", engine: "cc", reporter: pfmengine.Codex,
			procs:   []process{{hook, 600, pfmHook}, {600, 500, "/usr/bin/codex\x00"}},
			wantErr: "read reporter ancestor 500: ",
		},
		{
			name: "unreadable command line", engine: "cc", reporter: pfmengine.Codex,
			procs:   []process{{hook, 600, pfmHook}, {600, host, ""}, {host, 1, seatHost}},
			wantErr: "read reporter ancestor 600: ",
		},
		{
			name: "unknown seat engine", engine: "zz", reporter: pfmengine.Codex,
			procs:   []process{{hook, host, pfmHook}, {host, 1, seatHost}},
			wantErr: `seat seat: unknown engine "zz"`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			for _, p := range tc.procs {
				dir := filepath.Join(root, strconv.Itoa(p.pid))
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
				fields := make([]string, 24)
				for i := range fields {
					fields[i] = "0"
				}
				fields[0], fields[1], fields[19] = "S", strconv.Itoa(p.parent), "100"
				stat := fmt.Sprintf("%d (p) %s", p.pid, strings.Join(fields, " "))
				if err := os.WriteFile(filepath.Join(dir, "stat"), []byte(stat), 0o600); err != nil {
					t.Fatal(err)
				}
				if p.argv != "" {
					if err := os.WriteFile(filepath.Join(dir, "cmdline"), []byte(p.argv), 0o600); err != nil {
						t.Fatal(err)
					}
				}
			}
			seat := fleetdb.Seat{SeatID: "seat", Engine: tc.engine, SeatHostPID: host}
			got, err := herdrNestedReporter(gather.NewProcFS(root), hook, seat, tc.reporter)
			if tc.wantErr != "" {
				if err == nil || !strings.HasPrefix(err.Error(), tc.wantErr) || got {
					t.Fatalf("herdrNestedReporter = %v, %v; want false and an error starting %q (proc %s)",
						got, err, tc.wantErr, root)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("herdrNestedReporter = %v, %v; want %v, nil (proc %s)", got, err, tc.want, root)
			}
		})
	}
}
