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
	codexArgs := []string{"--no-daemon", "--full-auto"}
	openCodeArgs := []string{"--model", "custom", "/work/project"}
	openCodeResume := []string{"--model", "custom", "--session", id, "/work/project"}
	for _, tc := range []struct {
		engine   pfmengine.ID
		args     []string
		prompted bool
		where    string // "seat home": the rollout under the recipe's CODEX_HOME alone; "no store": none seeded
		want     []string
	}{
		{pfmengine.Codex, codexArgs, false, "", codexArgs},
		{pfmengine.Codex, codexArgs, true, "", append(slices.Clone(codexArgs), "resume", id)},
		{pfmengine.Codex, codexArgs, true, "seat home", append(slices.Clone(codexArgs), "resume", id)},
		{pfmengine.OpenCode, openCodeArgs, false, "", openCodeArgs},
		{pfmengine.OpenCode, openCodeArgs, true, "", openCodeResume},
		{pfmengine.OpenCode, openCodeArgs, true, "no store", openCodeResume},
	} {
		t.Run(fmt.Sprintf("%s prompted=%t %s", tc.engine, tc.prompted, tc.where), func(t *testing.T) {
			root, home := t.TempDir(), t.TempDir()
			runtime := config.Runtime{Paths: paths.Values{Roots: map[pfmengine.ID][]string{tc.engine: {root}}}}
			var env []string
			if tc.where == "seat home" {
				env = []string{"CODEX_HOME=" + home}
			} else {
				home = root
			}
			switch {
			case tc.where == "no store":
			case tc.engine == pfmengine.Codex && tc.prompted:
				dir := filepath.Join(home, "sessions", "2030", "01", "02")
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
				context.Background(), runtime,
				fleetdb.SeatRun{Binary: "custom", CWD: "/work/project", Args: tc.args, Env: env},
				fleetdb.Seat{Engine: string(tc.engine), SessionID: id}, io.Discard,
			)
			if err != nil || fresh == tc.prompted || !slices.Equal(run.Args, tc.want) {
				t.Fatalf("args=%q fresh=%t err=%v, want %q fresh=%t", run.Args, fresh, err, tc.want, !tc.prompted)
			}
		})
	}
}
