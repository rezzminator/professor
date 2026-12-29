package fleetdb

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

func TestLaunchForAbsentFileDoesNotCreate(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	values := paths.Values{StateDB: filepath.Join(root, "state", "pfm.db")}
	l, err := OpenLaunches(context.Background(), values)
	must(t, err)
	defer closeAndReport(t, l)
	if _, err := l.LaunchFor(context.Background(), "S"); !errors.Is(err, ErrNoLaunch) {
		t.Fatalf("miss=%v", err)
	}
	wantNoFile(t, values.StateDB)
}

// A first write in a fresh home creates the state database: a recorded launch, and a primary account.
func TestFirstWriteCreatesTheStateDatabase(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for name, write := range map[string]func(paths.Values) error{
		"RecordLaunch": func(values paths.Values) error {
			return RecordLaunch(ctx, values, Launch{SessionID: "created", Engine: pfmengine.ID("cc"), Account: 2}, 10)
		},
		"SetClaudePrimaryAccount": func(values paths.Values) error { return SetClaudePrimaryAccount(ctx, values, 1, 1) },
	} {
		home := filepath.Join(t.TempDir(), "home")
		values := paths.Values{Home: home, StateDB: paths.DefaultStateDB(home)}
		must(t, write(values))
		if _, err := os.Stat(values.StateDB); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

// MoveLaunch gives a launch to another session, of its own engine only and in place of one that stood there.
func TestMoveLaunch(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name     string
		engine   pfmengine.ID
		from, to string
		want     map[string]int // the accounts by session
	}{
		{name: "to a new session", engine: pfmengine.Codex, from: "a", to: "c", want: map[string]int{"c": 1, "b": 2}},
		{name: "to a recorded one", engine: pfmengine.Codex, from: "a", to: "b", want: map[string]int{"b": 1}},
		{name: "of another engine", engine: pfmengine.Claude, from: "a", to: "c", want: map[string]int{"a": 1, "b": 2}},
		{name: "never recorded", engine: pfmengine.Codex, from: "x", to: "c", want: map[string]int{"a": 1, "b": 2}},
		{name: "to itself", engine: pfmengine.Codex, from: "a", to: "a", want: map[string]int{"a": 1, "b": 2}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			values := paths.Values{StateDB: filepath.Join(t.TempDir(), "state", "pfm.db")}
			ctx := context.Background()
			if err := MoveLaunch(ctx, values, test.engine, test.from, test.to, 1); err != nil {
				t.Fatalf("with no state yet: %v", err)
			}
			wantNoFile(t, values.StateDB)
			for account, session := range []string{"a", "b"} {
				launch := Launch{SessionID: session, Engine: pfmengine.Codex, Account: account + 1}
				must(t, RecordLaunch(ctx, values, launch, 1))
			}
			must(t, MoveLaunch(ctx, values, test.engine, test.from, test.to, 2))
			launches, err := OpenLaunches(ctx, values)
			must(t, err)
			got := map[string]int{}
			for _, session := range []string{"a", "b", "c"} {
				launch, err := launches.LaunchFor(ctx, session)
				if err == nil {
					got[session] = launch.Account
				} else if !errors.Is(err, ErrNoLaunch) {
					must(t, err)
				}
			}
			must(t, launches.Close())
			if !maps.Equal(got, test.want) {
				t.Fatalf("accounts by session %v, want %v", got, test.want)
			}
		})
	}
}
