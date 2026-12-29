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

func TestIsEngineLauncherKnowsOnlyPfmsOwnNames(t *testing.T) {
	for path, want := range map[string]bool{
		"/s/seat-engine-claude": true, "/old/seat-engine-codex": true, "/s/seat-engine-opencode": true,
		"/s/seat-engine": false, "/me/seat-engine-mine": false, "/me/seat-engine-claude.sh": false,
	} {
		if got := IsEngineLauncher(path); got != want {
			t.Errorf("IsEngineLauncher(%q) = %t, want %t", path, got, want)
		}
	}
}
