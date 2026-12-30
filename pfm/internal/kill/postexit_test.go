package kill

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/index"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/store"
)

// A kill row hides a chat that lists. Once the finisher has seen the pane go
// and refreshed the index, a chat no transcript, rollout or OpenCode session
// holds lists nowhere, so its kill row hides nothing and is dropped; a chat the
// index holds keeps its kill, and a refresh that failed, whole or in part,
// keeps it too: absence is never read off a lookup that did not finish.
func TestFinisherSettlesTheKillRowByWhatThePostExitIndexHolds(t *testing.T) {
	const id = "66666666-6666-4666-8666-666666666666"
	const partialWarning = "kill: post-exit index refreshed partially"
	dropped := "pfm internal kill-exit " + id +
		": no transcript, rollout, OpenCode or omp session holds this chat, so its kill row hides nothing; dropped it"
	transcript := func(ctx context.Context, database *store.Store) error {
		return database.UpsertTranscript(ctx, store.Transcript{UUID: id, Path: "/jail/" + id + ".jsonl"})
	}
	rollout := func(ctx context.Context, database *store.Store) error {
		return database.UpsertRollout(ctx, store.Rollout{ID: id, Path: "/jail/rollout-" + id + ".jsonl"})
	}
	session := func(ctx context.Context, database *store.Store) error {
		return database.ReplaceOpenCodeSessions(ctx, []store.OpenCodeSession{{ID: id}})
	}
	nativeSeat := func(ctx context.Context, database *store.Store) error {
		return database.Shared().PutSeat(ctx, fleetdb.Seat{
			SeatID: "seat-native", SessionID: id, Engine: string(pfmengine.OpenCode),
			Backend: herdrBackend, HerdrSocket: "/jail/herdr.sock", HerdrPane: "w1:p1", State: "lost",
		})
	}
	rows := []struct {
		name       string
		engine     pfmengine.ID
		indexed    func(context.Context, *store.Store) error
		seat       func(context.Context, *store.Store) error
		refreshErr error
		wantKilled bool
		wantErr    string
		wantWarn   string
	}{
		{
			name:       "claude chat with a transcript keeps its kill",
			engine:     pfmengine.Claude,
			indexed:    transcript,
			wantKilled: true,
		},
		{
			name:   "claude chat with nothing on disk loses its kill",
			engine: pfmengine.Claude,
		},
		{
			name:       "codex chat with a rollout keeps its kill",
			engine:     pfmengine.Codex,
			indexed:    rollout,
			wantKilled: true,
		},
		{
			name:   "codex chat with nothing on disk loses its kill",
			engine: pfmengine.Codex,
		},
		{
			name:       "opencode chat with a session keeps its kill",
			engine:     pfmengine.OpenCode,
			indexed:    session,
			wantKilled: true,
		},
		{
			name:   "opencode chat with nothing on disk loses its kill",
			engine: pfmengine.OpenCode,
		},
		{
			name:       "a native seat row still standing keeps the kill",
			engine:     pfmengine.OpenCode,
			seat:       nativeSeat,
			wantKilled: true,
		},
		{
			name:       "a partial refresh keeps the kill",
			engine:     pfmengine.Claude,
			refreshErr: &index.PartialError{Failures: []error{errors.New("index engine cx: boom")}},
			wantKilled: true,
			wantWarn:   "index engine cx: boom",
		},
		{
			name:       "a failed refresh keeps the kill",
			engine:     pfmengine.Claude,
			refreshErr: errors.New("disk gone"),
			wantKilled: true,
			wantErr:    "refresh post-exit index: disk gone",
		},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			jail := newKillJail(t)
			database := jail.open(t)
			ctx, recorder := obs.Test(t)
			if err := database.Kill(ctx, store.Killed{ID: id, Engine: row.engine, KilledAt: 100}); err != nil {
				t.Fatal(err)
			}
			if row.seat != nil {
				if err := row.seat(ctx, database); err != nil {
					t.Fatal(err)
				}
			}
			var log bytes.Buffer
			tmux := &fakeTmux{existsFor: 1}
			finisher, err := NewFinisher(database, Dependencies{
				Clock:  newFinisherStepClock(),
				Paths:  jail.resolved(),
				Tmux:   tmux,
				Screen: tmux,
				Refresher: refreshFunc(func(ctx context.Context) error {
					if row.indexed != nil {
						if err := row.indexed(ctx, database); err != nil {
							return err
						}
					}
					return row.refreshErr
				}),
				Delay:        time.Millisecond,
				PollEvery:    time.Millisecond,
				PollAttempts: 2,
				Log:          &log,
				Now:          func() time.Time { return time.Unix(300, 0) },
			})
			if err != nil {
				t.Fatal(err)
			}
			socketName := "cc-600-1-1"
			runErr := finisher.Run(ctx, ExitArgs{
				Engine:     row.engine,
				ID:         id,
				SocketPath: filepath.Join(jail.tmuxDir, socketName),
				SocketName: socketName,
				PaneID:     "%9",
			})
			gotErr := ""
			if runErr != nil {
				gotErr = runErr.Error()
			}
			if gotErr != row.wantErr {
				t.Fatalf("Run() error = %q, want %q", gotErr, row.wantErr)
			}
			if !slices.Equal(tmux.killedPanes, []string{socketName + "\t%9"}) {
				t.Fatalf("killed panes = %q, want the chat's pane closed", tmux.killedPanes)
			}
			killed, found, err := database.Killed(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if found != row.wantKilled {
				t.Fatalf("Killed(%s) found = %t (%#v), want %t; log:\n%s",
					id, found, killed, row.wantKilled, log.String())
			}
			if row.wantKilled {
				// The engine is derived from the index row claiming the id, so a
				// kill no row claims reads with none.
				var engine pfmengine.ID
				if row.indexed != nil {
					engine = row.engine
				}
				assertKilled(t, database, id, engine, 100)
			}
			lines := strings.Split(strings.TrimSuffix(log.String(), "\n"), "\n")
			if slices.Contains(lines, dropped) == row.wantKilled {
				t.Fatalf(
					"finisher log names the drop = %t, want %t; log:\n%s",
					row.wantKilled,
					!row.wantKilled,
					log.String(),
				)
			}
			var warned any
			for _, record := range recorder.Records() {
				if record.Message == partialWarning {
					warned, _ = record.Field(obs.FieldErr)
				}
			}
			if row.wantWarn == "" && warned != nil || row.wantWarn != "" && warned != row.wantWarn {
				t.Fatalf("partial-refresh warning = %v, want %q", warned, row.wantWarn)
			}
		})
	}
}

