package claudelaunch

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/paths"
)

func TestReadKeptChoicesTakesThePersonsWords(t *testing.T) {
	home := t.TempDir()
	generated := filepath.Join(paths.ClaudeMCPConfigDir(home), "claude-mcp-1.json")
	for _, tc := range []struct {
		name string
		args []string
		want KeptChoices
	}{
		{name: "nothing"},
		{
			name: "pfm's own words",
			args: []string{
				"--resume", "id", "--name", "n", "--mcp-config", generated, "--settings", "{}",
				"--allow-dangerously-skip-permissions", "--permission-mode", "plan",
			},
		},
		{
			name: "a tier, inline and apart", args: []string{"--model=opus", "--effort", "max"},
			want: KeptChoices{Model: "opus", Effort: "max"},
		},
		{
			name: "the person's own files", args: []string{"--mcp-config", "/own.json", "--system-prompt-file", "/role.md"},
			want: KeptChoices{PromptFile: "/role.md", Args: []string{"--mcp-config", "/own.json"}},
		},
		{
			name: "an unknown flag, a prompt, what follows --",
			args: []string{"--mystery", "value", "prompt", "--verbose", "--", "--model", "opus"},
			want: KeptChoices{
				Args:    []string{"--verbose"},
				Dropped: []string{"saved launch flag --mystery is not one a relaunch keeps; dropped"},
			},
		},
		{name: "a flag without its value", args: []string{"--add-dir"}},
	} {
		if got := ReadKeptChoices(tc.args, home); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: ReadKeptChoices(%q) = %+v, want %+v", tc.name, tc.args, got, tc.want)
		}
	}
}
