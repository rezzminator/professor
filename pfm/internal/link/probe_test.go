package link

import (
	"context"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/cmdparse"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
)

func TestProbe(t *testing.T) {
	hello := `{"protocol":1,"version":"0.103.0-alpha","self":"devbox"}`
	rows := []struct {
		name    string
		host    string
		result  deps.RunResult
		want    config.Link
		wantErr string
	}{
		{
			name: "found",
			host: "devbox",
			result: deps.RunResult{
				Stdout: []byte("welcome to devbox\npfm-path /opt/pfm/bin/pfm\n" + hello + "\n"),
			},
			want: config.Link{
				Host:     "devbox",
				PFM:      "/opt/pfm/bin/pfm",
				Self:     "devbox",
				Protocol: 1,
				Version:  "0.103.0-alpha",
			},
		},
		{
			name:    "no pfm",
			host:    "devbox",
			result:  deps.RunResult{ExitCode: 127, Stderr: []byte("no pfm on the login shell's PATH\n")},
			wantErr: "devbox: failed (no pfm on the login shell's PATH)",
		},
		{
			name: "newer remote",
			host: "devbox",
			result: deps.RunResult{
				Stdout: []byte("pfm-path /opt/pfm\n" + `{"protocol":2,"version":"1.0.0","self":"box","error":"x"}`),
			},
			want:    config.Link{Host: "devbox", PFM: "/opt/pfm", Self: "box", Protocol: 2, Version: "1.0.0"},
			wantErr: "devbox runs link protocol 2, this machine 1: update pfm here",
		},
		{
			name: "refused",
			host: "devbox",
			result: deps.RunResult{
				ExitCode: 255,
				Stderr:   []byte("ssh: connect to host devbox port 22: Connection refused\n"),
			},
			wantErr: "devbox: unreachable (ssh: connect to host devbox port 22: Connection refused)",
		},
		{
			name:    "option host",
			host:    "-oProxyCommand=x",
			wantErr: `devbox: failed (ssh host "-oProxyCommand=x" cannot start with '-')`,
		},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			var command string
			client, _ := fakeSSH(
				func(_, remote string) (deps.RunResult, error) { command = remote; return row.result, nil },
			)
			got, err := client.Probe(context.Background(), "devbox", row.host)
			gotErr := ""
			if err != nil {
				gotErr = err.Error()
			}
			if got != row.want || gotErr != row.wantErr {
				t.Fatalf("Probe = (%#v, %q), want (%#v, %q)", got, gotErr, row.want, row.wantErr)
			}
			if row.result.Stdout != nil && command != "sh -c "+cmdparse.Quote(probeScript) {
				t.Fatalf("probe ran %q, want sh -c over the probe script", command)
			}
		})
	}
}
