package link

import (
	"reflect"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/config"
)

func TestRenameRmSelf(t *testing.T) {
	body := `{"version":2,"links":{` + devboxJSON + `}}`
	link := config.Link{Host: "devbox", PFM: "/opt/pfm/bin/pfm", Self: "devbox", Protocol: 1, Version: "0.102.0"}
	stored := map[string]config.Link{"devbox": link}
	rows := []struct {
		args []string
		want cliResult
	}{
		{args: []string{"rename", "devbox", "dev"}, want: cliResult{links: map[string]config.Link{"dev": link}}},
		{
			args: []string{"rename", "mac", "dev"},
			want: cliResult{code: 4, stderr: "pfm link rename: no link named mac\n", links: stored},
		},
		{
			args: []string{"rename", "devbox", "seat"},
			want: cliResult{
				code:   2,
				stderr: "pfm link rename: link names cannot be \"seat\": seat: addresses a durable seat\n",
				links:  stored,
			},
		},
		{
			args: []string{"rename", "devbox", "devbox"},
			want: cliResult{code: 1, stderr: "pfm link rename: a link named devbox exists\n", links: stored},
		},
		{args: []string{"rm", "devbox"}, want: cliResult{}},
		{
			args: []string{"rm", "mac"},
			want: cliResult{code: 4, stderr: "pfm link rm: no link named mac\n", links: stored},
		},
		{args: []string{"self"}, want: cliResult{stdout: "studio\n", links: stored}},
		{args: []string{"self", "mac"}, want: cliResult{self: "mac", links: stored}},
		{
			args: []string{"self", "my mac"},
			want: cliResult{code: 2, stderr: "pfm link self: link names cannot contain whitespace\n", links: stored},
		},
		{args: []string{"rm"}, want: cliResult{code: 2, stderr: strings.Join(Usage, "\n") + "\n", links: stored}},
	}
	for _, row := range rows {
		if got := cliRun(t, body, false, "", refused, row.args...); !reflect.DeepEqual(got, row.want) {
			t.Errorf("pfm link %q = %#v, want %#v", row.args, got, row.want)
		}
	}
}
