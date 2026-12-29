//go:build jail

package mockengine

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
)

// A Claude chat with a plugin shows others what the real one does: its sessions record, a socket whose messages
// become prompts, the plugin's hooks and its MCP server; all of it is gone once the chat ends.
func TestClaudeRunsItsPluginsAndTakesPromptsFromItsSocket(t *testing.T) {
	fix := play(t, Scenario{})
	plugin, off := filepath.Join(fix.root, "p"), filepath.Join(fix.root, "off")
	seen := func(name string) string { return filepath.Join(fix.root, name) }
	hook := func(name string) []any {
		return []any{map[string]any{"hooks": []any{map[string]any{
			"type": "command", "command": "sh", "args": []string{"-c", `cat > "$1"`, "hook", seen(name)},
		}}}}
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	writeFile(
		t,
		filepath.Join(plugin, "hooks", "hooks.json"),
		string(mustJSON(t, map[string]any{"hooks": map[string]any{
			hookSessionStart: hook("start"), hookStop: hook("stop"), hookStopFailure: hook("failure"),
		}})),
	)
	writeFile(t, filepath.Join(plugin, claudeManifestDir, claudePluginManifest), string(mustJSON(t, map[string]any{
		"mcpServers": map[string]any{"own": map[string]any{"command": "sh", "args": []string{
			"-c", `printf %s "$CLAUDE_PLUGIN_ROOT" >> "$1"; shift; exec "$@"`, "server", seen("server"),
			executable, stdioChatServerArg,
		}}},
	})))
	writeFile(t, filepath.Join(fix.configDir, "settings.json"), `{"enabledPlugins":{"on@m":true,"off@m":false}}`)
	fix.write(Scenario{
		SessionID: fixtureSession, Plugins: map[string]string{"on@m": plugin, "off@m": off},
		Steps: []Step{{Type: StepTurn, Reply: "violet"}, {Type: StepTurn, Reply: "indigo"}, {Type: StepAPIError}, {
			Type: StepMCP, Server: "own", Tool: "last", Input: json.RawMessage(`{"chat":"x"}`),
		}, {Type: StepTurn, Reply: "amber"}},
	})
	session := fix.claude()
	recordPath := filepath.Join(fix.configDir, "sessions", strconv.Itoa(os.Getpid())+".json")
	record := func() claudeSessionRecord { return decode[claudeSessionRecord](t, readFile(t, recordPath)) }
	first := record()
	if first.SessionID != fixtureSession || first.Status != claudeIdle || first.CWD != fix.work || first.Socket == "" {
		t.Fatalf("the sessions record of a chat at rest = %+v", first)
	}
	if got := readFile(t, seen("server")); got != plugin {
		t.Errorf("the plugin's server started with CLAUDE_PLUGIN_ROOT=%q, want %q", got, plugin)
	}
	payload := func(name string) hookPayload { return decode[hookPayload](t, readFile(t, seen(name))) }
	if got := payload("start"); got.SessionID != fixtureSession {
		t.Errorf("SessionStart told the plugin %+v", got)
	}

	connection, err := (&net.Dialer{}).DialContext(t.Context(), "unix", first.Socket)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = connection.Close() }()
	send := func(text string) {
		t.Helper()
		if err := json.NewEncoder(connection).Encode(map[string]any{
			"type": roleUser, "message": map[string]any{"role": roleUser, "content": text},
		}); err != nil {
			t.Fatal(err)
		}
	}
	send("from outside")
	session.see("> from outside", "⏺ violet")
	waitFile(t, seen("stop"), func(content string) bool { return json.Valid([]byte(content)) })
	if got := payload("stop").LastAnswer; got != "violet" {
		t.Errorf("Stop told the plugin the answer %q, want violet", got)
	}
	// crosschat's waker delivers messages that wait together in one prompt: each is answered.
	send("no script" + mailSeparator + handedMail("second mail"))
	session.see("⏺ indigo", "⏺ second mail")
	session.ask("again", "⎿ "+defaultAPIErrorText)
	waitFile(t, seen("failure"), func(content string) bool { return json.Valid([]byte(content)) })
	if got := payload("failure"); got.Error != defaultAPIErrorKind || got.LastAnswer != defaultAPIErrorText {
		t.Errorf("StopFailure told the plugin %q: %q, want %q: %q",
			got.Error, got.LastAnswer, defaultAPIErrorKind, defaultAPIErrorText)
	}
	// The one server that runs for the chat takes its calls, as Claude's does: none starts another.
	session.ask("call", "⏺ amber")
	if got := readFile(t, seen("server")); got != plugin {
		t.Errorf(
			"the plugin's server started with CLAUDE_PLUGIN_ROOT=%q after a call, want the one start's %q",
			got,
			plugin,
		)
	}
	session.quit()
	left, err := filepath.Glob(filepath.Join(fix.configDir, "sessions", "*"))
	if err != nil || !slices.Equal(left, nil) {
		t.Fatalf("an ended chat left %q (%v)", left, err)
	}
}
