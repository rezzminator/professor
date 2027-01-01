package main

import (
	"bytes"
	"path/filepath"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

func TestReloadAsksForNoChatWhenItCannotAndNamesASocketByItsPath(t *testing.T) {
	jailTest(t)
	values, err := paths.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	asked := serveCrosschat(t, func(chatrouter.FakeCall) chatrouter.FakeAnswer {
		return chatrouter.FakeAnswer{JSON: map[string]any{"chats": []any{}}}
	})
	socket := filepath.Join(values.TmuxDir, "cc-1")
	for _, test := range []struct {
		args       []string
		wantCode   int
		wantStdout string
		wantStderr string
		wantAsked  int
	}{
		{[]string{"--pane", "%1"}, 2, "", "pfm chat reload: --pane requires --sock; omit both to reload the calling chat\n", 0},
		{[]string{"--account"}, 2, "", "pfm chat reload: --account needs an account number, as in --account 2\n", 0},
		{[]string{"--sock", "cc-1"}, 1, "", "pfm chat reload: no live chat on " + socket + " \n", 1},
	} {
		var stdout, stderr bytes.Buffer
		code := run(append([]string{"chat", "reload"}, test.args...), &stdout, &stderr)
		if code != test.wantCode || stdout.String() != test.wantStdout || stderr.String() != test.wantStderr ||
			len(asked()) != test.wantAsked {
			t.Errorf(
				"reload %q = %d, %q, %q, asked %q; want %d, %q, %q, %d asked",
				test.args,
				code,
				stdout.String(),
				stderr.String(),
				asked(),
				test.wantCode,
				test.wantStdout,
				test.wantStderr,
				test.wantAsked,
			)
		}
	}
}
