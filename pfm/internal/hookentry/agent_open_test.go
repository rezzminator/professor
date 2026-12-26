package hookentry

import (
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// An agent no registry holds goes on as a chat in this terminal, in the machine's cache mode or the one asked for;
// one whose registries do not answer goes on too, on the account the picker chose.
func TestAgentOpenResumesTheAgentHere(t *testing.T) {
	for _, test := range []struct {
		name    string
		answers string // what each registry says
		flags   []string
		account string
		ttl     string
	}{
		{name: "the machine's cache mode", answers: "[]\n", account: "1", ttl: "1h"},
		{name: "a cache mode asked for", answers: "[]\n", flags: []string{"--cache", "5m"}, account: "1", ttl: "5m"},
		{name: "a registry that does not answer", answers: "no registry", flags: []string{"--account", "2"}, account: "2", ttl: "1h"},
	} {
		t.Run(test.name, func(t *testing.T) {
			rig := typeIn(t, nil)
			host := &deps.FakeRunner{}
			host.ScriptLookPath("claude", "/opt/claude", nil)
			host.ScriptStartOutput(nil, deps.StartOutput{Stdout: test.answers})
			env := &paths.MapEnv{Values: rig.env}
			words := append([]string{"--id", typedSession, "--cwd", rig.dir}, test.flags...)
			if code := agentOpenWith(
				words,
				&rig.stderr,
				rig.runtime,
				env,
				rig.fake.Runner(rig.crosschat, host),
			); code != 0 {
				t.Fatalf("agent-open = %d %q", code, rig.stderr.String())
			}
			_, values := rig.recipe(t)
			if values["CLAUDE_CONFIG_DIR"] != "{home}/.cc/"+test.account ||
				values["CACHE_LIVE_CONTROL_MAIN_TTL"] != test.ttl {
				t.Errorf("the chat starts with %v, want account %s and cache %s", values, test.account, test.ttl)
			}
			want := "crosschat new --attach --bin {launcher} --directory {dir} --engine claude "
			if got := rig.line(rig.ran); !strings.HasPrefix(got, want) ||
				!strings.Contains(
					got,
					" --first --resume --first "+typedSession+" --home {home}/.cc/"+test.account+" ",
				) {
				t.Errorf("agent-open became\n%s\nwant %s… with the session as its first words", got, want)
			}
		})
	}
}
