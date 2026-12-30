package themecmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/themesync"
)

func TestStatusColoursVerdictsOnlyOnAColourTerminal(t *testing.T) {
	report := matrix(themesync.VerdictInSync, themesync.VerdictPending, themesync.VerdictAbsent, themesync.VerdictDrift)
	want := map[string]string{
		"IN-SYNC": "\x1b[32mIN-SYNC", "PENDING": "\x1b[33mPENDING",
		"ABSENT": "\x1b[2mABSENT", "DRIFT": "\x1b[31mDRIFT",
	}
	for _, color := range []bool{true, false} {
		fake := fakeThemesync{on: true, report: report}
		var stdout, stderr bytes.Buffer
		RunVerb(context.Background(), []string{"status"}, fake.deps(color), &stdout, &stderr)
		for verdict, sequence := range want {
			if got := strings.Contains(stdout.String(), sequence); got != color {
				t.Errorf("color=%v: %q present = %v in\n%q", color, sequence, got, stdout.String())
			}
			if !strings.Contains(stdout.String(), verdict) {
				t.Errorf("color=%v: verdict %s not named in %q", color, verdict, stdout.String())
			}
		}
		if !color && stdout.String() != `pfm theme · custom:tokyo-night (Tokyo Night · neon pink) · dark · gen 7
  claude  IN-SYNC  g7    /p/IN-SYNC  d-IN-SYNC
  tmux    PENDING  g7    /p/PENDING  d-PENDING
  herdr   ABSENT   g7    /p/ABSENT  d-ABSENT
  vscode  DRIFT    g7    /p/DRIFT  d-DRIFT
OUT OF SYNC · vscode DRIFT
  herdr absent — Herdr panes keep Herdr's own colours
` {
			t.Errorf("an escape reached a plain stream: %q", stdout.String())
		}
	}
}

// TestStatusNamesWhatEachAbsentSurfaceCosts pins the ruling: an absent
// surface keeps status at exit 0, and status says what its absence costs.
func TestStatusNamesWhatEachAbsentSurfaceCosts(t *testing.T) {
	report := matrix(themesync.VerdictInSync, themesync.VerdictAbsent, themesync.VerdictAbsent, themesync.VerdictAbsent)
	fake := fakeThemesync{on: true, report: report}
	var stdout, stderr bytes.Buffer
	code := RunVerb(context.Background(), []string{"status"}, fake.deps(false), &stdout, &stderr)
	want := `pfm theme · custom:tokyo-night (Tokyo Night · neon pink) · dark · gen 7
  claude  IN-SYNC  g7    /p/IN-SYNC  d-IN-SYNC
  tmux    ABSENT   g7    /p/ABSENT  d-ABSENT
  herdr   ABSENT   g7    /p/ABSENT  d-ABSENT
  vscode  ABSENT   g7    /p/ABSENT  d-ABSENT
in sync · 1 of 4 surfaces at gen 7 · 3 absent
  tmux absent — no pfm chat is open to recolour; the next one starts in this theme
  herdr absent — Herdr panes keep Herdr's own colours
  vscode absent — VS Code keeps its own colour theme
`
	if code != 0 || stdout.String() != want {
		t.Errorf("exit=%d stdout:\n%s\nwant exit 0 and:\n%s\nstderr=%s", code, stdout.String(), want, stderr.String())
	}
}

func TestJSONPrintsTheReport(t *testing.T) {
	for _, args := range [][]string{{"status", "--json"}, {"on", "--json"}, {"sync", "--json"}, {"off", "--json"}} {
		fake := fakeThemesync{
			on:     true,
			report: matrix(themesync.VerdictInSync, themesync.VerdictDrift),
		}
		var stdout, stderr bytes.Buffer
		code := RunVerb(context.Background(), args, fake.deps(true), &stdout, &stderr)
		var got themesync.Report
		if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
			t.Fatalf("%v: stdout is not the report JSON: %v\n%s", args, err, stdout.String())
		}
		if got.Generation != 7 || len(got.Surfaces) != 2 || got.Surfaces[1].Verdict != themesync.VerdictDrift {
			t.Errorf("%v: report %+v", args, got)
		}
		if code != 1 {
			t.Errorf("%v: exit %d, want 1 on drift", args, code)
		}
	}
}

func TestStatusJSONWithTheSyncOff(t *testing.T) {
	fake := fakeThemesync{on: false}
	var stdout, stderr bytes.Buffer
	code := RunVerb(context.Background(), []string{"status", "--json"}, fake.deps(false), &stdout, &stderr)
	var got themesync.Report
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil || got.Enabled || code != 0 {
		t.Fatalf("exit %d, report %+v, err %v, stdout %s", code, got, err, stdout.String())
	}
}

func TestStatusEndsOnTheMeasuredLastFlip(t *testing.T) {
	tmux, herdr, vscode, omp, ack := 0.25, 0.5, 0.75, 1.0, 1.5
	report := matrix(themesync.VerdictSource, themesync.VerdictInSync)
	report.LastFlip = &themesync.Flip{
		At:     "2026-10-16T03:00:00.250Z",
		Source: "/h/.claude/settings.json",
		Tmux:   &tmux,
		Herdr:  &herdr,
		VSCode: &vscode,
		Omp:    &omp,
		Ack:    &ack,
	}
	fake := fakeThemesync{on: true, report: report}
	var stdout, stderr bytes.Buffer
	RunVerb(context.Background(), []string{"status"}, fake.deps(false), &stdout, &stderr)
	measured := stdout.String()
	report.LastFlip.Ack = nil
	fake = fakeThemesync{on: true, report: report}
	stdout.Reset()
	RunVerb(context.Background(), []string{"status"}, fake.deps(false), &stdout, &stderr)
	golden(t, "status_last_flip.txt", measured+"--- without an ack\n"+stdout.String())
}

