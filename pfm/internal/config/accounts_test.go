package config

import (
	"path/filepath"
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

func TestImplicitAccount(t *testing.T) {
	for _, tc := range []struct {
		name     string
		accounts []Account
		want     int
	}{
		{"empty roster", nil, 1},
		{"no ID 1", []Account{{ID: 7}, {ID: 2}}, 7},
		{"ID 1 not first", []Account{{ID: 7}, {ID: 1}}, 1},
	} {
		machine := Config{Accounts: tc.accounts}
		wantEqual(t, tc.name, machine.ImplicitAccount(), tc.want)
	}
}

// Without an owner the implicit account answers, and no account owns the directory.
func TestAccountForConfigDir(t *testing.T) {
	home := t.TempDir()
	machine := Config{Accounts: []Account{
		{ID: 7, ConfigDir: filepath.Join(home, "seven")},
		{ID: 1, ConfigDir: filepath.Join(home, "one")},
	}}
	for _, dir := range []string{"", filepath.Join(home, "elsewhere")} {
		wantEqual(t, "AccountForConfigDir("+dir+")", machine.AccountForConfigDir(dir), 1)
		wantEqual(t, "AccountOwningConfigDir("+dir+")", machine.AccountOwningConfigDir(dir), 0)
	}
	wantEqual(t, "AccountForConfigDir(seven)", machine.AccountForConfigDir(filepath.Join(home, "seven")), 7)
}

// TestAccountProjectionsFollowTheRoster pins every per-engine projection of the
// roster, and the zero answers with an engine that has no accounts.
func TestAccountProjectionsFollowTheRoster(t *testing.T) {
	machine := Config{
		Accounts:         []Account{{ID: 1, Emoji: "🥇"}, {ID: 2, Emoji: "·"}},
		CodexAccounts:    []CodexAccount{{ID: 3, Home: "/c/codex-3", Emoji: "🟢"}, {ID: 4, Home: "/c/codex-4"}},
		OpenCodeAccounts: []OpenCodeAccount{{ID: 5}},
		OMPAccounts:      []OMPAccount{{ID: 6, Home: "/c/omp"}},
	}
	wantEqual(t, "CodexHomes()", machine.CodexHomes(), []string{"/c/codex-3", "/c/codex-4"})
	wantEqual(t, "PrimaryCodexAccount()", machine.PrimaryCodexAccount(), 3)
	wantEqual(t, "OpenCodeAccountIDs()", machine.OpenCodeAccountIDs(), []int{5})
	wantEqual(t, "PrimaryOpenCodeAccount()", machine.PrimaryOpenCodeAccount(), 5)
	wantEqual(t, "OMPAccountIDs()", machine.OMPAccountIDs(), []int{6})
	wantEqual(t, "PrimaryOMPAccount()", machine.PrimaryOMPAccount(), 6)
	wantEqual(t, "OMPAccountOwningHome()", machine.OMPAccountOwningHome("/c/omp/"), 6)
	wantEqual(t, "OMPAccountOwningHome(other)", machine.OMPAccountOwningHome("/c/other"), 0)
	for engine, want := range map[pfmengine.ID]int{
		pfmengine.Claude: 2, pfmengine.Codex: 2, pfmengine.OpenCode: 1, pfmengine.OMP: 1,
	} {
		wantEqual(t, "AccountChoices("+string(engine)+")", machine.AccountChoices(engine), want)
	}
	emojis := machine.AccountEmojis()
	if len(emojis) != 2 || emojis[1] != machine.EmojiFor(1) || emojis[2] != machine.EmojiFor(2) {
		t.Errorf("AccountEmojis() = %v", emojis)
	}
	if got := machine.CodexAccountEmojis(); len(got) != 2 || got[3] != machine.CodexEmojiFor(3) {
		t.Errorf("CodexAccountEmojis() = %v", got)
	}
	for _, emoji := range machine.LabelEmojis() {
		if emoji == "" || emoji == "·" {
			t.Errorf("LabelEmojis() carries a non-label %q", emoji)
		}
	}
	var empty Config
	if empty.PrimaryCodexAccount() != 0 || empty.PrimaryOpenCodeAccount() != 0 || empty.PrimaryOMPAccount() != 0 ||
		empty.AccountChoices(pfmengine.OMP) != 0 || len(empty.CodexHomes()) != 0 ||
		empty.AccountChoices(pfmengine.Claude) != 0 {
		t.Error("an engine with no accounts must project to zero values")
	}
	// nil would read as "unset" to installer.ResolveCodexHomes and bring back ~/.codex.
	if empty.CodexHomes() == nil {
		t.Error("CodexHomes() of an empty roster is nil; it must be the explicit empty roster")
	}
}

// A row opens on ITS engine's primary account. The Claude primary is only
// Claude's: `pfm chat open` handed it to a Codex resume, and a host with
// Claude accounts 1 and 2 but one Codex account refused every Codex resume
// as "Codex account 2 is not in the configured roster".
func TestPrimaryAccountForPicksTheRowsOwnEngine(t *testing.T) {
	machine := Config{
		Accounts:         []Account{{ID: 1}, {ID: 2}},
		CodexAccounts:    []CodexAccount{{ID: 1, Home: "/c/codex"}},
		OpenCodeAccounts: []OpenCodeAccount{{ID: 7}},
		OMPAccounts:      []OMPAccount{{ID: 9}},
	}
	for engine, want := range map[pfmengine.ID]int{
		pfmengine.Claude:   2,
		pfmengine.Codex:    1,
		pfmengine.OpenCode: 7,
		pfmengine.OMP:      9,
	} {
		wantEqual(t, "PrimaryAccountFor("+string(engine)+", 2)", machine.PrimaryAccountFor(engine, 2), want)
	}
}
