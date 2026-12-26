package obs

import (
	"errors"
	"log/slog"
	"testing"
)

// One comp=state record per transition: INFO when it completed, ERROR with err
// when it failed.
func TestTransitionRecordsPriorNextCauseAndResult(t *testing.T) {
	ctx, recorder := Test(t)
	Transition(ctx, "reload", "locked", "idle", "caller turn ended")(nil)
	Transition(ctx, "kill", "live", "killed", "operator --self")(errors.New("pane already gone"))
	held := records(t, recorder, 2)
	wantRecord(t, held[0], "state.transition", slog.LevelInfo, fields{
		FieldComp: "state", "kind": "reload", "prior": "locked", "next": "idle",
		"cause": "caller turn ended", FieldDur: logged,
	})
	wantRecord(t, held[1], "state.transition", slog.LevelError,
		fields{FieldErr: "pane already gone", "next": "killed"})
}

// Every Reach is one transition from the state before it, End closes the last
// as done or failed, and a credential handed over as a cause never lands.
func TestTrailWalksACoordinatorsStates(t *testing.T) {
	ctx, recorder := Test(t)
	trail := NewTrail(ctx, "reload", "requested")
	trail.Reach("locked", "pane mutex held")
	trail.Reach("exit-typed", "/exit sent")
	trail.End(nil)
	failing := NewTrail(ctx, "call", "resolved")
	failing.Reach("typed", "bearer sk-PLANTED prompt body")
	failing.End(errors.New("pane in copy-mode"))
	steps := [][2]string{
		{"requested", "locked"},
		{"locked", "exit-typed"},
		{"exit-typed", "done"},
		{"resolved", "typed"},
		{"typed", "failed"},
	}
	held := records(t, recorder, len(steps))
	for index, step := range steps {
		wantFields(t, held[index], fields{"prior": step[0], "next": step[1], FieldDur: logged})
	}
	wantFields(t, held[0], fields{"kind": "reload"})
	wantRecord(t, held[2], "state.transition", slog.LevelInfo, nil)
	wantRecord(t, held[4], "state.transition", slog.LevelError, fields{FieldErr: "pane in copy-mode"})
	noSecrets(t, recorder.Raw(), "PLANTED")
	failing.End(nil) // a trail ended twice writes nothing more
	records(t, recorder, len(steps))
}
