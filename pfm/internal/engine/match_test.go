package engine

import "testing"

func TestMatchCommandLiteralVerdicts(t *testing.T) {
	tests := []struct {
		id           ID
		argv         []string
		versionNamed bool
		binaries     []string
		want         bool
	}{
		{id: Claude, argv: []string{"claude"}, want: true},
		{id: Claude, argv: []string{"/opt/claude/versions/2.5.11"}, want: true},
		{
			id:   Claude,
			argv: []string{"/opt/lib/node_modules/@anthropic-ai/claude-code/bin/claude.exe", "--session-id", "s1"},
			want: true,
		},
		{id: Claude, argv: []string{"/opt/lib/node_modules/other/bin/claude.exe"}, want: false},
		{id: Claude, argv: []string{"2.5.11"}, versionNamed: true, want: true},
		{id: Claude, argv: []string{"2.5.11"}, want: false},
		{id: Claude, argv: []string{"claude bg-spare", "--bg-spare", "/tmp/claim.sock"}, want: true},
		{id: Claude, argv: []string{"claude bg-pty-host", "--bg-pty-host", "/tmp/pty.sock"}, want: false},
		{id: Codex, argv: []string{"claude bg-spare"}, want: false},
		{id: Claude, argv: []string{"vim"}, want: false},
		{id: Claude, argv: []string{}, want: false},
		{id: Claude, argv: []string{"v2.5"}, versionNamed: true, want: false},
		{id: Claude, argv: []string{"/usr/local/bin/cc-wrapper"}, binaries: []string{"/opt/x/cc-wrapper"}, want: true},
		{id: Codex, argv: []string{"codex"}, want: true},
		{id: Codex, argv: []string{"claude"}, want: false},
		{id: OpenCode, argv: []string{"/opt/opencode/bin/opencode"}, want: true},
		{id: OMP, argv: []string{"/opt/bin/omp", "--resume", "x"}, want: true},
		{id: OMP, argv: []string{"omp: idle interpreter"}, want: false},
	}
	for _, tc := range tests {
		if got := MatchCommand(tc.id, tc.argv, tc.versionNamed, tc.binaries...); got != tc.want {
			t.Errorf(
				"MatchCommand(%s, %q, versionNamed=%t, binaries=%q) = %t, want %t",
				tc.id,
				tc.argv,
				tc.versionNamed,
				tc.binaries,
				got,
				tc.want,
			)
		}
	}
}
