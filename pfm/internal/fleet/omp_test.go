package fleet

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/compose"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/gather"
	fleetindex "github.com/rezzminator/professor/pfm/internal/index"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/store"
)

// An omp agent directory in use is listed from its files alone: each chat to
// resume, the running one live, and a row to start a new one.
func TestOMPChatsAreListedFromTheirFiles(t *testing.T) {
	const kept, running = "0192e4a0-0000-7000-8000-00000000000a", "0192e4a0-0000-7000-8000-00000000000b"
	home := t.TempDir()
	root := filepath.Join(home, "agent")
	t.Setenv(paths.EnvHome, home)
	t.Setenv(paths.EnvOMPRoot, root)
	for id, title := range map[string]string{kept: "Prune the pears", running: "Water the plums"} {
		path := filepath.Join(root, "sessions", "-orchard", "2026-05-04T03-02-01-000Z_"+id+".jsonl")
		body := `{"type":"title","v":1,"title":"` + title + `"}
{"type":"session","version":3,"id":"` + id + `","timestamp":"2026-05-04T03:02:01.000Z","cwd":"/work/orchard"}
{"type":"message","id":"a","parentId":null,"timestamp":"2026-05-04T03:03:00.000Z","message":{"role":"user","content":"hello"}}
{"type":"message","id":"b","parentId":"a","timestamp":"2026-05-04T03:04:00.000Z","message":{"role":"assistant","content":[]}}
`
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	database, err := store.OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	source, err := fleetindex.SourceFor(pfmengine.OMP)
	if err != nil {
		t.Fatal(err)
	}
	if err := source.Sync(ctx, database, []string{root}, &fleetindex.Counters{}); err != nil {
		t.Fatal(err)
	}
	data, err := LoadDefaultData(ctx, database)
	if err != nil {
		t.Fatal(err)
	}
	const socket = "om-1700000000-42-7"
	live := gather.Snapshot{
		Panes: []gather.ProbePane{{Socket: socket, PaneID: "%0", PID: 100}},
		OMP:   []gather.LiveOMP{{Socket: socket, PaneID: "%0", PID: 101, PanePID: 100, SessionID: running}},
	}
	env := Env{Config: pfmconfig.Defaults(home, nil), Paths: paths.Values{Home: home}}
	kinds := map[string]compose.Kind{}
	for _, row := range ComposeFleet(env, compose.DefaultView, data, live).Rows {
		kinds[row.Name] = row.Kind
	}
	for name, want := range map[string]compose.Kind{
		"Prune the pears": compose.ResumeOMP, "Water the plums": compose.LiveOMP, compose.NewOMPName: compose.NewOMP,
	} {
		if kinds[name] != want {
			t.Errorf("%q is %s, want %s (rows %v)", name, kinds[name], want, kinds)
		}
	}
}
