package link

import (
	"reflect"
	"testing"
)

func TestWithCWD(t *testing.T) {
	for _, row := range []struct {
		verb string
		args []string
		dir  string
		want []string
	}{
		{"new", []string{"probe", "hi"}, "~/a/b", []string{"--cwd", "~/a/b", "probe", "hi"}},
		{"new", []string{"probe", "--cwd", "/srv/x"}, "~/a", []string{"probe", "--cwd", "/srv/x"}},
		{"new", []string{"--cwd=/srv/x", "probe"}, "~/a", []string{"--cwd=/srv/x", "probe"}},
		{"new", []string{"probe", "--", "--cwd"}, "~/a", []string{"--cwd", "~/a", "probe", "--", "--cwd"}},
		{"new", []string{"probe"}, "", []string{"probe"}},
		{"status", []string{"probe"}, "~/a", []string{"probe"}},
	} {
		if got := WithCWD(row.verb, row.args, row.dir); !reflect.DeepEqual(got, row.want) {
			t.Errorf("WithCWD(%q, %q, %q) = %q; want %q", row.verb, row.args, row.dir, got, row.want)
		}
	}
}