func TestFlipLineDistinguishesUnmeasuredFromZero(t *testing.T) {
	for _, raw := range []string{
		`{"at":"2026-10-16T03:00:00Z","source":"settings.json","herdr":0,"vscode":0.25}`,
		`{"at":"2026-10-16T03:00:00Z","source":"settings.json","tmux":null,"herdr":0,"vscode":0.25}`,
	} {
		var flip themesync.Flip
		noErr(t, json.Unmarshal([]byte(raw), &flip))
		if got, want := flipLine(
			flip,
		), "last flip 2026-10-16T03:00:00Z settings.json: tmux unmeasured · herdr +0.00 s · vscode contract +0.25 s · omp unmeasured"; got != want {
			t.Errorf("flipLine = %q, want %q", got, want)
		}
	}
}

// The follower's launchd job runs `sync` quietly: nothing when nothing changed,
// one line per apply, and every failure on stderr and in the log, a repeated one too.
func TestQuietFollowerSync(t *testing.T) {
	changed := matrix(themesync.VerdictSource, themesync.VerdictInSync)
	changed.Changed, changed.Servers = true, 2
	drifted := matrix(themesync.VerdictSource, themesync.VerdictDrift)
	cases := []struct {
		name       string
		fake       fakeThemesync
		wantCode   int
		wantStdout string
		wantStderr string
		wantLogged string
	}{
		{name: "sync off prints nothing", fake: fakeThemesync{on: false}},
		{
			name: "nothing changed prints nothing",
			fake: fakeThemesync{
				on:     true,
				report: matrix(themesync.VerdictSource, themesync.VerdictInSync),
			},
		},
		{
			name:       "an apply prints one line",
			fake:       fakeThemesync{on: true, report: changed},
			wantStdout: "theme sync gen 7: custom:tokyo-night (dark) from /h/.claude/settings.json · tmux 2 · herdr · vscode contract · omp\n",
		},
		{
			name: "a drifted surface fails", fake: fakeThemesync{on: true, report: drifted}, wantCode: 1,
			wantStderr: "theme sync gen 7 failed: tmux DRIFT d-DRIFT\n",
			wantLogged: "theme sync gen 7 failed: tmux DRIFT d-DRIFT",
		},
		{
			name:       "a run error fails",
			fake:       fakeThemesync{on: true, err: errors.New("no Claude account\nsettings.json")},
			wantCode:   1,
			wantStderr: "theme sync: no Claude account settings.json\n",
			wantLogged: "theme sync: no Claude account settings.json",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake := tc.fake
			fake.job = themesync.FollowerLabel
			var stdout, stderr bytes.Buffer
			ctx, recorder := obs.Test(t)
			code := RunVerb(ctx, []string{"sync"}, fake.deps(false), &stdout, &stderr)
			if code != tc.wantCode || stdout.String() != tc.wantStdout || stderr.String() != tc.wantStderr {
				t.Fatalf("exit %d stdout %q stderr %q", code, stdout.String(), stderr.String())
			}
			if got := failures(recorder); got != tc.wantLogged {
				t.Fatalf("logged %q, want %q", got, tc.wantLogged)
			}
		})
	}
	t.Run("the same failure twice says why twice", func(t *testing.T) {
		fake := fakeThemesync{on: true, report: drifted, job: themesync.FollowerLabel}
		var stdout, stderr bytes.Buffer
		deps := fake.deps(false)
		RunVerb(context.Background(), []string{"sync"}, deps, &stdout, &stderr)
		code := RunVerb(context.Background(), []string{"sync"}, deps, &stdout, &stderr)
		line := "theme sync gen 7 failed: tmux DRIFT d-DRIFT\n"
		if stderr.String() != line+line || stdout.Len() != 0 || code != 1 {
			t.Fatalf("exit %d stdout %q stderr %q", code, stdout.String(), stderr.String())
		}
	})
	t.Run("a shell run is not quiet and logs its failure", func(t *testing.T) {
		fake := fakeThemesync{on: true, report: drifted}
		var stdout, stderr bytes.Buffer
		ctx, recorder := obs.Test(t)
		code := RunVerb(ctx, []string{"sync"}, fake.deps(false), &stdout, &stderr)
		want := "theme sync gen 7 failed: tmux DRIFT d-DRIFT"
		if code != 1 || !strings.Contains(stdout.String(), "DRIFT") || failures(recorder) != want {
			t.Fatalf("exit %d stdout %q logged %q", code, stdout.String(), failures(recorder))
		}
	})
}

// failures are the error records' causes, joined.
func failures(recorder *obs.Recorder) string {
	var causes []string
	for _, record := range recorder.Records() {
		if record.Level == "ERROR" {
			cause, _ := record.Field(obs.FieldErr)
			causes = append(causes, fmt.Sprint(cause))
		}
	}
	return strings.Join(causes, "|")
}