func TestFinisherRefreshesTheResolvedEngineRoots(t *testing.T) {
	jail := newKillJail(t)
	database := jail.open(t)

	claudeRoot := filepath.Join(jail.home, ".claude", "projects")
	openCodeRoot := filepath.Join(jail.home, ".local", "share", "opencode")
	finisher, err := NewFinisher(database, Dependencies{Clock: newFinisherStepClock(), Paths: paths.Values{
		Home:   jail.home,
		SIDDir: jail.sidDir,
		Roots: map[pfmengine.ID][]string{
			pfmengine.Claude:   {claudeRoot},
			pfmengine.Codex:    {jail.codexHome},
			pfmengine.OpenCode: {openCodeRoot},
		},
		TmuxDir: jail.tmuxDir,
	}})
	if err != nil {
		t.Fatal(err)
	}
	refresher, ok := finisher.refresher.(indexRefresher)
	if !ok {
		t.Fatalf("refresher = %T, want indexRefresher", finisher.refresher)
	}
	want := []string{claudeRoot}
	if !reflect.DeepEqual(refresher.claudeRoots, want) {
		t.Fatalf("Claude roots = %q, want resolved roots %q", refresher.claudeRoots, want)
	}
	if want := []string{openCodeRoot}; !reflect.DeepEqual(refresher.openCodeRoots, want) {
		t.Fatalf("OpenCode roots = %q, want resolved roots %q", refresher.openCodeRoots, want)
	}
}
