package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestChatSwitchRefusals: `pfm chat switch` needs exactly one target and
// words a target nothing answers to as one line; `pfm chat new --switch`
// refuses --attach and --await as a usage error, and without a name it opens
// a fresh chat as a person would, so a flag or prompt only a headless launch
// needs is one line.
func TestChatSwitchRefusals(t *testing.T) {
	const newUsage = "usage: pfm chat new [--name NAME] [--engine cc|cx|ox|om] [--cwd DIR] " +
		"[--backend auto|tmux|herdr] [--account N] [--cache 1h|5m] [--model M] [--effort E] " +
		"[--prompt-file PATH] [--agent-role ROLE] [--harness-prompt PATH] " +
		"[--await [--timeout SECS] [--settle SECS] [--progress]] [--attach] [--switch] [prompt]"
	for _, tc := range []struct {
		name       string
		args       []string
		openCode   bool // an OpenCode account is on this machine
		wantCode   int
		wantStderr string
	}{
		{name: "no target", args: []string{"chat", "switch"}, wantCode: 2, wantStderr: "usage: pfm chat switch <target>\n"},
		{
			name: "two targets", args: []string{"chat", "switch", "alpha", "beta"},
			wantCode: 2, wantStderr: "usage: pfm chat switch <target>\n",
		},
		{
			name: "no such chat", args: []string{"chat", "switch", "no-such-chat"},
			wantCode: 4, wantStderr: "pfm chat switch: no chat named \"no-such-chat\"\n",
		},
		{
			name: "with attach", args: []string{"chat", "new", "--switch", "--attach"},
			wantCode: 2, wantStderr: newUsage + "\n",
		},
		{
			name: "with await", args: []string{"chat", "new", "--switch", "--await"},
			wantCode: 2, wantStderr: newUsage + "\n",
		},
		{
			name: "unnamed with a model", args: []string{"chat", "new", "--switch", "--model", "opus", "--cwd", "{dir}"},
			wantCode: 2, wantStderr: "pfm chat switch: pfm chat new: --switch without --name takes no --model\n",
		},
		{
			name: "unnamed with a prompt", args: []string{"chat", "new", "--switch", "--cwd", "{dir}", "", "hello"},
			wantCode: 2, wantStderr: "pfm chat switch: pfm chat new: --switch without --name takes no prompt\n",
		},
		{
			// OpenCode off Herdr runs no headless chat, but the new-chat row opens there.
			name: "unnamed OpenCode on tmux with a model",
			args: []string{
				"chat", "new", "--engine", "ox", "--backend", "tmux", "--switch", "--model", "opus", "--cwd", "{dir}",
			},
			openCode:   true,
			wantCode:   2,
			wantStderr: "pfm chat switch: pfm chat new: --switch without --name takes no --model\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			jailTest(t)
			serveCrosschat(t, emptyCrosschat)
			dir := t.TempDir()
			if tc.openCode {
				openCodeRoot := t.TempDir()
				if err := os.WriteFile(filepath.Join(openCodeRoot, "auth.json"), []byte("{}"), 0o600); err != nil {
					t.Fatal(err)
				}
				t.Setenv("PFM_OPENCODE_ROOT", openCodeRoot)
			}
			args := make([]string, len(tc.args))
			for index, arg := range tc.args {
				args[index] = strings.ReplaceAll(arg, "{dir}", dir)
			}
			var stdout, stderr bytes.Buffer
			code := run(args, &stdout, &stderr)
			if code != tc.wantCode || stdout.Len() != 0 || stderr.String() != tc.wantStderr {
				t.Fatalf("run(%q) code=%d stdout=%q stderr=%q\nwant code=%d stderr=%q",
					args, code, stdout.String(), stderr.String(), tc.wantCode, tc.wantStderr)
			}
		})
	}
}
