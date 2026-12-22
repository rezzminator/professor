package link

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
)

func TestUpdateLine(t *testing.T) {
	rows := []struct {
		result UpdateResult
		err    error
		want   string
	}{
		{UpdateResult{State: StateUpdated, Commit: sha}, nil, "link devbox: updated to 0123456"},
		{UpdateResult{State: StateDirty, Files: 2}, nil, "link devbox: skipped, uncommitted changes (2 files)"},
		{UpdateResult{State: StateUnpushed}, nil, "link devbox: skipped, 0123456 not pushed"},
		{
			UpdateResult{},
			&Error{Link: "devbox", Kind: KindUnreachable, Detail: "Connection refused"},
			"link devbox: unreachable (Connection refused)",
		},
		{
			UpdateResult{},
			&Error{Link: "devbox", Kind: KindFailed, Detail: "update: build FAILED"},
			"link devbox: failed (update: build FAILED)",
		},
		{UpdateResult{State: "weird"}, nil, `link devbox: failed (unknown update state "weird")`},
	}
	for _, row := range rows {
		if got := UpdateLine("devbox", sha, row.result, row.err); got != row.want {
			t.Errorf("UpdateLine(%#v, %v) = %q, want %q", row.result, row.err, got, row.want)
		}
	}
}

func TestUpdateAllReportsEachLinkAndCountsTheRest(t *testing.T) {
	const base = `{"protocol":1,"version":"0.103.0","self":"x"`
	client, runner := fakeSSH(func(host, _ string) (deps.RunResult, error) {
		switch host {
		case "devbox":
			return deps.RunResult{
				Stdout: []byte(base + `,"update":{"state":"updated","commit":"` + sha + `"}}` + "\n"),
			}, nil
		case "nas":
			return deps.RunResult{Stdout: []byte(base + `,"update":{"state":"dirty","files":2}}` + "\n")}, nil
		case "old":
			return deps.RunResult{Stdout: []byte(base + `,"error":"unknown link verb \"update\""}` + "\n")}, nil
		}
		return deps.RunResult{
			ExitCode: 255,
			Stderr:   []byte("ssh: connect to host pi.lan port 22: Connection refused\n"),
		}, nil
	})
	cfg := config.LinkConfig{Links: map[string]config.Link{
		"devbox": {Host: "devbox", PFM: "/bin/pfm"}, "nas": {Host: "nas", PFM: "/bin/pfm"},
		"old": {Host: "old", PFM: "/bin/pfm"}, "pi": {Host: "pi.lan", PFM: "/bin/pfm"},
	}}
	var out bytes.Buffer
	notUpdated := UpdateAll(context.Background(), clock.NewFake(time.Unix(0, 0)), client, cfg, sha, &out)
	want := strings.Join([]string{
		"link devbox: updated to 0123456",
		"link nas: skipped, uncommitted changes (2 files)",
		`link old: failed (unknown link verb "update")`,
		"link pi: unreachable (ssh: connect to host pi.lan port 22: Connection refused)",
	}, "\n") + "\n"
	if out.String() != want || notUpdated != 3 {
		t.Fatalf("UpdateAll printed %q and counted %d; want %q and 3", out.String(), notUpdated, want)
	}
	wantCommand := `PATH="$HOME/.local/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin:$PATH" '/bin/pfm' 'internal' 'link' '--protocol' '1' 'update' '--commit' '` + sha + `'`
	for _, call := range runner.Calls() {
		if got := call.Argv[len(call.Argv)-1]; got != wantCommand {
			t.Errorf("remote command = %q, want %q", got, wantCommand)
		}
	}
}

func TestLocalCommit(t *testing.T) {
	rows := []struct {
		result  deps.RunResult
		wantErr string
		want    string
	}{
		{deps.RunResult{Stdout: []byte(sha + "\n")}, "", sha},
		{
			deps.RunResult{ExitCode: 128, Stderr: []byte("fatal: not a git repository\n")},
			"git rev-parse HEAD in /srv/op/prof exited 128: fatal: not a git repository",
			"",
		},
		{deps.RunResult{Stdout: []byte("HEAD\n")}, `git rev-parse HEAD in /srv/op/prof printed "HEAD"`, ""},
	}
	for _, row := range rows {
		runner := &deps.FakeRunner{}
		runner.Script([]string{"git", "-C", repo, "rev-parse", "HEAD"}, row.result, nil)
		got, err := LocalCommit(context.Background(), runner, repo)
		gotErr := ""
		if err != nil {
			gotErr = err.Error()
		}
		if got != row.want || gotErr != row.wantErr {
			t.Errorf("LocalCommit = %q, %v; want %q, %q", got, err, row.want, row.wantErr)
		}
	}
}
