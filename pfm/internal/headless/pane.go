package headless

import (
	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// SourceHerdrUntracked is the StateSource of a live pane Herdr tracks no agent
// for while its engine still holds the foreground: the tab painter reads that
// pane's own screen instead.
const SourceHerdrUntracked = "transcript (Herdr agent untracked)"

// PaneState is the pane-evidence verdict: a dialog (HeldByDialog) holds the
// seat for its human, otherwise the engine's own running-turn footer, read by
// that engine's own rule.
func PaneState(engine pfmengine.ID, capture string) string {
	if HeldByDialog(capture) {
		return StateBlocked
	}
	if pfmcall.IsBusyFor(engine, capture) {
		return StateWorking
	}
	return StateIdle
}

// HeldByDialog is the positive evidence a screen waits on its human: an open
// numbered selector at the active composer row (pfmcall.SelectorLine — a
// permission dialog, a question, a modal menu) or Claude's folder-trust
// dialog. The absence of a running-turn footer is NOT that evidence: a
// request the model server refused retries with no spinner arm IsBusyFor
// knows, under an empty composer, and read as blocked it sent a seat nobody
// needed to answer to its human.
func HeldByDialog(screen string) bool {
	return pfmcall.SelectorLine(screen) != "" || pfmengine.ClaudeTrustDialog(screen)
}
