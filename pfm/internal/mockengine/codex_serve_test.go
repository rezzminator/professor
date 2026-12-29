package mockengine

import "testing"

// Only a unix:// value of the named flag is a listening or remote socket.
func TestCodexUnixAddress(t *testing.T) {
	for _, test := range []struct {
		name string
		args []string
		flag string
		want string
	}{
		{"listen", []string{"app-server", "--listen", "unix:///s/a.sock"}, "--listen", "/s/a.sock"},
		{"remote", []string{"--remote", "unix:///s/a.sock"}, "--remote", "/s/a.sock"},
		{"the other flag", []string{"--remote", "unix:///s/a.sock"}, "--listen", ""},
		{"another scheme", []string{"--listen", "stdio://"}, "--listen", ""},
		{"a flag with no value", []string{"--listen"}, "--listen", ""},
		{"nothing", nil, "--listen", ""},
	} {
		if got := codexUnixAddress(test.args, test.flag); got != test.want {
			t.Errorf("%s: codexUnixAddress = %q, want %q", test.name, got, test.want)
		}
	}
}
