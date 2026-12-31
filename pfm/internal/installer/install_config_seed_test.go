package installer

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The seed a first install writes leaves out the new claude keys a pfm of the
// last release refuses (remoteControl, pluginCheckoutRoot, plugins, costLedger, statusLine, settings, and the
// top-level envs, harnessPrompt and herdr, doctor.agentTools, chat.memoryLimitGB and omp.settings) while they sit at their defaults, exactly as `pfm config init` does
// (marshalClaude); the example file itself keeps them, for its parity test.
func TestInstallConfigSeedOmitsDefaultKeysAnOlderPfmRefuses(t *testing.T) {
	_, source, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("find test source")
	}
	example, err := os.ReadFile(filepath.Join(filepath.Dir(source), "..", "..", "..", "example.pfm.config.json"))
	must(t, err)
	document, claude := installSeedClaude(t, example)
	for _, key := range []string{"remoteControl", "pluginCheckoutRoot", "pluginSource", "plugins", "costLedger", "settings", "statusLine"} {
		if _, present := claude[key]; present {
			t.Errorf("the seed keeps claude.%s at its default", key)
		}
	}
	for _, key := range []string{"envs", "harnessPrompt", "herdr", "installPing"} {
		if _, present := document[key]; present {
			t.Errorf("the seed keeps %s at its default", key)
		}
	}
	var doctor map[string]json.RawMessage
	if err := json.Unmarshal(document["doctor"], &doctor); err != nil {
		t.Fatalf("seed doctor block %s: %v", document["doctor"], err)
	}
	if _, present := doctor["agentTools"]; present || string(doctor["ignoreWarnings"]) != "[]" {
		t.Errorf("the seed doctor block = %s, want agentTools left out and ignoreWarnings kept", document["doctor"])
	}
	if got := strings.Join(
		strings.Fields(string(document["chat"])),
		"",
	); got != `{"backend":"auto","herdrTabStatus":"emoji"}` {
		t.Errorf("the seed chat block = %s, want memoryLimitGB alone left out", got)
	}
	if got := strings.Join(strings.Fields(string(document["omp"])), ""); got != `{"binary":"omp"}` {
		t.Errorf("the seed omp block = %s, want settings alone left out", got)
	}
	if string(document["version"]) != "2" {
		t.Errorf("the seed lost its version: %s", document["version"])
	}
	if string(claude["permissionMode"]) != `"bypass"` || string(claude["binary"]) != `"claude"` {
		t.Errorf("the seed lost the other claude keys: %s", claude)
	}
}

// A value the example sets away from its default is kept.
func TestInstallConfigSeedKeepsNonDefaultNewKeys(t *testing.T) {
	document, claude := installSeedClaude(
		t,
		[]byte(`{"version":2,"installPing":false,"chat":{"memoryLimitGB":12},"envs":{"TEAM_MODE":"strict"},`+
			`"harnessPrompt":{"replace":"team.md"},"herdr":{"keys":{"close_pane":null}},"doctor":{"agentTools":[]},`+
			`"omp":{"settings":{"task.maxConcurrency":8}},"claude":{"settings":{"cleanupPeriodDays":30},"costLedger":false,`+
			`"plugins":["thinking-harder"],"pluginSource":"checkout","remoteControl":false,"statusLine":"~/bin/quota-statusline","theme":null}}`),
	)
	for key, want := range map[string]string{
		"envs": `{"TEAM_MODE":"strict"}`, "harnessPrompt": `{"replace":"team.md"}`, "herdr": `{"keys":{"close_pane":null}}`,
		"installPing": "false", "chat": `{"memoryLimitGB":12}`, "doctor": `{"agentTools":[]}`,
		"omp": `{"settings":{"task.maxConcurrency":8}}`,
	} {
		if got := strings.Join(strings.Fields(string(document[key])), ""); got != want {
			t.Errorf("seed %s = %q, want %q", key, got, want)
		}
	}
	for key, want := range map[string]string{
		"settings": `{"cleanupPeriodDays":30}`, "costLedger": "false", "plugins": `["thinking-harder"]`,
		"remoteControl": "false", "pluginSource": `"checkout"`, "statusLine": `"~/bin/quota-statusline"`,
	} {
		if got := strings.Join(strings.Fields(string(claude[key])), ""); got != want {
			t.Errorf("seed claude.%s = %q, want %q", key, got, want)
		}
	}
	// herdr.settings away from pfm's shipped Herdr settings keeps the herdr block, herdr.keys unset.
	document, _ = installSeedClaude(t, []byte(`{"version":2,"herdr":{"keys":null,"settings":{"onboarding":true}},`+
		`"claude":{"theme":null}}`))
	if got, want := strings.Join(
		strings.Fields(string(document["herdr"])),
		"",
	), `{"keys":null,"settings":{"onboarding":true}}`; got != want {
		t.Errorf("seed herdr = %q, want %q", got, want)
	}
}

// snapshotTree records every path under root with its mode and content, so a read-only call can be proven to leave the tree as it was.
func snapshotTree(t *testing.T, root string) map[string]string {
	t.Helper()
	snapshot := make(map[string]string)
	err := filepath.WalkDir(root, func(path string, _ os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == root {
			return nil
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			snapshot[relative] = fmt.Sprintf("symlink:%o:%s", info.Mode().Perm(), target)
		case info.IsDir():
			snapshot[relative] = fmt.Sprintf("dir:%o", info.Mode().Perm())
		default:
			content, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			snapshot[relative] = fmt.Sprintf("file:%o:%x", info.Mode().Perm(), content)
		}
		return nil
	})
	must(t, err)
	return snapshot
}
