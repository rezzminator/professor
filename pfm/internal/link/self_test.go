package link

import (
	"errors"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

func TestSelfName(t *testing.T) {
	rows := []struct {
		self, host string
		hostErr    error
		want       string
		wantErr    string
	}{
		{self: "mac", host: "other.local", want: "mac"},
		{host: "studio.local", want: "studio"},
		{host: "devbox", want: "devbox"},
		{hostErr: errors.New("no uname"), wantErr: "self name: host name: no uname"},
	}
	for _, row := range rows {
		got, err := SelfName(
			config.LinkConfig{Self: row.self},
			&paths.MapEnv{HostnameValue: row.host, HostnameErr: row.hostErr},
		)
		gotErr := ""
		if err != nil {
			gotErr = err.Error()
		}
		if got != row.want || gotErr != row.wantErr {
			t.Errorf(
				"SelfName(%q, %q) = (%q, %q), want (%q, %q)",
				row.self,
				row.host,
				got,
				gotErr,
				row.want,
				row.wantErr,
			)
		}
	}
}
