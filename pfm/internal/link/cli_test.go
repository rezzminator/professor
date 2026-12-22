package link

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

const devboxJSON = `"devbox":{"host":"devbox","pfm":"/opt/pfm/bin/pfm","self":"devbox","protocol":1,"version":"0.102.0"}`

// cliRun runs `pfm link args…` against a machine file holding body, ssh answered by answer, and
// returns the exit code, both streams and the machine file's links and self name afterwards.
type cliResult struct {
	code           int
	stdout, stderr string
	self           string
	links          map[string]config.Link
}

func cliRun(
	t *testing.T,
	body string,
	terminal bool,
	stdin string,
	answer func(host, command string) (deps.RunResult, error),
	args ...string,
) cliResult {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, config.FileName)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path, dir, nil)
	if err != nil {
		t.Fatalf("Load(%s): %v", path, err)
	}
	client, _ := fakeSSH(answer)
	var stdout, stderr bytes.Buffer
	code := Main(context.Background(), args, &stdout, &stderr, Deps{
		Config: cfg, Client: client,
		Env: &paths.MapEnv{HostnameValue: "studio.local"}, Clock: clock.NewFake(time.Unix(0, 0)),
		Terminal: terminal, Stdin: strings.NewReader(stdin),
	})
	after, err := config.Load(path, dir, nil)
	if err != nil {
		t.Fatalf("Load(%s) after %q: %v", path, args, err)
	}
	return cliResult{code: code, stdout: stdout.String(), stderr: stderr.String(), self: after.Self, links: after.Links}
}

func probeAnswer(path, self string) func(string, string) (deps.RunResult, error) {
	return func(string, string) (deps.RunResult, error) {
		return deps.RunResult{
			Stdout: []byte(
				"pfm-path " + path + "\n" + `{"protocol":1,"version":"0.103.0-alpha","self":"` + self + `"}` + "\n",
			),
		}, nil
	}
}

func refused(string, string) (deps.RunResult, error) {
	return deps.RunResult{
		ExitCode: 255,
		Stderr:   []byte("ssh: connect to host devbox port 22: Connection refused\n"),
	}, nil
}

func TestAdd(t *testing.T) {
	probed := config.Link{
		Host:     "devbox",
		PFM:      "/opt/pfm/bin/pfm",
		Self:     "devbox",
		Protocol: 1,
		Version:  "0.103.0-alpha",
	}
	row := "devbox  devbox  ok  0.103.0-alpha  protocol 1\n"
	rows := []struct {
		name      string
		body      string
		terminal  bool
		stdin     string
		answer    func(string, string) (deps.RunResult, error)
		args      []string
		want      cliResult
		wantLinks map[string]config.Link
	}{
		{
			name: "named", body: `{"version":2,"self":"mac"}`, args: []string{"add", "devbox", "devbox"},
			want: cliResult{stdout: row, self: "mac"}, wantLinks: map[string]config.Link{"devbox": probed},
		},
		{
			name:     "asks both names",
			body:     `{"version":2}`,
			terminal: true,
			stdin:    "devbox\nmac\n",
			args:     []string{"add", "devbox"},
			want: cliResult{
				stdout: "name for this link: name for this machine (empty keeps studio): " + row,
				self:   "mac",
			},
			wantLinks: map[string]config.Link{"devbox": probed},
		},
		{
			name:      "empty self keeps the host name",
			body:      `{"version":2}`,
			terminal:  true,
			stdin:     "devbox\n\n",
			args:      []string{"add", "devbox"},
			want:      cliResult{stdout: "name for this link: name for this machine (empty keeps studio): " + row},
			wantLinks: map[string]config.Link{"devbox": probed},
		},
		{
			name: "no name off a terminal", body: `{"version":2}`, args: []string{"add", "devbox"},
			want: cliResult{code: 2, stderr: strings.Join(Usage, "\n") + "\n"},
		},
		{
			name: "colon", body: `{"version":2}`, args: []string{"add", "bad:name", "host"},
			want: cliResult{code: 2, stderr: "pfm link add: link names cannot contain ':'\n"},
		},
		{
			name: "taken",
			body: `{"version":2,"links":{` + devboxJSON + `}}`,
			args: []string{"add", "devbox", "other"},
			want: cliResult{
				code:   1,
				stderr: "pfm link add: a link named devbox exists (pfm link rm devbox first)\n",
			},
			wantLinks: map[string]config.Link{
				"devbox": {
					Host:     "devbox",
					PFM:      "/opt/pfm/bin/pfm",
					Self:     "devbox",
					Protocol: 1,
					Version:  "0.102.0",
				},
			},
		},
		{
			name:   "unreachable",
			body:   `{"version":2}`,
			answer: refused,
			args:   []string{"add", "devbox", "devbox"},
			want: cliResult{
				code:   1,
				stderr: "devbox: unreachable (ssh: connect to host devbox port 22: Connection refused)\n",
			},
		},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			answer := row.answer
			if answer == nil {
				answer = probeAnswer("/opt/pfm/bin/pfm", "devbox")
			}
			got := cliRun(t, row.body, row.terminal, row.stdin, answer, row.args...)
			row.want.links = row.wantLinks
			if !reflect.DeepEqual(got, row.want) {
				t.Fatalf("pfm link %q = %#v, want %#v", row.args, got, row.want)
			}
		})
	}
}
