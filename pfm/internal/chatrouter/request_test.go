package chatrouter

import (
	"reflect"
	"testing"
)

func TestRequestIsTheToolCallAndTheCommandLineOfOneVerb(t *testing.T) {
	for _, test := range []struct {
		name     string
		request  Request
		wantArgs map[string]any
		wantArgv []string
	}{
		{"no word", newRequest("ls", nil), map[string]any{}, []string{"ls"}},
		{
			"every kind of flag", newRequest("call", map[string]any{"json": true, "from": "s-1", "then": []string{"a", "b"}}, "w1", "hi"),
			map[string]any{"json": true, "from": "s-1", "then": []string{"a", "b"}, "args": []string{"w1", "hi"}},
			[]string{"call", "--from", "s-1", "--json", "--then", "a", "--then", "b", "w1", "hi"},
		},
		{
			"a word like a flag is fenced", newRequest("keys", nil, "w1", "--raw"),
			map[string]any{"args": []string{"--", "w1", "--raw"}},
			[]string{"keys", "--", "w1", "--raw"},
		},
		{
			"a single dash is a word", newRequest("call", nil, "w1", "-1"),
			map[string]any{"args": []string{"w1", "-1"}},
			[]string{"call", "w1", "-1"},
		},
		{
			"a remote sender goes before the fence", newRequest("call", map[string]any{"reply-via": "mac:p"}, "w1", "--hi"),
			map[string]any{"args": []string{"--reply-via", "mac:p", "--", "w1", "--hi"}},
			[]string{"call", "--reply-via", "mac:p", "--", "w1", "--hi"},
		},
	} {
		if !reflect.DeepEqual(test.request.Args, test.wantArgs) ||
			!reflect.DeepEqual(test.request.Argv(), test.wantArgv) {
			t.Errorf(
				"%s: %v as %q, want %v as %q",
				test.name,
				test.request.Args,
				test.request.Argv(),
				test.wantArgs,
				test.wantArgv,
			)
		}
	}
}
