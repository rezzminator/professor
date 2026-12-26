package transcript

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"
)

func lookupFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, path := range []string{
		"projects/proj/aaaa1111.jsonl", "projects/proj/aaaa2222.jsonl", "projects/proj/bbbb.jsonl",
		"projects/proj/.aaaa-hidden.jsonl", "projects/proj/aaaa1111/subagents/agent-f00d.jsonl",
		"projects/proj/aaaa1111/subagents/workflows/wf_1/agent-f00e.jsonl",
		"projects/proj/aaaa1111/subagents/agent-f00d.meta.json", "elsewhere/aaaa3333.jsonl",
		"projects/.hidden/aaaa4444.jsonl",
	} {
		full := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("{}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(root, "elsewhere"), filepath.Join(root, "projects", "linked")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "gone"), filepath.Join(root, "projects", "dangling")); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestFindSessionsReadsOneLevelBelowEachRoot(t *testing.T) {
	root := lookupFixture(t)
	projects := filepath.Join(root, "projects")
	found, errs := FindSessions([]string{projects, filepath.Join(root, "missing")}, "aaaa")
	want := []string{
		filepath.Join(projects, "linked", "aaaa3333.jsonl"),
		filepath.Join(projects, "proj", "aaaa1111.jsonl"), filepath.Join(projects, "proj", "aaaa2222.jsonl"),
	}
	if !reflect.DeepEqual(found, want) || len(errs) != 0 {
		t.Errorf("FindSessions = %q, %v; want %q", found, errs, want)
	}
	if _, errs := FindSessions([]string{filepath.Join(projects, "proj", "bbbb.jsonl")}, "a"); len(errs) != 1 {
		t.Errorf("a root that is a file: errs = %v, want one", errs)
	}
}

func TestFindSessionsReportsStatFailure(t *testing.T) {
	for _, tc := range []struct {
		name    string
		target  string
		wantErr bool
	}{
		{name: "loop", target: "lookup-bad.jsonl", wantErr: true},
		{name: "dangling", target: "gone"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			project := filepath.Join(root, "project")
			if err := os.MkdirAll(project, 0o755); err != nil {
				t.Fatal(err)
			}
			good := filepath.Join(project, "lookup-ok.jsonl")
			if err := os.WriteFile(good, []byte("{}\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(project, "lookup-bad.jsonl")
			if err := os.Symlink(tc.target, path); err != nil {
				t.Fatal(err)
			}
			found, errs := FindSessions([]string{root}, "lookup")
			if !reflect.DeepEqual(found, []string{good}) {
				t.Errorf("FindSessions = %q, want %q", found, []string{good})
			}
			if tc.wantErr {
				if len(errs) != 1 {
					t.Fatalf("errs = %v, want one Stat failure for %s", errs, path)
				}
				if !strings.Contains(errs[0].Error(), "stat Claude transcript "+path) ||
					!errors.Is(errs[0], syscall.ELOOP) {
					t.Errorf("error = %v, want \"stat Claude transcript %s\" and wrapped ELOOP", errs[0], path)
				}
			} else if len(errs) != 0 {
				t.Errorf("dangling entry: errs = %v, want none", errs)
			}
		})
	}
}

func TestFindSubagentsReportsStatFailure(t *testing.T) {
	for _, tc := range []struct {
		name    string
		target  string
		wantErr bool
	}{
		{name: "loop", target: "subagents", wantErr: true},
		{name: "dangling", target: "gone"},
		{name: "missing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := lookupFixture(t)
			projects := filepath.Join(root, "projects")
			session := filepath.Join(projects, "proj", "broken-session")
			if err := os.MkdirAll(session, 0o755); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(session, "subagents")
			if tc.target != "" {
				if err := os.Symlink(tc.target, path); err != nil {
					t.Fatal(err)
				}
			}
			found, errs := FindSubagents([]string{projects}, "f00")
			base := filepath.Join(projects, "proj", "aaaa1111", "subagents")
			want := []string{
				filepath.Join(base, "agent-f00d.jsonl"),
				filepath.Join(base, "workflows", "wf_1", "agent-f00e.jsonl"),
			}
			if !reflect.DeepEqual(found, want) {
				t.Errorf("FindSubagents = %q, want %q", found, want)
			}
			if tc.wantErr {
				if len(errs) != 1 {
					t.Fatalf("errs = %v, want one Stat failure for %s", errs, path)
				}
				if !strings.Contains(errs[0].Error(), "stat Claude subagents directory "+path) ||
					!errors.Is(errs[0], syscall.ELOOP) {
					t.Errorf("error = %v, want \"stat Claude subagents directory %s\" and wrapped ELOOP", errs[0], path)
				}
			} else if len(errs) != 0 {
				t.Errorf("%s subagents: errs = %v, want none", tc.name, errs)
			}
		})
	}
}

func TestFindSubagentsWalksNestedWorkflows(t *testing.T) {
	root := lookupFixture(t)
	projects := filepath.Join(root, "projects")
	found, errs := FindSubagents([]string{projects}, "f00")
	base := filepath.Join(projects, "proj", "aaaa1111", "subagents")
	want := []string{
		filepath.Join(base, "agent-f00d.jsonl"),
		filepath.Join(base, "workflows", "wf_1", "agent-f00e.jsonl"),
	}
	if !reflect.DeepEqual(found, want) || len(errs) != 0 {
		t.Errorf("FindSubagents = %q, %v; want %q", found, errs, want)
	}
	if _, err := SubagentTranscripts(filepath.Join(base, "missing")); err == nil {
		t.Error("SubagentTranscripts over a missing directory reported no error")
	}
}

func TestFindCodexHistoryTakesTheNewestRolloutOfTheThread(t *testing.T) {
	const thread = "71717171-7171-4171-8171-717171717171"
	first, second := t.TempDir(), t.TempDir()
	older := filepath.Join(first, "sessions", "2026", "01", "02", "rollout-2026-01-02T03-04-05-"+thread+".jsonl")
	newer := filepath.Join(second, "archived_sessions", "rollout-2026-01-03T03-04-05-"+thread+".jsonl")
	other := filepath.Join(first, "sessions", "2026", "01", "02",
		"rollout-2026-01-04T03-04-05-72727272-7272-4272-8272-727272727272.jsonl")
	for _, path := range []string{older, newer, other} {
		writeHistory(t, path, "{}")
	}
	base := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for path, at := range map[string]time.Time{older: base, newer: base.Add(time.Hour), other: base.Add(2 * time.Hour)} {
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	// A home whose sessions tree cannot be resolved: a place the search could not look.
	broken := t.TempDir()
	loop := filepath.Join(broken, "sessions")
	if err := os.Symlink(loop, loop); err != nil {
		t.Fatal(err)
	}
	unread := fmt.Sprintf("search Codex rollouts under %s: resolve Codex rollout root %q: EvalSymlinks: too many links",
		broken, loop)
	for _, row := range []struct {
		name, sid string
		homes     []string
		want      string
		wantErr   string
	}{
		{"the newest rollout across homes", thread, []string{first, second}, newer, ""},
		{"a thread id prefix", "7171", []string{first, second}, newer, ""},
		{"only the home that holds it", thread, []string{first}, older, ""},
		{"no rollout of the thread", "73737373", []string{first, second}, "", ""},
		{"no Codex home", thread, nil, "", ""},
		{"an empty sid matches nothing", "", []string{first}, "", ""},
		{"a found rollout stands beside an unread home", thread, []string{first, broken}, older, ""},
		{"no match with an unread home is an error", "73737373", []string{first, broken}, "", unread},
	} {
		got, err := FindCodexHistory(context.Background(), row.homes, row.sid)
		gotErr := ""
		if err != nil {
			gotErr = err.Error()
		}
		if gotErr != row.wantErr || got != row.want {
			t.Errorf("%s: FindCodexHistory(%v, %q) = %q, %q; want %q, %q",
				row.name, row.homes, row.sid, got, gotErr, row.want, row.wantErr)
		}
	}
}
