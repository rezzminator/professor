//go:build jail

package mockengine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/workbench"
)

// An OpenCode chat with crosschat's plugin staged tells one watch what it does and types what the watch sends.
func TestOpenCodePlaysCrosschatsPlugin(t *testing.T) {
	fix := newFixture(t)
	fix.write(Scenario{
		Plugins: map[string]string{crosschatPlugin: fix.root}, Pane: openCodeShapes,
		Steps: []Step{{Type: StepTurn, Reply: "violet"}},
	})
	lines := filepath.Join(fix.root, "lines")
	script := "#!/bin/sh\necho \"$*\" | sed 's/[0-9][0-9]*$/PID/' > '" + lines + "'\n" +
		`echo '{"op":"inject","id":1,"text":"from outside"}'` + "\n" +
		`echo '{"op":"do","id":2,"kind":"rename","arg":"Fix login"}'` + "\n" +
		`echo '{"op":"do","id":3,"kind":"interrupt"}'` + "\n" +
		"cat >> '" + lines + "'\n"
	if err := os.MkdirAll(filepath.Join(fix.root, "libexec"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := testjail.WriteExecutable(
		filepath.Join(fix.root, "libexec", "crosschat"),
		[]byte(script),
		0o700,
	); err != nil {
		t.Fatal(err)
	}
	staged := filepath.Join(fix.home, ".config", "opencode", "plugins", openCodeCrosschat)
	if err := os.MkdirAll(filepath.Dir(staged), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := workbench.StageOpenCodeCrosschatPlugin(
		staged,
		filepath.Join(fix.configDir, "installed.json"),
	); err != nil {
		t.Fatal(err)
	}
	session := fix.startTUI("opencode", []string{fix.work, "--session", fixtureOpenCodeSession},
		map[string]string{"CROSSCHAT_CHAT": "minted"})
	session.see("⏺ violet")
	waitFile(t, lines, func(content string) bool { return strings.Contains(content, `"title":"Fix login"`) })
	session.quit()
	const about = `"session":"` + fixtureOpenCodeSession + `"`
	got := readFile(t, lines)
	for _, want := range []string{
		"watch --engine opencode --host-pid PID\n",
		`{"op":"start",` + about + `,"directory":"` + fix.work + `","chat":"minted"}`,
		`{"op":"ack","id":1,"ok":true}`,
		`{"op":"prompt",` + about + `,"text":"from outside",`,
		`{"op":"stop",` + about + `,"answer":"violet"}`,
		`{"op":"title",` + about + `,"title":"Fix login","renamed":true}`,
		`{"op":"ack","id":3,"error":"the mock plays no interrupt"}`,
	} {
		if strings.Count(got, want) != 1 {
			t.Errorf("the watch was told\n%s\nwant once %s", got, want)
		}
	}
}
