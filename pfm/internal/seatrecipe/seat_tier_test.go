package seatrecipe

import (
	"os"
	"path/filepath"
	"testing"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/index"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/sessiontier"
	"github.com/rezzminator/professor/pfm/internal/sqlitedb"
)

func TestSwitchedFromTellsAChoiceFromTheLaunchWord(t *testing.T) {
	for _, tc := range []struct {
		engine              pfmengine.ID
		launched, now, want seatTier
	}{
		{pfmengine.Claude, seatTier{"opus", "max"}, seatTier{}, seatTier{}},
		{pfmengine.Claude, seatTier{}, seatTier{"claude-opus-5-5", "high"}, seatTier{}},
		{pfmengine.Claude, seatTier{"opus", "high"}, seatTier{"claude-opus-5-5", "high"}, seatTier{}},
		{pfmengine.Claude, seatTier{"opus[1m]", ""}, seatTier{"claude-opus-5-5", "high"}, seatTier{}},
		{pfmengine.Claude, seatTier{"opus", ""}, seatTier{"claude-opus-5-5[1m]", ""}, seatTier{model: "claude-opus-5-5[1m]"}},
		{pfmengine.Claude, seatTier{"opus", "max"}, seatTier{"claude-sonnet-5-5", "low"}, seatTier{"claude-sonnet-5-5", "low"}},
		{pfmengine.Claude, seatTier{"claude-opus-5", ""}, seatTier{"claude-opus-5-5", ""}, seatTier{model: "claude-opus-5-5"}},
		{pfmengine.Claude, seatTier{"claude-haiku-4-5", ""}, seatTier{"claude-haiku-4-5-20251001", ""}, seatTier{}},
		{pfmengine.Claude, seatTier{"opusplan", ""}, seatTier{"claude-sonnet-5-5", ""}, seatTier{}},
		{pfmengine.Claude, seatTier{"opusplan", ""}, seatTier{"claude-haiku-4-5", ""}, seatTier{model: "claude-haiku-4-5"}},
		{pfmengine.Claude, seatTier{"default", ""}, seatTier{"claude-sonnet-5-5", ""}, seatTier{}},
		{pfmengine.Claude, seatTier{"", "max"}, seatTier{"", "no such level"}, seatTier{}},
		{pfmengine.Codex, seatTier{"gpt-a", "low"}, seatTier{"gpt-a", "high"}, seatTier{effort: "high"}},
		{pfmengine.Codex, seatTier{"gpt-a", "low"}, seatTier{"gpt-a-b", "low"}, seatTier{model: "gpt-a-b"}},
		{pfmengine.OpenCode, seatTier{"lab/one", ""}, seatTier{"lab/two", ""}, seatTier{model: "lab/two"}},
		{pfmengine.OMP, seatTier{"lab/one", "high"}, seatTier{"lab/one", "auto"}, seatTier{effort: "auto"}},
		{pfmengine.OMP, seatTier{"lab/one", "high"}, seatTier{"lab/one", "no such level"}, seatTier{}},
	} {
		if got := tc.now.switchedFrom(tc.engine, tc.launched); got != tc.want {
			t.Errorf("%s launched on %+v, now on %+v: switched to %+v, want %+v",
				tc.engine, tc.launched, tc.now, got, tc.want)
		}
	}
}

func TestCurrentTierReadsEachEnginesOwnRecord(t *testing.T) {
	const session = "019f0000-0000-7000-8000-000000000004"
	root := t.TempDir()
	runtime := pfmconfig.Runtime{Paths: paths.Values{
		SIDDir: filepath.Join(root, "sid"), Roots: map[pfmengine.ID][]string{pfmengine.OpenCode: {root}},
	}}
	codexHome, ompHome := filepath.Join(root, "codex"), filepath.Join(root, "omp")
	read := func(engine pfmengine.ID) (seatTier, error) {
		return currentTier(t.Context(), runtime, fleetdb.Seat{Engine: string(engine), SessionID: session},
			[]string{"CODEX_HOME=" + codexHome, "PI_CODING_AGENT_DIR=" + ompHome})
	}
	engines := []pfmengine.ID{pfmengine.Claude, pfmengine.Codex, pfmengine.OpenCode, pfmengine.OMP}
	for _, engine := range engines {
		if got, err := read(engine); err != nil || got != (seatTier{}) {
			t.Fatalf("%s chat nobody recorded: %+v, %v; want the zero tier", engine, got, err)
		}
	}
	if err := sessiontier.WriteRecord(
		runtime.Paths.SIDDir,
		session,
		sessiontier.Record{Model: "claude-now", Level: "low"},
	); err != nil {
		t.Fatal(err)
	}
	rollout := filepath.Join(codexHome, "sessions", "2030", "01", "02", "rollout-2030-01-02T03-04-05-"+session+".jsonl")
	if err := os.MkdirAll(filepath.Dir(rollout), 0o700); err != nil {
		t.Fatal(err)
	}
	turn := `{"type":"turn_context","payload":{"model":"gpt-now","effort":"high"}}` + "\n"
	if err := os.WriteFile(rollout, []byte(turn), 0o600); err != nil {
		t.Fatal(err)
	}
	saved := filepath.Join(ompHome, "sessions", "-fixture", "2030-01-02T03-04-05-006Z_"+session+".jsonl")
	if err := os.MkdirAll(filepath.Dir(saved), 0o700); err != nil {
		t.Fatal(err)
	}
	entries := `{"type":"session","id":"` + session + `","cwd":"/fixture"}` + "\n" +
		`{"type":"model_change","id":"1","parentId":null,"model":"lab/chosen"}` + "\n" +
		`{"type":"thinking_level_change","id":"2","parentId":"1","thinkingLevel":"high","configured":"auto"}` + "\n"
	if err := os.WriteFile(saved, []byte(entries), 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := sqlitedb.OpenStore(t.Context(), index.OpenCodeStorePath(root))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()
	if _, err := db.Exec(
		`CREATE TABLE session(id TEXT,parent_id TEXT,title TEXT,directory TEXT,time_created INT,time_updated INT);
CREATE TABLE message(id TEXT,session_id TEXT,time_created INT,time_updated INT,data TEXT);
CREATE TABLE part(id TEXT,message_id TEXT,session_id TEXT,time_created INT,time_updated INT,data TEXT);
INSERT INTO session VALUES('` + session + `',NULL,'chat','/work',1,1);
INSERT INTO message VALUES('m1','` + session + `',1,1,'{"role":"user","model":{"providerID":"lab","modelID":"old"}}');
INSERT INTO message VALUES('m2','` + session + `',2,2,'{"role":"user","model":{"providerID":"lab","modelID":"now","variant":"max"}}');
INSERT INTO message VALUES('m3','` + session + `',3,3,'{"role":"assistant","modelID":"now"}');`,
	); err != nil {
		t.Fatal(err)
	}
	for at, want := range []seatTier{{"claude-now", "low"}, {"gpt-now", "high"}, {"lab/now", "max"}, {"lab/chosen", "auto"}} {
		if got, err := read(engines[at]); err != nil || got != want {
			t.Errorf("%s chat runs on %+v, %v; want %+v", engines[at], got, err, want)
		}
	}
	if err := os.WriteFile(sessiontier.RecordPath(runtime.Paths.SIDDir, session), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := read(pfmengine.Claude); err == nil {
		t.Error("a record that cannot be read is an error, never an unknown tier")
	}
}
