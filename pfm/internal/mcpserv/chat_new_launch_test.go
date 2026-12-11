package mcpserv

import (
	"reflect"
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

func TestNewLaunchArgsAccount(t *testing.T) {
	dir := t.TempDir()
	claudeCaller := callerIdentity{valid: true, row: ChatRow{Engine: pfmengine.Claude, Account: 2}}
	for _, test := range []struct {
		name   string
		input  NewInput
		caller callerIdentity
		want   []string
	}{
		{
			name:   "caller's account on the caller's engine",
			input:  NewInput{CWD: dir},
			caller: claudeCaller,
			want:   []string{"--engine", "cc", "--cwd", dir, "--account", "2"},
		},
		{
			name:   "caller's engine named explicitly",
			input:  NewInput{Engine: "cc"},
			caller: claudeCaller,
			want:   []string{"--engine", "cc", "--cwd", dir, "--account", "2"},
		},
		{
			name:   "explicit account wins",
			input:  NewInput{Account: 3},
			caller: claudeCaller,
			want:   []string{"--engine", "cc", "--cwd", dir, "--account", "3"},
		},
		{
			name:   "another engine leaves the pick to pfm",
			input:  NewInput{Engine: "cx"},
			caller: claudeCaller,
			want:   []string{"--engine", "cx", "--cwd", dir},
		},
		{
			name:   "caller without an account",
			caller: callerIdentity{valid: true, row: ChatRow{Engine: pfmengine.Claude}},
			want:   []string{"--engine", "cc", "--cwd", dir},
		},
		{
			name: "no caller",
			want: []string{"--cwd", dir},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, note := newLaunchArgs(test.input, test.caller, dir)
			if !reflect.DeepEqual(got, test.want) || note != "" {
				t.Fatalf("newLaunchArgs = %q, note %q; want %q", got, note, test.want)
			}
		})
	}
}
