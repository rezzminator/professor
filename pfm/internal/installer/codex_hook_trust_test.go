package installer

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// ruleHooksFile is a hooks.json as `engine-sync global` leaves it beside a
// personal Stop hook, with a foreign PreToolUse entry that names the same
// program and verb but is not engine-sync's command.
func ruleHooksFile(t *testing.T, home, account, claudeDir string) string {
	t.Helper()
	binary := home + "/.local/share/engine-sync/bin/engine-sync"
	command := "'" + binary + "' hook codex rules '" + account + "' '" + claudeDir + "'; exit 0"
	post := `[ -z "$(ls -A '` + home + `/.local/state/engine-sync/rules/waiting' 2>/dev/null)" ] || ` + command
	group := func(matcher, command string) map[string]any {
		entry := map[string]any{"hooks": []any{map[string]any{"type": "command", "command": command, "timeout": 10}}}
		if matcher != "" {
			entry["matcher"] = matcher
		}
		return entry
	}
	raw, err := json.Marshal(map[string]any{"hooks": map[string]any{
		"SessionStart": []any{group("", command)},
		"PreToolUse": []any{
			group("Bash|apply_patch", command+" --foreign"),
			group("Bash|apply_patch", command),
		},
		"PostToolUse": []any{group("Bash|apply_patch", post)},
		"PostCompact": []any{group("", command)},
		"Stop":        []any{group("", "echo personal")},
	}})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

type ruleTrustStage struct {
	home, account, listing, requestLog string
	server                             *codexAppServer
}

func stageRuleTrust(t *testing.T) ruleTrustStage {
	t.Helper()
	// Physical, as engine-sync writes the Claude config dir.
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	stage := ruleTrustStage{
		home: home, account: filepath.Join(home, ".codex"),
		listing: filepath.Join(home, "hooks-listing.jsonl"), requestLog: filepath.Join(home, "app-server.log"),
	}
	hooks := ruleHooksFile(t, home, stage.account, filepath.Join(home, ".claude"))
	writeFixture(t, filepath.Join(stage.account, "hooks.json"), hooks)
	installed, _, _, err := updateCodexHooks(fixtureRetiredHooks, []byte(hooks), home, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, stage.listing, nativeListing(t, stage.account, installed))
	stage.server = &codexAppServer{FakeRunner: &deps.FakeRunner{}, listing: stage.listing, requestLog: stage.requestLog}
	return stage
}

func (stage ruleTrustStage) run(t *testing.T, mode Mode) string {
	t.Helper()
	var transcript bytes.Buffer
	install := resumeUnkillEngine(stage.home, stage.account, filepath.Join(stage.home, "fake-codex"), mode, &transcript)
	install.options.ConfigDir = filepath.Join(stage.home, ".claude")
	install.options.ProcessRunner = stage.server
	install.options.Env = &paths.MapEnv{HomeDir: stage.home}
	if err := install.wireCodexHooks(); err != nil {
		t.Fatalf("%v\n%s", err, transcript.String())
	}
	if len(install.deferred) != 0 {
		t.Fatalf("deferred: %v\n%s", install.deferred, transcript.String())
	}
	return transcript.String()
}

// recordedPlaces is the receipt's keys less the account's hooks.json path,
// sorted, of the keys naming a rule-delivery place.
func (stage ruleTrustStage) recordedPlaces(t *testing.T) (rules []string, total int) {
	t.Helper()
	var receipt map[string]string
	raw := readFixture(t, filepath.Join(stage.account, ".professor-hook-trust.json"))
	if err := json.Unmarshal([]byte(raw), &receipt); err != nil {
		t.Fatal(err)
	}
	listed := readFixture(t, stage.listing)
	for key := range receipt {
		for _, line := range strings.Split(listed, "\n") {
			if strings.Contains(line, `"key":"`+key+`"`) && strings.Contains(line, "hook codex rules") {
				rules = append(rules, strings.TrimPrefix(key, stage.account+"/hooks.json:"))
			}
		}
	}
	sort.Strings(rules)
	return rules, len(receipt)
}

// Install trusts exactly engine-sync's four entries beside pfm's thirteen, a
// repeat changes nothing, and uninstall takes their trust back.
func TestCodexRuleHooksAreTrustedExactlyAndOnce(t *testing.T) {
	t.Parallel()
	stage := stageRuleTrust(t)
	stage.run(t, ModeApply)
	want := []string{"post_compact:0:0", "post_tool_use:0:0", "pre_tool_use:1:0", "session_start:0:0"}
	if got, total := stage.recordedPlaces(t); !slices.Equal(got, want) || total != 17 {
		t.Fatalf("rule places=%v of %d receipt rows, want %v of 17", got, total, want)
	}
	files := func() string {
		return readFixture(t, filepath.Join(stage.account, "hooks.json")) +
			readFixture(t, filepath.Join(stage.account, ".professor-hook-trust.json"))
	}
	before, writes := files(), strings.Count(readFixture(t, stage.requestLog), "config/value/write")
	again := stage.run(t, ModeApply)
	if strings.Contains(again, "change  ") || files() != before ||
		strings.Count(readFixture(t, stage.requestLog), "config/value/write") != writes ||
		!slices.Equal(stage.ruleLines(again), []string{
			"  ok      rule-delivery-PostCompact hook trusted in ACCOUNT",
			"  ok      rule-delivery-PostToolUse hook trusted in ACCOUNT",
			"  ok      rule-delivery-PreToolUse hook trusted in ACCOUNT",
			"  ok      rule-delivery-SessionStart hook trusted in ACCOUNT",
		}) {
		t.Fatalf("a second install changed something:\n%s", again)
	}
	stage.run(t, ModeUninstall)
	if _, err := os.Stat(filepath.Join(stage.account, ".professor-hook-trust.json")); !os.IsNotExist(err) {
		t.Fatalf("hook trust receipt survived uninstall: %v", err)
	}
}

// ruleLines is the transcript's rule-delivery lines, sorted.
func (stage ruleTrustStage) ruleLines(transcript string) []string {
	var lines []string
	for _, line := range strings.Split(transcript, "\n") {
		if strings.Contains(line, ruleHookName) {
			lines = append(lines, strings.ReplaceAll(line, stage.account, "ACCOUNT"))
		}
	}
	sort.Strings(lines)
	return lines
}

// A rule hook turned off, or whose recorded trust was taken back, is not
// trusted again.
func TestCodexRuleHooksTheOperatorRefusedStayRefused(t *testing.T) {
	t.Parallel()
	stage := stageRuleTrust(t)
	listed := strings.Split(readFixture(t, stage.listing), "\n")
	for index, line := range listed {
		if strings.Contains(line, "/hooks.json:post_compact:0:0") {
			listed[index] = strings.Replace(line, `"enabled":true`, `"enabled":false`, 1)
		}
	}
	writeFixture(t, stage.listing, strings.Join(listed, "\n"))
	refusal := func(event, why string) string {
		return "  skip    rule-delivery-" + event + " hook trust in ACCOUNT: its operator " + why + ", left alone"
	}
	off := refusal("PostCompact", "disabled the handler")
	first := stage.ruleLines(stage.run(t, ModeApply))
	want := []string{"post_tool_use:0:0", "pre_tool_use:1:0", "session_start:0:0"}
	if got, _ := stage.recordedPlaces(t); !slices.Equal(got, want) || !slices.Equal(first, []string{off}) {
		t.Fatalf("rule places=%v lines=%q, want %v and %q", got, first, want, off)
	}
	if log := readFixture(t, stage.requestLog); strings.Contains(log, `post_compact:0:0\"`) ||
		!strings.Contains(log, `session_start:0:0\"`) {
		t.Fatalf("writes of the first install, post_compact disabled:\n%s", log)
	}
	// The fake trusts what its log wrote: an emptied log is every trust taken back.
	writeFixture(t, stage.requestLog, "")
	second := stage.ruleLines(stage.run(t, ModeApply))
	refused := []string{
		off,
		refusal("PostToolUse", "took the trust back"),
		refusal("PreToolUse", "took the trust back"),
		refusal("SessionStart", "took the trust back"),
	}
	if !slices.Equal(second, refused) {
		t.Fatalf("rule lines after the trust was taken back:\n%q\nwant:\n%q", second, refused)
	}
	for _, place := range append(want, "post_compact:0:0") {
		if log := readFixture(t, stage.requestLog); strings.Contains(log, place+`\"`) {
			t.Fatalf("a refused rule hook %s was written again:\n%s", place, log)
		}
	}
}

// The entries pfm expects are engine-sync's bytes; one differing is reported.
func TestCodexRuleHookCommandsAreExactAndAMismatchIsReported(t *testing.T) {
	t.Parallel()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "o'brien")
	claude := filepath.Join(home, "claude-real")
	if err := os.MkdirAll(claude, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(claude, filepath.Join(home, ".claude")); err != nil {
		t.Fatal(err)
	}
	escaped := root + `/o'\''brien`
	command := "'" + escaped + "/.local/share/engine-sync/bin/engine-sync' hook codex rules '/codex' '" +
		escaped + "/claude-real'; exit 0"
	for _, row := range []struct {
		name, state string
		env         map[string]string
	}{
		{"home default", escaped + "/.local/state/engine-sync", nil},
		{"XDG state home", "/xdg/engine-sync", map[string]string{"XDG_STATE_HOME": "/xdg"}},
		{"engine-sync state", "/own", map[string]string{"XDG_STATE_HOME": "/xdg", "ENGINE_SYNC_STATE": "/own"}},
	} {
		hooks := codexRuleHooks(
			&paths.MapEnv{HomeDir: home, Values: row.env}, home, "/codex", filepath.Join(home, ".claude"),
		)
		var got []string
		for _, hook := range hooks {
			got = append(got, hook.Event+" "+hook.Matcher+" "+hook.Command)
		}
		want := []string{
			"SessionStart  " + command,
			"PreToolUse Bash|apply_patch " + command,
			`PostToolUse Bash|apply_patch [ -z "$(ls -A '` + row.state + `/rules/waiting' 2>/dev/null)" ] || ` + command,
			"PostCompact  " + command,
		}
		if !slices.Equal(got, want) {
			t.Fatalf("%s: entries\n%q\nwant\n%q", row.name, got, want)
		}
	}
	stage := stageRuleTrust(t)
	hooksFile := filepath.Join(stage.account, "hooks.json")
	writeFixture(t, hooksFile, strings.Replace(readFixture(t, hooksFile), "[ -z ", "[ -n ", 1))
	transcript := stage.run(t, ModeApply)
	unmatched := "rule hook trust not recorded for PostToolUse in " + hooksFile +
		": its command is not the one this pfm expects of engine-sync"
	if !strings.Contains(transcript, unmatched) {
		t.Fatalf("no line %q in:\n%s", unmatched, transcript)
	}
}
