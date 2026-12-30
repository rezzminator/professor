package config

import (
	"fmt"
	"path/filepath"
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

func TestRosterHomeIsTheAccountsOwn(t *testing.T) {
	home := t.TempDir()
	loggedOut, loggedIn := filepath.Join(home, "out"), filepath.Join(home, "in")
	writeFile(t, filepath.Join(loggedIn, "auth.json"), `{"OPENAI_API_KEY":"k"}`)
	roster := Config{
		Accounts:      []Account{{ID: 2, ConfigDir: "/cc/2"}},
		CodexAccounts: []CodexAccount{{ID: 1, Home: loggedIn}, {ID: 2, Home: loggedOut}},
		OMPAccounts:   []OMPAccount{{ID: 1, Home: "/omp/agent"}},
	}
	for _, row := range []struct {
		name    string
		config  Config
		engine  pfmengine.ID
		account int
		want    string
		wantErr string
	}{
		{"claude", roster, pfmengine.Claude, 2, "/cc/2", ""},
		{"claude outside the roster", roster, pfmengine.Claude, 3, "", "requested Claude account 3 is not in the configured roster"},
		{"claude with no roster", Config{}, pfmengine.Claude, 1, "", "no Claude accounts configured"},
		{"codex", roster, pfmengine.Codex, 1, loggedIn, ""},
		{"codex logged out", roster, pfmengine.Codex, 2, "", "Codex account 2: " + fmt.Sprint(CodexLoginError(loggedOut))},
		{"codex outside the roster", roster, pfmengine.Codex, 9, "", "requested Codex account 9 is not in the configured roster"},
		{"codex with no roster", Config{}, pfmengine.Codex, 1, "", "no Codex accounts configured"},
		{"omp", roster, pfmengine.OMP, 1, "/omp/agent", ""},
		{"omp outside the roster", roster, pfmengine.OMP, 2, "", "requested omp account 2 is not in the configured roster"},
		{"omp with no roster", Config{}, pfmengine.OMP, 1, "", "no omp accounts configured"},
		{"opencode", roster, pfmengine.OpenCode, 1, "", "ox has no account roster"},
	} {
		got, err := row.config.RosterHome(row.engine, row.account)
		if gotErr := errText(err); got != row.want || gotErr != row.wantErr {
			t.Errorf("%s: RosterHome = %q, %q; want %q, %q", row.name, got, errText(err), row.want, row.wantErr)
		}
	}
}
