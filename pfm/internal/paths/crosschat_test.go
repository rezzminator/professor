package paths

import "testing"

func TestCrosschatBinaryIsTheStableLinkInItsOwnDirectory(t *testing.T) {
	for _, test := range []struct{ moved, want string }{
		{"", "/home/u/.local/share/crosschat/bin/crosschat"},
		{"/srv/cc", "/srv/cc/bin/crosschat"},
	} {
		env := &MapEnv{Values: map[string]string{EnvCrosschatHome: test.moved}}
		if got := CrosschatBinary(env, "/home/u"); got != test.want {
			t.Errorf("CROSSCHAT_HOME=%q: %q, want %q", test.moved, got, test.want)
		}
	}
}
