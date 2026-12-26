package heal

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/rezzminator/professor/pfm/internal/obs"
)

// One heal of one wedged thread writes a comp=db record under kind=codex for
// every foreign statement (never the bound thread id), and walks the state
// door scanned, planned, repaired, done, plus present to deleted.
func TestRunRecordsItsStatementsAndTransitions(t *testing.T) {
	jail := newCodexJail(t)
	jail.thread(healthyID, records(0, 1, 2), 1, 0, 1)
	jail.wedge(wedgedID)
	runner := jail.runner(stamped)

	ctx, recorder := obs.Test(t)
	if _, err := runner.Run(ctx, Options{Apply: true}); err != nil {
		t.Fatalf("Run(--apply) error = %v", err)
	}

	counts := map[string]int{}
	var path []string
	deleted := false
	for _, record := range recorder.Records() {
		switch record.Message {
		case "db.statement":
			kind, _ := record.Field("kind")
			comp, _ := record.Field(obs.FieldComp)
			if _, timed := record.Field(obs.FieldDur); kind != "codex" || comp != "db" || !timed {
				t.Fatalf("statement record = %v, want kind codex, comp db, dur_ms", record.Fields)
			}
			op, _ := record.Field("op")
			table, _ := record.Field("table")
			counts[op.(string)+" "+table.(string)]++
		case "state.transition":
			if kind, _ := record.Field("kind"); kind != "heal" {
				continue
			}
			if comp, _ := record.Field(obs.FieldComp); comp != "state" {
				t.Fatalf("comp = %v, want state", comp)
			}
			prior, _ := record.Field("prior")
			next, _ := record.Field("next")
			if prior == "present" && next == "deleted" {
				deleted = true
				continue
			}
			path = append(path, next.(string))
		}
	}
	for _, want := range []string{
		"select thread_history_projection_state",
		"select threads",
		"delete thread_history_projection_state",
		"delete thread_items",
		"delete thread_turns",
	} {
		if counts[want] == 0 {
			t.Fatalf("no record for %q; saw %v in %s", want, counts, recorder.Raw())
		}
	}
	if got := strings.Join(path, ","); got != "scanned,planned,repaired,done" || !deleted {
		t.Fatalf("state path = %s, present->deleted %t: %s", got, deleted, recorder.Raw())
	}
	if strings.Contains(recorder.Raw(), wedgedID) {
		t.Fatalf("a bound thread id reached the file: %s", recorder.Raw())
	}
}

func TestHealLeavesUnknownWriterLocksUntouched(t *testing.T) {
	for _, failure := range []string{"lock directory is a file", "lock is a symlink loop"} {
		t.Run(failure, func(t *testing.T) {
			jail := newCodexJail(t)
			jail.wedge(wedgedID)
			locks := filepath.Join(jail.root, "thread-writer-locks")
			if failure == "lock directory is a file" {
				writeFile(t, locks, "not a directory")
			} else {
				must(t, os.MkdirAll(locks, 0o700))
				must(t, os.Symlink(wedgedID+".lock", filepath.Join(locks, wedgedID+".lock")))
			}
			_, err := jail.runner(nil).Run(context.Background(), Options{Apply: true})
			if err == nil || !strings.Contains(err.Error(), "lock") {
				t.Errorf("unknown lock looked safe: Run error=%v", err)
			}
			if rows := jail.projectionRows(wedgedID); rows != 3 {
				t.Errorf("unknown writer lock allowed deletion: rows=%d", rows)
			}
		})
	}
}

func TestHealHoldsWriterLockThroughBackupAndDelete(t *testing.T) {
	for _, existing := range []bool{false, true} {
		t.Run(strconv.FormatBool(existing), func(t *testing.T) {
			jail := newCodexJail(t)
			jail.wedge(wedgedID)
			locks := filepath.Join(jail.root, "thread-writer-locks")
			must(t, os.MkdirAll(locks, 0o700))
			path := filepath.Join(locks, wedgedID+".lock")
			if existing {
				writeFile(t, path, "")
			}
			probed := false
			runner := jail.runner(func() time.Time {
				probed = true
				err := unix.Flock(int(openLock(t, filepath.Join(locks, ".coordination.lock")).Fd()),
					unix.LOCK_EX|unix.LOCK_NB)
				if !errors.Is(err, unix.EWOULDBLOCK) {
					t.Errorf("provider could recreate the writer inode during heal: coordination lock = %v", err)
				}
				err = unix.Flock(int(openLock(t, path).Fd()), unix.LOCK_EX|unix.LOCK_NB)
				if !errors.Is(err, unix.EWOULDBLOCK) {
					t.Errorf("seat acquired writer lock between validation and deletion: %v", err)
				}
				return stamped()
			})
			report := jail.run(runner, Options{Apply: true})
			if !probed || len(report.Healed) != 1 || jail.projectionRows(wedgedID) != 0 {
				t.Fatalf("repair did not commit: %+v", report)
			}
			if err := unix.Flock(int(openLock(t, path).Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
				t.Fatalf("heal leaked writer lock after commit: %v", err)
			}
		})
	}
}

func TestThreadWarnsOnRepairFailureWithoutBlockingResume(t *testing.T) {
	const (
		check = "pfm: warning: cannot check " + wedgedID + " before resume: "
		after = " — continuing resume"
	)
	for _, tt := range []struct {
		name  string
		setup func(jail *codexJail) string // returns the Codex home
		want  string
	}{
		{
			"missing home", func(jail *codexJail) string { return filepath.Join(jail.root, "nowhere") },
			check + "no Codex home at {root}/nowhere" + after,
		},
		{"find stores", func(jail *codexJail) string {
			home := filepath.Join(jail.root, "invalid-home")
			writeFile(jail.t, home, "")
			return home
		}, check + `read Codex home "{root}/invalid-home": open {root}/invalid-home: not a directory` + after},
		{"read projection", func(jail *codexJail) string {
			writeFile(jail.t, jail.stores.State, "not sqlite")
			return jail.root
		}, "pfm: warning: cannot heal " + wedgedID + ` before resume: open "{root}/state_2.sqlite" read-only: ` +
			"sqlite database {root}/state_2.sqlite is a file this test process did not write; " +
			"a test that needs SQLite's own file calls testjail.DatabaseFiles" + after},
	} {
		t.Run(tt.name, func(t *testing.T) {
			jail := newCodexJail(t)
			message := Thread(context.Background(), tt.setup(jail), wedgedID)
			if got := strings.ReplaceAll(message, jail.root, "{root}"); got != tt.want {
				t.Fatalf("Thread = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestHealReportsTheProtectedRevalidation(t *testing.T) {
	jail := newCodexJail(t)
	jail.wedge(wedgedID)
	runner := jail.runner(func() time.Time {
		// The clock read at the protected backup boundary plays a producer change.
		content, err := os.ReadFile(jail.rollout(wedgedID))
		must(t, err)
		writeFile(t, jail.rollout(wedgedID), strings.Replace(string(content), `"ordinal":2`, `"ordinal":4`, 1))
		return stamped()
	})
	report := jail.run(runner, Options{Thread: wedgedID})
	if len(report.Threads) != 1 || report.Threads[0].Verdict != VerdictNoncanonical ||
		report.Totals[VerdictNoncanonical] != 1 || len(report.LeftAlone) != 1 ||
		len(report.Healed) != 0 || jail.projectionRows(wedgedID) != 3 {
		t.Fatalf("protected revalidation lost its refusal/report: %+v", report)
	}
}
