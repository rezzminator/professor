package link

import "testing"

func TestErrorMessage(t *testing.T) {
	rows := []struct {
		err  *Error
		want string
	}{
		{
			&Error{
				Link:   "devbox",
				Kind:   KindUnreachable,
				Detail: "ssh: connect to host devbox port 22: Connection refused",
			},
			"devbox: unreachable (ssh: connect to host devbox port 22: Connection refused)",
		},
		{&Error{Link: "devbox", Kind: KindTimeout}, "devbox: timed out"},
		{
			&Error{Link: "devbox", Kind: KindProtocol, Remote: 2},
			"devbox runs link protocol 2, this machine 1: update pfm here",
		},
		{
			&Error{Link: "devbox", Kind: KindProtocol, Remote: 0},
			"devbox runs no link protocol, this machine 1: update pfm on devbox",
		},
	}
	for _, row := range rows {
		if got := row.err.Error(); got != row.want {
			t.Errorf("Error() = %q, want %q", got, row.want)
		}
	}
}

func TestClassifySSH(t *testing.T) {
	rows := []struct {
		stderr string
		want   string
	}{
		{
			"ssh: connect to host devbox port 22: Connection refused\n",
			"devbox: unreachable (ssh: connect to host devbox port 22: Connection refused)",
		},
		{
			"Warning: x\nop@devbox: Permission denied (publickey).\n",
			"devbox: auth failed (op@devbox: Permission denied (publickey).)",
		},
		{"Host key verification failed.\n", "devbox: auth failed (Host key verification failed.)"},
		{
			"ssh: connect to host devbox port 22: Operation timed out\n",
			"devbox: timed out (ssh: connect to host devbox port 22: Operation timed out)",
		},
		{"", "devbox: unreachable (ssh exited 255)"},
	}
	for _, row := range rows {
		if got := classifySSH("devbox", row.stderr).Error(); got != row.want {
			t.Errorf("classifySSH(%q) = %q, want %q", row.stderr, got, row.want)
		}
	}
}
