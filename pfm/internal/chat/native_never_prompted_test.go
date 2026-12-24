package chat

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/index"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/sqlitedb"
)

// A Codex or OpenCode chat opened and never prompted holds only a provisional
// session id (its engine reports the real one at the first turn), so a resume
// of it names no conversation: it starts again, a prompted chat still resumes,
// its rollout found under the seat's own CODEX_HOME too; with no OpenCode store
// to read, nothing proves the chat unprompted, so it resumes.
func TestNativeLaunchStartsAnEngineChatNeverPromptedFresh(t *testing.T) {
	const id = "019f0000-0000-7000-8000-000000000001"
	codexArgs := []string{"--no-daemon", "--sandbox", "workspace-write"}
	openCodeModel := []string{"--model", "lab/one"}
	for _, tc := range []struct {
		engine   pfmengine.ID
		prompted bool
		where    string // "seat home": the rollout under the recipe's CODEX_HOME alone; "no store": none seeded
		want     []string
	}{
		{pfmengine.Codex, false, "", codexArgs},
		{pfmengine.Codex, true, "", append(slices.Clone(codexArgs), "resume", id)},
		{pfmengine.Codex, true, "seat home", append(slices.Clone(codexArgs), "resume", id)},
		{pfmengine.OpenCode, false, "", append([]string{"{home}"}, openCodeModel...)},
		{pfmengine.OpenCode, true, "", append([]string{"--session", id, "{home}"}, openCodeModel...)},
		{pfmengine.OpenCode, true, "no store", append([]string{"--session", id, "{home}"}, openCodeModel...)},
	} {
		t.Run(fmt.Sprintf("%s prompted=%t %s", tc.engine, tc.prompted, tc.where), func(t *testing.T) {
			root, home := t.TempDir(), t.TempDir()
			runtime := config.Runtime{
				Paths:  paths.Values{Home: home, Roots: map[pfmengine.ID][]string{tc.engine: {root}}},
				Config: currentMachine(t, home),
			}
			saved := fleetdb.SeatRun{Binary: "/fixture/stale", CWD: home}
			switch tc.engine {
			case pfmengine.Codex:
				saved.Args, saved.Env = []string{"--full-auto"}, []string{"CODEX_HOME=" + fixtureCodexHome(home)}
			case pfmengine.OpenCode:
				saved.Args, saved.Env = openCodeModel, []string{"PFM_OPENCODE_MODEL=lab/one"}
			}
			rollouts := root
			if tc.where == "seat home" {
				rollouts = fixtureCodexHome(home)
			}
			switch {
			case tc.where == "no store":
			case tc.engine == pfmengine.Codex && tc.prompted:
				dir := filepath.Join(rollouts, "sessions", "2030", "01", "02")
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
				name := "rollout-2030-01-02T03-04-05-" + id + ".jsonl"
				if err := os.WriteFile(filepath.Join(dir, name), []byte("{}\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			case tc.engine == pfmengine.OpenCode:
				db, err := sqlitedb.OpenStore(context.Background(), index.OpenCodeStorePath(root))
				if err != nil {
					t.Fatal(err)
				}
				defer func() {
					if err := db.Close(); err != nil {
						t.Error(err)
					}
				}()
				seed := `CREATE TABLE session(id TEXT,parent_id TEXT,title TEXT,directory TEXT,time_created INT,time_updated INT);` +
					`CREATE TABLE message(id TEXT,session_id TEXT,time_created INT,time_updated INT,data TEXT);` +
					`CREATE TABLE part(id TEXT,message_id TEXT,session_id TEXT,time_created INT,time_updated INT,data TEXT);` +
					`INSERT INTO session VALUES('ses_other',NULL,'other','/work',1,1);`
				if tc.prompted {
					seed += `INSERT INTO session VALUES('` + id + `',NULL,'chat','/work',1,1);`
				}
				if _, err := db.Exec(seed); err != nil {
					t.Fatal(err)
				}
			}
			run, fresh, err := nativeLaunch(
				context.Background(), runtime, saved,
				fleetdb.Seat{SeatID: "seat", Engine: string(tc.engine), SessionID: id}, io.Discard,
			)
			want := slices.Clone(tc.want)
			if at := slices.Index(want, "{home}"); at >= 0 {
				want[at] = home
			}
			if err != nil || fresh == tc.prompted || !slices.Equal(run.Args, want) {
				t.Fatalf("args=%q fresh=%t err=%v, want %q fresh=%t", run.Args, fresh, err, want, !tc.prompted)
			}
		})
	}
}
