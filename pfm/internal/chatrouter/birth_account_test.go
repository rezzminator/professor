package chatrouter

import (
	"testing"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

func TestBirthAccount(t *testing.T) {
	machine := pfmconfig.Config{
		Accounts:         []pfmconfig.Account{{ID: 3}, {ID: 5}},
		CodexAccounts:    []pfmconfig.CodexAccount{{ID: 6}, {ID: 7}},
		OpenCodeAccounts: []pfmconfig.OpenCodeAccount{{ID: 8}},
		OMPAccounts:      []pfmconfig.OMPAccount{{ID: 1}},
	}
	for _, test := range []struct {
		name               string
		machine            pfmconfig.Config
		engine             pfmengine.ID
		requested, primary int
		want               int
		wantErr            string
	}{
		{name: "the fleet's Claude account", machine: machine, engine: pfmengine.Claude, primary: 5, want: 5},
		{name: "one the roster lacks", machine: machine, engine: pfmengine.Claude, primary: 9, want: 3},
		{name: "a requested one", machine: machine, engine: pfmengine.Claude, requested: 3, primary: 5, want: 3},
		{
			name: "a Claude account outside the roster", machine: machine, engine: pfmengine.Claude,
			requested: 9, primary: 5,
			wantErr: "requested Claude account 9 is not in the configured roster",
		},
		{
			name: "no Claude account", engine: pfmengine.Claude, primary: 1,
			wantErr: "requested Claude account 1 is not in the configured roster",
		},
		{name: "Codex's first", machine: machine, engine: pfmengine.Codex, primary: 5, want: 6},
		{
			name: "no Codex account", engine: pfmengine.Codex, primary: 5,
			wantErr: "requested Codex account 0 is not in the configured roster",
		},
		{name: "OpenCode's", machine: machine, engine: pfmengine.OpenCode, primary: 5, want: 8},
		{
			name: "an OpenCode account outside the roster", machine: machine, engine: pfmengine.OpenCode, requested: 9,
			wantErr: "OpenCode account 9 is not in the configured roster",
		},
		{name: "omp's, whatever Claude's", machine: machine, engine: pfmengine.OMP, primary: 5, want: 1},
		{
			name: "an omp account outside the roster", machine: machine, engine: pfmengine.OMP, requested: 5,
			wantErr: "requested omp account 5 is not in the configured roster",
		},
	} {
		got, err := BirthAccount(test.machine, test.engine, test.requested, test.primary)
		if got != test.want || errText(err) != test.wantErr {
			t.Errorf("%s: %d, %q; want %d, %q", test.name, got, errText(err), test.want, test.wantErr)
		}
	}
}
