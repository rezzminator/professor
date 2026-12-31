package chatrouter

import (
	"bytes"
	"testing"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
)

// The words after /pfm:reload are read as `pfm chat reload` reads its own, bare ones included, and a wrong one is
// refused with the reason the chat shows.
func TestOMPReloadEntryReadsTheTypedWords(t *testing.T) {
	for _, test := range []struct {
		words, want, wantErr string
	}{
		{words: "", want: "{}\n"},
		{words: "2", want: `{"account":2,"home":"/omp/2"}` + "\n"},
		{
			words: `effort=High 1h --model lab/large --new --hide force --then "go on"`,
			want: `{"model":"lab/large","effort":"high","cache":"1h","new":true,"hide":true,"force":true,` +
				`"then":["go on"]}` + "\n",
		},
		{words: "99", wantErr: "requested omp account 99 is not in the configured roster\n"},
		{
			words:   "--effort ultra",
			wantErr: "unknown omp effort \"ultra\" (want off, minimal, low, medium, high, xhigh, max, persistent, auto)\n",
		},
		{words: `--then "go`, wantErr: "split shell words: 1:8: reached EOF without closing quote `\"`\n"},
		{words: "--sock /t/x", wantErr: "--sock and --pane name another chat: they are for a shell\n"},
	} {
		t.Run(test.words, func(t *testing.T) {
			verbs, _ := over(t, &pfmconfig.Runtime{
				Config: pfmconfig.Config{OMPAccounts: []pfmconfig.OMPAccount{{ID: 2, Home: "/omp/2"}}},
			})
			wantCode := 0
			if test.wantErr != "" {
				wantCode = 1
			}
			var stdout, stderr bytes.Buffer
			code := verbs.OMPReloadEntry([]string{"read", test.words}, &stdout, &stderr)
			if code != wantCode || stdout.String() != test.want || stderr.String() != test.wantErr {
				t.Fatalf(
					"read = %d, %q, %q, want %q, %q",
					code,
					stdout.String(),
					stderr.String(),
					test.want,
					test.wantErr,
				)
			}
		})
	}
}
