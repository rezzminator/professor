package ui

import (
	"errors"
	"reflect"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/rezzminator/professor/pfm/internal/compose"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// TestKillKeyRefusesALabelKilledRow pins the one place the two kill kinds must
// not be confused: a "_KILL…" chat is held out of the list by its LABEL, so an
// unkill written from the picker would delete a store row that is not holding
// it down and the chat would stay killed anyway. The key does nothing instead.
func TestKillKeyRefusesALabelKilledRow(t *testing.T) {
	snapshot := Snapshot{
		View:           compose.KilledView,
		KilledCount:    1,
		PrimaryAccount: 1,
		NowNS:          fixtureNowNS,
		Width:          120,
		Height:         17,
		Rows: []compose.Row{{
			Kind:        compose.ResumeClaude,
			ID:          "33333333-3333-4333-8333-333333333333",
			Name:        "_KILL headless worker",
			Project:     "alpha",
			CWD:         "/work/alpha",
			Size:        1024,
			PromptCount: 4,
			ActivityNS:  fixtureNowNS,
			Account:     1,
			Killed:      true,
			NameKilled:  true,
		}},
	}

	model := NewModel(snapshot)
	model, _ = applyKey(t, model, controlKey('x'))
	result := model.Result()
	if len(result.KillChanges) != 0 {
		t.Fatalf("kill key wrote a change for a label-killed row: %#v", result.KillChanges)
	}
	if !model.rows[0].Killed || !model.rows[0].NameKilled {
		t.Fatalf("label-killed row was flipped in the model: %#v", model.rows[0])
	}
}

// TestKillKeyRefusesTheUpdateCheckFailureRow: the failure row is a notice
// carried from the update-check marker, not a chat — a kill keyed by its
// synthetic id would write a ledger entry that holds nothing down.
func TestKillKeyRefusesTheUpdateCheckFailureRow(t *testing.T) {
	snapshot := Snapshot{
		View:           compose.DefaultView,
		PrimaryAccount: 1,
		NowNS:          fixtureNowNS,
		Width:          120,
		Height:         17,
		Rows: []compose.Row{{
			Kind:    compose.ProfessorUpdateFailed,
			ID:      "pfm-update-check-failed-2026-01-02T03:04:05Z",
			Name:    "failing since 2026-01-02 03:04 (network): 503",
			Project: ".professor",
			CWD:     testjail.Place("/home/test/.professor"),
		}},
	}

	model := NewModel(snapshot)
	model, _ = applyKey(t, model, controlKey('x'))
	if changes := model.Result().KillChanges; len(changes) != 0 {
		t.Fatalf("kill key wrote a change for the update-check failure row: %#v", changes)
	}
	if want := "⌃X refused — the update-check failure row is a notice, not a chat"; model.killStatus != want {
		t.Fatalf("killStatus = %q, want %q", model.killStatus, want)
	}
}

// TestControlXAlwaysLeavesAReceipt is the no-silent-keystroke contract: every
// ⌃X ends with killStatus naming what landed or why it was refused. A swallowed
// ⌃X looks identical to a kill that landed, and the row's return on the next
// open then reads as the store losing the order.
func TestControlXAlwaysLeavesAReceipt(t *testing.T) {
	// received is what the applier saw during the current case.
	var received []KillChange
	recordKill := func(change KillChange) error {
		received = append(received, change)
		return nil
	}
	const bootSocket = "cc-1800000004-45-10"
	boot := func(socket, pane, backend string) func(*Snapshot) {
		return func(snapshot *Snapshot) {
			snapshot.Rows[1].Kind = compose.Booting
			snapshot.Rows[1].Name = "boot-probe"
			snapshot.Rows[1].ID = socket
			snapshot.Rows[1].Socket = socket
			snapshot.Rows[1].PaneID = pane
			snapshot.Rows[1].Backend = backend
			snapshot.ApplyKill = recordKill
		}
	}
	isBooting := func(row compose.Row) bool { return row.Kind == compose.Booting }
	listedBooting := func(model Model) int {
		count := 0
		for _, index := range model.filtered {
			if isBooting(model.rows[index]) {
				count++
			}
		}
		return count
	}
	cases := []struct {
		name    string
		mutate  func(*Snapshot)
		receipt string
		// seek moves the cursor to the first row matching it — for rows whose
		// mutation erases the id the cursor-follow would otherwise target.
		seek func(compose.Row) bool
		// verify checks what the keystroke left behind, given the snapshot
		// the picker opened with.
		verify func(*testing.T, Model, Snapshot)
	}{
		{
			name:    "booting row with a pane is ended by address alone",
			mutate:  boot(bootSocket, "%0", ""),
			seek:    isBooting,
			receipt: "ended — boot-probe",
			verify: func(t *testing.T, model Model, snapshot Snapshot) {
				want := []KillChange{{
					Engine: pfmengine.Claude, Killed: true,
					Socket: bootSocket, PaneID: "%0", Live: true, Name: "boot-probe",
				}}
				if !reflect.DeepEqual(received, want) {
					t.Fatalf("applier received %+v, want %+v", received, want)
				}
				if model.killedCount != 1 {
					t.Fatalf("hidden count = %d, want the fixture's 1 unchanged", model.killedCount)
				}
				if kills := model.Result().KillChanges; len(kills) != 0 {
					t.Fatalf("hidden-state receipt = %+v, want none: ending hides nothing", kills)
				}
				if got := listedBooting(model); got != 0 {
					t.Fatalf("ended booting rows still listed = %d, want 0", got)
				}
				// The pane takes seconds to close: a rescan still reports it.
				model.applyRefresh(snapshot)
				if got := listedBooting(model); got != 0 {
					t.Fatalf("after a rescan reporting %s, booting rows listed = %d, want 0", bootSocket, got)
				}
				if model.killedCount != 1 {
					t.Fatalf("hidden count after rescan = %d, want 1", model.killedCount)
				}
			},
		},
		{
			name:    "booting row without a pane is refused",
			mutate:  boot(bootSocket, "", ""),
			seek:    isBooting,
			receipt: "⌃X refused — boot-probe is still booting and has no pane to close yet",
		},
		{
			name:    "booting row without a socket is refused",
			mutate:  boot("", "%0", ""),
			seek:    isBooting,
			receipt: "⌃X refused — boot-probe is still booting and has no pane to close yet",
		},
		{
			name:    "herdr booting error row is refused",
			mutate:  boot("/fixture/herdr.sock", "w1:p1", "herdr"),
			seek:    isBooting,
			receipt: "⌃X refused — boot-probe is still booting and has no pane to close yet",
		},
		{
			name: "failed end names the chat and keeps the row",
			mutate: func(snapshot *Snapshot) {
				boot(bootSocket, "%0", "")(snapshot)
				snapshot.ApplyKill = func(KillChange) error { return errors.New("tmux is gone") }
			},
			seek:    isBooting,
			receipt: "⌃X failed — boot-probe: tmux is gone",
			verify: func(t *testing.T, model Model, _ Snapshot) {
				if got := listedBooting(model); got != 1 {
					t.Fatalf("booting rows listed after a failed end = %d, want 1", got)
				}
			},
		},
		{
			// The Kind arm matches before the empty-ID arm, so the cursor can
			// still follow the fixture id while the refusal under test fires.
			name: "split live window is refused",
			mutate: func(snapshot *Snapshot) {
				snapshot.Rows[1].Kind = compose.LiveSplit
			},
			receipt: "⌃X refused — split live window; kill its chats individually",
		},
		{
			name: "label-killed row is refused",
			mutate: func(snapshot *Snapshot) {
				snapshot.Rows[1].NameKilled = true
			},
			receipt: "⌃X refused — killed by its _KILL label; rename it to unkill",
		},
		{
			name: "identityless row is refused",
			mutate: func(snapshot *Snapshot) {
				snapshot.Rows[1].ID = ""
				snapshot.Rows[1].Kind = compose.NewClaude
			},
			receipt: "⌃X refused — RR is not a chat yet",
			seek: func(row compose.Row) bool {
				return row.ID == "" && row.Kind == compose.NewClaude
			},
		},
		{
			name: "nil applier refuses instead of painting a cosmetic kill",
			mutate: func(snapshot *Snapshot) {
				snapshot.ApplyKill = nil
			},
			receipt: "⌃X refused — this picker cannot write kills",
		},
		{
			name: "failed store write names the chat and the error",
			mutate: func(snapshot *Snapshot) {
				snapshot.ApplyKill = func(KillChange) error {
					return errors.New("store is sealed")
				}
			},
			receipt: "⌃X failed — RR: store is sealed",
		},
		{
			name:    "landed kill prints its receipt",
			mutate:  func(_ *Snapshot) {},
			receipt: "hidden — RR",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			received = nil
			snapshot := fixtureSnapshot(120)
			snapshot.InitialCursorID = snapshot.Rows[1].ID
			testCase.mutate(&snapshot)
			model := NewModel(snapshot)
			if testCase.seek != nil {
				for step := 0; step < len(model.filtered); step++ {
					if testCase.seek(model.rows[model.filtered[model.cursor]]) {
						break
					}
					model, _ = applyKey(t, model, specialKey(tea.KeyDown))
				}
				if !testCase.seek(model.rows[model.filtered[model.cursor]]) {
					t.Fatal("seek never reached the row under test")
				}
			}
			model, _ = applyKey(t, model, controlKey('x'))
			if model.killStatus != testCase.receipt {
				t.Fatalf("receipt = %q, want %q", model.killStatus, testCase.receipt)
			}
			if testCase.verify != nil {
				testCase.verify(t, model, snapshot)
			}
		})
	}
}
