---
name: closeout
description: 'USER-ONLY Finishes a chat completely — /closeout: sweeps open threads, unfinished or unverified work, uncommitted changes, running agents; does what needs no ruling, asks the rest, offers to exit the chat. Returns the closing report.'
disable-model-invocation: true
---

# closeout

The user is leaving this chat for good. Every item the sweep finds ends one of three ways: done and verified, ruled by the user, or named in the report with what it needs.

## 1. Sweep

Walk the whole conversation from its first message, not the last few turns, and build one ledger. Check with tools, not memory:

- Asks: every request the user made, each part of each; one counts as done only where the transcript shows it done and verified.
- Promises: "I'll…", "next step", "later", deferred items, TODOs this chat left in files, questions asked and never answered, by either side.
- Claims: every "done", "passes", "fixed" — backed by a run watched in this chat, or open.
- Trees: in every repository this chat touched, `git status --short`, commits not on the upstream, the branch it sits on, scratch files the chat left inside the tree, and every linked worktree holding commits or hunks its base lacks. Work another session left is never skipped as theirs: it is a Do the user's request covers, else an Ask.
- Background: sub-agents whose return has not arrived or was never read, background shells, monitors, scheduled wake-ups and crons, workflows, servers this chat started.
- Inbox: pending notifications, read with the harness's notification tool where it has one.
- Lessons: a fact the next session must know — a gotcha found, a decision with its reason. Where the project's `CLAUDE.md` names a ledger for them, it goes there; otherwise it is a Tell item.

A check that could not run (no tool, an error) is an open item, never a clean one.

## 2. Sort

- Do: the request or the project's rules already settle it — finish it now.
- Ask: only the user can rule — a choice between real alternatives, a change of scope, and every outward-facing or destructive act (a push to `main`, a tag, publish, deploy, delete beyond this chat's own scratch, send a message, spend money, change an account) the user has not authorized in this chat; a push to `main`, a tag or a release needs the user's ask in this very turn.
- Tell: nothing to do, but the user must know it — a risk, a caveat, a dissent, a cost.

## 3. Do

Finish every Do item through the project's own gates and verify each by running it; retry your own errors. Background work this chat started is stopped when its result no longer matters; when it still does, say what runs, wait for it the way your engine's prompt says (Codex: inside the turn, since a return wakes no idle chat there; elsewhere by ending the turn) and go on once it returns — nothing stays running unannounced. Remove the scratch this chat created. Commit only where the project's rules let you commit unasked; otherwise the commit is an Ask.

## 4. Ask

Put every Ask item to the user at once with AskUserQuestion: each question carries its own context, options ranked with the recommendation first; more than four questions go most consequential first, each later round simpler. Carry out the rulings, then re-sweep only what they touched. A user who declines to rule leaves that item open.

The last round ends with one more question, asked even when no Ask item exists: exit this chat through crosschat's `end_chat` tool without `chat` (`mcp__plugin_crosschat_crosschat__end_chat` in Claude Code), or keep it open. Without that tool, the question is skipped and the report says so.

## 5. Report

One final message, sections left out when empty:

1. Done: each item with its proof — the command and its result.
2. Ruled: each ruling and what it changed.
3. Still open: the item, why it is open, what it needs and from whom.
4. Before you go: the Tell items.

Close with "Nothing left open." only when section 3 is empty and every sweep check ran.

On "exit", the report message goes out first, then crosschat's `end_chat`, without `chat`, is the last call, followed by one line ending the turn; on "keep open", nothing more.

### Example — a promise in the middle of the chat

Turn 4 said "I'll add a test for the empty case later" and no later turn did. Do: a foreman writes the test, seen failing against the unfixed code where that still applies; run it green, list it under Done.

### Example — a green commit that is not on the remote

On a work branch its push failed. Do: `gitter` finishes the push. On `main` the commit stays as it is; the push is an Ask, unless the user asked for it in this turn.

### Example — an agent still running

A research agent spawned an hour ago has not returned. If its answer feeds an open item, wait for it and use it; if a later ruling made it moot, stop it and say so under Done.

### Example — a claim nobody watched

An earlier turn said "the build passes" without running it. Run it. Green → Done with the output line. Red inside this chat's scope → fix it. Red outside it → Ask.
