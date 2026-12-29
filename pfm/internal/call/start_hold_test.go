package call

import (
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// A start is held only by an open dialog: its words above a live composer, a
// prompt that is a numbered list, a box still being drawn and another engine's
// screen are not one.
func TestStartHoldShownNeedsAnOpenDialog(t *testing.T) {
	const menu = "  Update now (runs `npm install`)\n› 1. Update now\n  2. Skip\n"
	for _, tc := range []struct {
		name   string
		engine pfmengine.ID
		screen string
		want   StartHold
	}{
		{"the update prompt", pfmengine.Codex, menu, StartHold{"Codex's update prompt", "update or skip there"}},
		{"sign-in", pfmengine.Codex, codexSignIn + "\n> 1. Sign in\n", StartHold{"Codex's sign-in screen", "sign in there"}},
		{"sign-in words above a composer", pfmengine.Codex, codexSignIn + "\n› \n", StartHold{}},
		{"a dismissed dialog above a composer", pfmengine.Codex, menu + "\n› Ask Codex to do anything\n", StartHold{}},
		{"a prompt of one numbered line", pfmengine.Codex, "› 1. fix the tests\n", StartHold{}},
		{"a numbered draft of two lines", pfmengine.Codex, "› 1. fix the tests\n  2. ship\n", StartHold{}},
		{
			"a Codex dialog pfm does not know", pfmengine.Codex, "  Pick\n› 1. Red\n  2. Blue\n  enter continue · esc back\n",
			StartHold{`an unnamed Codex dialog ("› 1. Red")`, "answer the dialog there"},
		},
		{
			"the hooks review", pfmengine.Codex, "Hooks need review\n› 1. Review hooks\n  2. Skip\n",
			StartHold{"Codex's hooks review", "decide there whether to trust the hooks"},
		},
		{
			"folder trust", pfmengine.Codex, "Trust this folder?\n› 1. Trust\n  2. Back\n",
			StartHold{"Codex's folder-trust dialog", "decide there whether to trust the folder"},
		},
		{
			"the older folder trust", pfmengine.Codex, "Do you trust the contents of this directory?\n› 1. Yes\n  2. No\n",
			StartHold{"Codex's folder-trust dialog", "decide there whether to trust the folder"},
		},
		{
			"OpenCode's provider sign-in", pfmengine.OpenCode, "Connect a provider\n" + openCodeMenuRow,
			StartHold{"OpenCode's provider sign-in", "connect a provider there"},
		},
		{"an OpenCode menu row not last", pfmengine.OpenCode, openCodeMenuRow + "\ntyping", StartHold{}},
		{"nothing drawn", pfmengine.Codex, "", StartHold{}},
		{
			"an OpenCode dialog pfm does not know", pfmengine.OpenCode, "  Pick\n" + openCodeMenuRow,
			StartHold{"an unnamed OpenCode dialog", "answer the dialog there"},
		},
		{"no OpenCode box yet", pfmengine.OpenCode, "Connect a provider\n" + openCodeNoBoxRow, StartHold{}},
		{"Claude's own menu", pfmengine.Claude, "❯ 1. Yes\n  2. No\n", StartHold{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got, held := StartHoldShown(tc.engine, tc.screen); got != tc.want || held != (tc.want != StartHold{}) {
				t.Errorf("StartHoldShown() = %+v, %t, want %+v", got, held, tc.want)
			}
		})
	}
}
