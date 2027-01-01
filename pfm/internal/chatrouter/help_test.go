package chatrouter

import (
	"io"
	"slices"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/cli"
)

func TestMessagePreservesLiteralDelimitersAndHelp(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want []string
	}{
		{[]string{"worker", "--", "--help"}, []string{"--help"}},
		{[]string{"--", "worker", "--", "-h"}, []string{"--", "-h"}},
		{[]string{"--then", "--", "worker", "--", "-h"}, []string{"-h"}},
		{[]string{"--then", "--help", "worker", "explain", "-h", "here"}, []string{"explain", "-h", "here"}},
	} {
		flags := cli.NewFlagSet("chat call", "", io.Discard)
		flags.String("then", "", "follow-up")
		if WantsHelp("call", tc.args, flags) {
			t.Errorf("%q opened help instead of delivering the message", tc.args)
		}
		if err := flags.Parse(tc.args); err != nil {
			t.Fatal(err)
		}
		if got := MessageWords(flags, tc.args); !slices.Equal(got, tc.want) {
			t.Errorf("%q: message %q, want %q", tc.args, got, tc.want)
		}
	}
}
