package config

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

func writeCodexAuthFixture(t *testing.T, home string) {
	t.Helper()
	writeFile(t, filepath.Join(home, "auth.json"),
		`{"tokens":{"access_token":"fixture-token","account_id":"fixture-account"}}`)
}

func TestLoadEngineRosterMatrixAndDefaultEngine(t *testing.T) {
	for _, row := range []struct {
		name          string
		claude, codex bool
		ask           string
		counts        EngineCounts
		engine        pfmengine.ID
		err           string
	}{
		{"0/0", false, false, "", EngineCounts{}, "", "Claude roster empty"},
		{"N/0", true, false, "", EngineCounts{pfmengine.Claude: 1}, pfmengine.Claude, ""},
		{"0/N", false, true, "", EngineCounts{pfmengine.Codex: 1}, pfmengine.Codex, ""},
		{
			"N/N", true, true, `,"ask":{"engine":"claude"}`,
			EngineCounts{pfmengine.Claude: 1, pfmengine.Codex: 1},
			pfmengine.Claude, "",
		},
	} {
		t.Run(row.name, func(t *testing.T) {
			home := t.TempDir()
			if row.codex {
				writeCodexAuthFixture(t, filepath.Join(home, ".codex"))
			}
			accounts := "[]"
			if row.claude {
				accounts = `[{"id":7,"configDir":"~/claude-seven","emoji":"C"}]`
			}
			machine := loadBody(t, home, fmt.Sprintf(`{"version":2,"accounts":%s%s}`, accounts, row.ask))
			wantEqual(t, "Engines()", machine.Engines(), row.counts)
			engine, err := machine.DefaultEngine()
			if row.err != "" {
				if err == nil || !strings.Contains(err.Error(), row.err) ||
					!strings.Contains(err.Error(), "Codex roster empty") ||
					!strings.Contains(err.Error(), "omp agent directory absent") {
					t.Fatalf("DefaultEngine()=(%q,%v), want error naming every empty roster", engine, err)
				}
				return
			}
			must(t, err)
			wantEqual(t, "DefaultEngine()", engine, row.engine)
		})
	}
}

func TestConfiguredCodexHomesAreCredentialedRosterEntriesWithPrefs(t *testing.T) {
	home := t.TempDir()
	writeCodexAuthFixture(t, filepath.Join(home, ".codex"))
	extra := filepath.Join(home, "codex-two")
	writeCodexAuthFixture(t, extra)
	machine := loadBody(t, home, `{"version":2,"accounts":[],"codex":{"binary":"codex-global",
		"homes":[{"id":2,"home":"~/codex-two","emoji":"X","prefs":{"yolo":false,"binary":"codex-two"}}]}}`)
	wantEqual(t, "CodexAccounts", machine.CodexAccounts, []CodexAccount{
		{ID: 1, Home: filepath.Join(home, ".codex"), Emoji: "🥇"},
		{ID: 2, Home: extra, Emoji: "X", Prefs: &CodexPrefs{Yolo: false, Binary: "codex-two"}},
	})
	wantEqual(t, "EffectiveCodex(2)", machine.EffectiveCodex(2), CodexPrefs{Yolo: false, Binary: "codex-two"})
	wantEqual(t, "EffectiveCodex(1)", machine.EffectiveCodex(1), CodexPrefs{Yolo: true, Binary: "codex-global"})
	wantEqual(t, "CodexAccountIDs", machine.CodexAccountIDs(), []int{1, 2})
	wantEqual(t, "CodexEmojiFor(2)", machine.CodexEmojiFor(2), "X")
}

// An explicitly present empty roster is an operator decision, not a request to rediscover
// the default home, and it survives a Marshal round trip.
func TestExplicitlyEmptyCodexHomesClearsDiscoveredDefaultAndSurvivesMarshal(t *testing.T) {
	home := t.TempDir()
	writeCodexAuthFixture(t, filepath.Join(home, ".codex"))
	machine := loadBody(t, home, `{"version":2,"accounts":[],"codex":{"homes":[]}}`)
	wantEqual(t, "CodexAccounts count", len(machine.CodexAccounts), 0)
	wantEqual(t, "Source(codex.homes)", machine.Source("codex.homes"), SourceFile)
	encoded, err := Marshal(machine, false)
	must(t, err)
	wantEqual(t, "round-trip CodexAccounts count", len(loadBody(t, home, string(encoded)).CodexAccounts), 0)
}

func TestConfiguredCodexHomeRehomesAutoDiscoveredAccount(t *testing.T) {
	for _, row := range []struct {
		name, metadata, emoji string
		prefs                 *CodexPrefs
	}{
		{"default metadata", "", DefaultEmoji(1), nil},
		{
			"explicit metadata", `,"emoji":"X","prefs":{"yolo":false,"binary":"codex-replacement"}`,
			"X", &CodexPrefs{Yolo: false, Binary: "codex-replacement"},
		},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Setenv("TMUX_TMPDIR", t.TempDir())
			home := t.TempDir()
			replacement := filepath.Join(home, "codex-replacement")
			writeCodexAuthFixture(t, filepath.Join(home, ".codex"))
			writeCodexAuthFixture(t, replacement)
			machine := loadBody(t, home, fmt.Sprintf(
				`{"version":2,"accounts":[],"codex":{"homes":[{"id":1,"home":"~/codex-replacement"%s}]}}`,
				row.metadata))
			wantEqual(t, "CodexAccounts", machine.CodexAccounts,
				[]CodexAccount{{ID: 1, Home: replacement, Emoji: row.emoji, Prefs: row.prefs}})
		})
	}
}

// The real Codex CLI writes account_id inside tokens, never at the top level of auth.json:
// a home of that shape is a credentialed account. The values are invented placeholders.
func TestCodexAuthAccountIDNestedUnderTokensIsDiscovered(t *testing.T) {
	home := t.TempDir()
	writeFile(t, filepath.Join(home, ".codex", "auth.json"), `{
  "auth_mode": "chatgpt",
  "OPENAI_API_KEY": null,
  "tokens": {
    "id_token": "regression-id-token",
    "access_token": "regression-access-token",
    "refresh_token": "regression-refresh-token",
    "account_id": "regression-account-id"
  },
  "last_refresh": "2026-01-01T00:00:00Z"
}`)
	machine := loadBody(t, home, `{"version":2,"accounts":[],"ask":{"engine":"codex"}}`)
	wantEqual(t, "Engines()", machine.Engines(), EngineCounts{pfmengine.Codex: 1})
	engine, err := machine.DefaultEngine()
	must(t, err)
	wantEqual(t, "DefaultEngine()", engine, pfmengine.Codex)
}
