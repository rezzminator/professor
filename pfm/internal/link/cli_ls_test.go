package link

import (
	"reflect"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
)

func TestLsAndTest(t *testing.T) {
	body := `{"version":2,"links":{` + devboxJSON + `,"pi":{"host":"pi.lan","pfm":"/usr/bin/pfm","protocol":1}}}`
	stored := map[string]config.Link{
		"devbox": {Host: "devbox", PFM: "/opt/pfm/bin/pfm", Self: "devbox", Protocol: 1, Version: "0.102.0"},
		"pi":     {Host: "pi.lan", PFM: "/usr/bin/pfm", Protocol: 1},
	}
	devboxUp := func(host, command string) (deps.RunResult, error) {
		if host != "devbox" {
			return refused(host, command)
		}
		if strings.HasPrefix(command, "sh -c ") {
			return probeAnswer("/opt/pfm", "box")(host, command)
		}
		return deps.RunResult{Stdout: []byte(`{"protocol":1,"version":"0.103.0-alpha","self":"devbox"}`)}, nil
	}
	retested := map[string]config.Link{
		"devbox": {Host: "devbox", PFM: "/opt/pfm", Self: "box", Protocol: 1, Version: "0.103.0-alpha"},
		"pi":     stored["pi"],
	}
	failLine := "pi: unreachable (ssh: connect to host devbox port 22: Connection refused)\n"
	rows := []struct {
		args []string
		want cliResult
	}{
		{
			args: []string{"ls"},
			want: cliResult{
				code:   1,
				stdout: "devbox  devbox  ok  0.103.0-alpha  protocol 1\n" + failLine,
				links:  stored,
			},
		},
		{
			args: []string{"test"},
			want: cliResult{
				code:   1,
				stdout: "devbox  devbox  ok  0.103.0-alpha  protocol 1\n" + failLine,
				links:  retested,
			},
		},
		{args: []string{"test", "pi"}, want: cliResult{code: 1, stdout: failLine, links: stored}},
		{
			args: []string{"test", "devbox"},
			want: cliResult{stdout: "devbox  devbox  ok  0.103.0-alpha  protocol 1\n", links: retested},
		},
		{
			args: []string{"test", "mac"},
			want: cliResult{code: 4, stderr: "pfm link test: no link named mac\n", links: stored},
		},
	}
	for _, row := range rows {
		if got := cliRun(t, body, false, "", devboxUp, row.args...); !reflect.DeepEqual(got, row.want) {
			t.Errorf("pfm link %q = %#v, want %#v", row.args, got, row.want)
		}
	}
	if got := cliRun(
		t,
		`{"version":2}`,
		false,
		"",
		refused,
		"ls",
	); got.code != 0 ||
		got.stdout != "no links (pfm link add [name] {ssh-host})\n" {
		t.Errorf("pfm link ls with no links = %#v, want exit 0 and the no-links line", got)
	}
}
