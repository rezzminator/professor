package link

import (
	"context"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/deps"
)

const (
	sha  = "0123456789abcdef0123456789abcdef01234567"
	repo = "/srv/op/prof"
)

func git(args ...string) []string { return append([]string{"git", "-C", repo}, args...) }

func TestUpdaterOutcomes(t *testing.T) {
	status := git("status", "--porcelain", "--ignore-submodules=none")
	known := git("cat-file", "-e", sha+"^{commit}")
	upstream := git("merge-base", "--is-ancestor", sha, "@{upstream}")
	contains := git("branch", "-r", "--list", "origin/*", "--contains", sha)
	head := git("rev-parse", "HEAD")
	symbolic := git("symbolic-ref", "-q", "HEAD")
	ancestor := git("merge-base", "--is-ancestor", "HEAD", sha)
	submodules := git("submodule", "update", "--init", "--recursive")
	build := []string{"make", "-C", "pfm", "host-install"}
	install := []string{"/srv/op/bin/pfm", "install", "--yes", "--skip-links"}
	fetch := git("fetch", "origin")
	ok := deps.RunResult{}
	one := func(out string) deps.RunResult { return deps.RunResult{Stdout: []byte(out)} }
	exit := func(code int, stderr string) deps.RunResult {
		return deps.RunResult{ExitCode: code, Stderr: []byte(stderr)}
	}

	rows := []struct {
		name    string
		script  map[string]deps.RunResult
		want    UpdateResult
		wantErr string
		ran     [][]string
	}{
		{
			name:   "dirty checkout is refused with its file count and nothing else runs",
			script: map[string]deps.RunResult{"status": one(" M a.go\n?? b.go\n")},
			want:   UpdateResult{State: StateDirty, Files: 2},
			ran:    [][]string{status},
		},
		{
			name:   "commit origin lacks is refused",
			script: map[string]deps.RunResult{"contains": one("")},
			want:   UpdateResult{State: StateUnpushed, Commit: sha},
			ran:    [][]string{status, fetch, known, contains},
		},
		{
			name:   "commit git does not know is refused",
			script: map[string]deps.RunResult{"known": exit(1, "")},
			want:   UpdateResult{State: StateUnpushed, Commit: sha},
			ran:    [][]string{status, fetch, known},
		},
		{
			name:    "a failed branch lookup is an error, never read as not pushed",
			script:  map[string]deps.RunResult{"contains": exit(128, "fatal: index.lock exists")},
			wantErr: "git branch --contains " + sha + " exited 128: fatal: index.lock exists",
			ran:     [][]string{status, fetch, known, contains},
		},
		{
			name:   "a descendant of the branch tip fast-forwards, then builds and installs without links",
			script: map[string]deps.RunResult{"head": one("f00\n")},
			want:   UpdateResult{State: StateUpdated, Commit: sha},
			ran: [][]string{
				status, fetch, known, contains, head, symbolic, ancestor, upstream,
				git("merge", "--ff-only", sha), submodules, build, install,
			},
		},
		{
			name:   "a branch whose upstream lacks the commit gets a detached checkout",
			script: map[string]deps.RunResult{"head": one("f00\n"), "upstream": exit(1, "")},
			want:   UpdateResult{State: StateUpdated, Commit: sha},
			ran: [][]string{
				status, fetch, known, contains, head, symbolic, ancestor, upstream,
				git("checkout", "--detach", sha), submodules, build, install,
			},
		},
		{
			name:   "a diverged branch gets a detached checkout",
			script: map[string]deps.RunResult{"head": one("f00\n"), "ancestor": exit(1, "")},
			want:   UpdateResult{State: StateUpdated, Commit: sha},
			ran: [][]string{
				status, fetch, known, contains, head, symbolic, ancestor,
				git("checkout", "--detach", sha), submodules, build, install,
			},
		},
		{
			name:   "a detached head gets a detached checkout",
			script: map[string]deps.RunResult{"head": one("f00\n"), "symbolic": exit(1, "")},
			want:   UpdateResult{State: StateUpdated, Commit: sha},
			ran: [][]string{
				status, fetch, known, contains, head, symbolic,
				git("checkout", "--detach", sha), submodules, build, install,
			},
		},
		{
			name:   "a clone already at the commit still rebuilds and installs",
			script: map[string]deps.RunResult{"head": one(sha + "\n")},
			want:   UpdateResult{State: StateUpdated, Commit: sha},
			ran:    [][]string{status, fetch, known, contains, head, submodules, build, install},
		},
		{
			name: "a failed build names the command and its last line",
			script: map[string]deps.RunResult{
				"head":  one(sha),
				"build": exit(1, "go: cannot find main module\nbuild FAILED\n"),
			},
			wantErr: "make -C pfm host-install exited 1: build FAILED",
			ran:     [][]string{status, fetch, known, contains, head, submodules, build},
		},
		{
			name:    "a failed fetch is an error, never read as not pushed",
			script:  map[string]deps.RunResult{"fetch": exit(128, "fatal: unable to access origin\n")},
			wantErr: "git -C /srv/op/prof fetch origin exited 128: fatal: unable to access origin",
			ran:     [][]string{status, fetch},
		},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			runner := &deps.FakeRunner{}
			for key, argv := range map[string][]string{
				"status": status, "fetch": fetch, "known": known, "contains": contains, "head": head,
				"symbolic": symbolic, "ancestor": ancestor, "upstream": upstream, "submodules": submodules, "build": build, "install": install,
				"merge": git("merge", "--ff-only", sha), "detach": git("checkout", "--detach", sha),
			} {
				result := ok
				if scripted, found := row.script[key]; found {
					result = scripted
				} else if key == "contains" {
					result = one("  origin/develop\n")
				}
				runner.Script(argv, result, nil)
			}
			got, err := Updater{Runner: runner, Repo: repo, PFM: install[0]}.Update(context.Background(), sha)
			if row.wantErr != "" {
				if err == nil || err.Error() != row.wantErr {
					t.Fatalf("Update err = %v, want one containing %q", err, row.wantErr)
				}
			} else if err != nil || got != row.want {
				t.Fatalf("Update = %#v, %v; want %#v", got, err, row.want)
			}
			var ran [][]string
			for _, call := range runner.Calls() {
				ran = append(ran, call.Argv)
			}
			if !reflect.DeepEqual(ran, row.ran) {
				t.Fatalf("ran %q\nwant %q", ran, row.ran)
			}
		})
	}
}

func TestUpdaterRefusesBeforeRunningAnything(t *testing.T) {
	for _, commit := range []string{"main", sha[:39], sha + "0", "--upload-pack=x" + sha[:25], strings.ToUpper(sha)} {
		runner := &deps.FakeRunner{}
		_, err := Updater{Runner: runner, Repo: repo}.Update(context.Background(), commit)
		want := "commit " + strconv.Quote(commit) + " is not a full 40-hex sha"
		if err == nil || err.Error() != want || len(runner.Calls()) != 0 {
			t.Errorf("Update(%q) = %v with %d calls, want %q and none", commit, err, len(runner.Calls()), want)
		}
	}
	_, err := Updater{Runner: &deps.FakeRunner{}}.Update(context.Background(), sha)
	want := "no Professor clone found: PFM_SOURCE_REPO and the install's source-repo marker name none"
	if err == nil || err.Error() != want {
		t.Errorf("Update with no clone = %v, want %q", err, want)
	}
}
