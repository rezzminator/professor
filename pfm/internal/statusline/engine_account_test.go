package statusline

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/engineaccount"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// TestPerUserCachesFollowTheEngineAccount: with an engine account every
// per-user cache the statusline keys by uid (paced files, scan checkpoints,
// the Codex usage cache, Runtime.UID) names the launching user, from either
// side; a third uid keeps its own.
func TestPerUserCachesFollowTheEngineAccount(t *testing.T) {
	self, group := os.Getuid(), os.Getgid()
	for _, test := range []struct {
		name string
		pair *engineaccount.Pair
		uid  int
	}{
		{"setting empty", nil, self},
		{"running as the account", &engineaccount.Pair{Account: engineaccount.Account{UID: self, GID: group}, LaunchUID: self + 5}, self + 5},
		{"running as the launching user", &engineaccount.Pair{Account: engineaccount.Account{UID: self + 5, GID: group}, LaunchUID: self}, self},
		{"running as a third uid", &engineaccount.Pair{Account: engineaccount.Account{UID: self + 5, GID: group}, LaunchUID: self + 6}, self},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Cleanup(engineaccount.Use(test.pair))
			uid := strconv.Itoa(test.uid)

			cache := t.TempDir()
			gotPaced, err := Paced{CacheDir: cache}.dir()
			if want := filepath.Join(cache, pacedDir+"-"+uid); err != nil || gotPaced != want {
				t.Errorf("paced dir = %q, %v; want %q", gotPaced, err, want)
			}

			gotScans := newTranscriptScans(cache, io.Discard).dir
			if want := filepath.Join(cache, scanCheckpointDir+"-"+uid); gotScans != want {
				t.Errorf("scan checkpoint dir = %q; want %q", gotScans, want)
			}

			home := t.TempDir()
			if err := os.MkdirAll(filepath.Join(home, "tmp"), 0o700); err != nil {
				t.Fatal(err)
			}
			err = RefreshCodex(context.Background(), CodexOptions{
				Env:            &paths.MapEnv{Values: map[string]string{paths.EnvHome: home}},
				ReadRateLimits: func(context.Context) ([]byte, error) { return mustFixture(t, "gpt-app-server.jsonl"), nil },
				Now:            func() time.Time { return time.Unix(1_786_838_400, 0) },
			})
			if want := filepath.Join(home, "tmp", "cc-gpt-usage-"+uid+".json"); err != nil || !fileExists(want) {
				t.Errorf("codex usage cache %s missing after RefreshCodex: %v", want, err)
			}

			runtime, err := DefaultRuntime(pfmengine.Claude)
			if err != nil || runtime.UID != test.uid {
				t.Errorf("DefaultRuntime UID = %d, %v; want %d", runtime.UID, err, test.uid)
			}
		})
	}
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
