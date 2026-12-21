package link

import (
	"reflect"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/config"
)

func TestBackLink(t *testing.T) {
	cfg := config.LinkConfig{Links: map[string]config.Link{
		"work": {Self: "devbox"}, "dev": {Self: "devbox"}, "mac": {Self: "mac"},
	}}
	rows := []struct{ machine, want string }{{"devbox", "dev"}, {"mac", "mac"}, {"phone", ""}, {"", ""}}
	for _, row := range rows {
		if got := BackLink(cfg, row.machine); got != row.want {
			t.Errorf("BackLink(%q) = %q, want %q", row.machine, got, row.want)
		}
	}
}

func TestParseOrigin(t *testing.T) {
	rows := []struct {
		args       []string
		wantOrigin Origin
		wantRest   []string
		wantOK     bool
	}{
		{[]string{"hello"}, Origin{}, []string{"hello"}, true},
		{
			[]string{"--from-machine", "mac", "--from-label", "a b", "--from-sid", "019ffd1e", "chat", "call"},
			Origin{Machine: "mac", Label: "a b", ID: "019ffd1e"},
			[]string{"chat", "call"},
			true,
		},
		{[]string{"--from-machine", "mac", "hello"}, Origin{Machine: "mac"}, []string{"hello"}, true},
		{[]string{"--from-label", "a", "hello"}, Origin{Label: "a"}, []string{"hello"}, false},
		{[]string{"--from-machine"}, Origin{}, []string{"--from-machine"}, false},
	}
	for _, row := range rows {
		origin, rest, ok := parseOrigin(row.args)
		if origin != row.wantOrigin || !reflect.DeepEqual(rest, row.wantRest) || ok != row.wantOK {
			t.Errorf("parseOrigin(%q) = %+v, %q, %v; want %+v, %q, %v",
				row.args, origin, rest, ok, row.wantOrigin, row.wantRest, row.wantOK)
		}
	}
}
