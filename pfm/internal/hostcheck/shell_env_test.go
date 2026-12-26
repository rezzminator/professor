package hostcheck

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

const betasVar = "CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS"

func shellOnlyRow(path, name string) Row {
	return warn(checkShellClaudeEnv, path,
		name+" is exported in the login shell but absent from this settings env: chats pfm mcp serve "+
			"spawns under launchd or systemd inherit no login-shell export, so they run without it "+
			"while terminal chats have it",
		`add "`+name+`" to the "env" block of `+path+" with the value your shell exports, then start a new chat")
}

func TestShellClaudeEnv(t *testing.T) {
	betas := []string{betasVar + "=1"}
	tests := []struct {
		name     string
		environ  []string
		settings string // account 1's settings.json; "" writes none
		want     func(path string) []Row
	}{
		{
			"shell-only variable warns",
			[]string{"HOME=/h", betasVar + "=1"},
			`{"env":{"CLAUDE_CODE_MAX_WEB_SEARCHES_PER_SESSION":"9"}}`,
			func(path string) []Row { return []Row{shellOnlyRow(path, betasVar)} },
		},
		{
			"anthropic variable with no settings file",
			[]string{"ANTHROPIC_BASE_URL=https://gateway.example"},
			"",
			func(path string) []Row { return []Row{shellOnlyRow(path, "ANTHROPIC_BASE_URL")} },
		},
		{"variable in settings env is clean", betas, `{"env":{"` + betasVar + `":"1"}}`, nil},
		{"launch-set, empty and foreign variables are clean", []string{
			"CLAUDE_CONFIG_DIR=/h/.cc/1", "CLAUDE_CODE_AUTO_COMPACT_WINDOW=50000",
			"CLAUDE_CODE_ENABLE_FUNCTION_HOOKS=1", betasVar + "=", "PATH=/usr/bin", "NOT_CLAUDE_X=1",
		}, "", nil},
		{"inherited runtime variables are not warned about", []string{
			betasVar + "=1", "CLAUDE_CODE_BRIDGE_SESSION_ID=session", "CLAUDE_CODE_ENTRYPOINT=cli",
			"CLAUDE_CODE_EXECPATH=/opt/claude", "CLAUDE_CODE_MESSAGING_SOCKET=/tmp/session.sock",
			"CLAUDE_CODE_MESSAGING_TOKEN=secret", "CLAUDE_CODE_SESSION_ATTENDED=1", "CLAUDE_PID=123",
			"CLAUDE_EFFORT=high",
		}, "", func(path string) []Row { return []Row{shellOnlyRow(path, betasVar)} }},
		{
			"inside a chat is not checked",
			[]string{"CLAUDECODE=1", betasVar + "=1"},
			"",
			func(string) []Row {
				return []Row{{
					Skipped, checkShellClaudeEnv, "login shell",
					"not checked: pfm runs inside a Claude Code chat (CLAUDECODE is set), " +
						"whose environment is the chat's, not the login shell's",
					"run pfm doctor from a terminal to compare the login shell's " + familyText() +
						" exports with each account's settings env",
				}}
			},
		},
		{"unparsable settings", betas, `{"env":`, func(path string) []Row {
			return []Row{warn(checkShellClaudeEnv, path,
				"cannot parse "+path+": unexpected end of JSON input — which variables its env carries is unknown",
				"repair the JSON in "+path+", then rerun pfm doctor")}
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			env := fixtureEnv(t)
			env.Environ = test.environ
			path := filepath.Join(env.Accounts[0].ConfigDir, "settings.json")
			if test.settings != "" {
				writeFile(t, path, test.settings)
			}
			var want []Row
			if test.want != nil {
				want = test.want(path)
			}
			assertRows(t, detect(t, checkShellClaudeEnv, env), want...)
		})
	}
	t.Run("unreadable settings", func(t *testing.T) {
		env := fixtureEnv(t)
		env.Environ = betas
		path := filepath.Join(env.Accounts[0].ConfigDir, "settings.json")
		makeDir(t, path)
		assertUnreadable(t, detect(t, checkShellClaudeEnv, env), checkShellClaudeEnv, path, syscall.EISDIR)
	})
	t.Run("accounts sharing one settings file get one row", func(t *testing.T) {
		env := fixtureEnv(t)
		env.Environ = betas
		first := env.Accounts[0]
		path := filepath.Join(first.ConfigDir, "settings.json")
		writeFile(t, path, `{}`)
		second := first
		second.ID, second.ConfigDir = 2, filepath.Join(env.Home, ".cc", "2")
		makeDir(t, second.ConfigDir)
		if err := os.Symlink(path, filepath.Join(second.ConfigDir, "settings.json")); err != nil {
			t.Fatal(err)
		}
		env.Accounts = append(env.Accounts, second)
		assertRows(t, detect(t, checkShellClaudeEnv, env), shellOnlyRow(path, betasVar))
	})
}
