
# closeout

The user is leaving this chat for good. Finish what is open, report, then end the chat. Every open item ends one of three ways: done and verified, ruled by the user, or named in the report with what it needs.

A second closeout in the same chat checks only what could have changed since the first, and still ends the chat.

## 1. Sweep

Go through the whole conversation from its first message and list what is open. What you no longer see after a compaction is in `history://`. Check with tools, not memory:

- Requests: every part of every request. Done means the conversation shows it done and verified.
- Promises: "I'll…", "later", "next step", TODOs left in files, questions either side never answered.
- Claims: each "done", "passes", "fixed" needs a run seen in this chat, on the version the user has: an installed tool is checked as installed, not in its test build.
- Repositories this chat touched: uncommitted changes, unpushed commits, temporary remote branches, scratch files, and linked worktrees with work their base lacks. Work of another chat that is still running belongs to that chat: name it, leave it.
- Background: `proc://` for jobs and services, `agent://` for sub-agents whose result was never read, and wake-ups this chat scheduled (`pfm chat schedule ls`).
- Lessons: what the next chat must know, such as a pitfall found or a decision with its reason. It goes into the project's handoff or lessons file; with none, into the report.

A check that could not run is an open item.

## 2. Do

Finish everything the user's requests or the project's rules already settle, and run the check that proves it. A claim that turns out false is fixed now, and the report says it was wrong. Use `wait` for background work whose result still matters; stop the rest. Remove this chat's own scratch, test chats, merged worktrees and branches. Commit and push only where the user or the project's rules allow it.

## 3. Ask

Ask only what the user alone can decide: a real choice, a change of scope, or an act not yet authorized that others see or that cannot be undone, such as a release, a message, spending or deleting. Put all of it in one `ask` form, each question with the context it needs. `ask` submits preselected answers when the user is away, so preselect only the choice that changes nothing.

Carry out the answers. With nothing to decide, skip the form; never ask whether to exit.

## 4. Report

One final message, empty parts left out:

1. Corrections: what you said in this chat that was not true, and what is true.
2. Done: each item with its proof.
3. Decided: each answer and what it changed.
4. Still open: what, why, and who must do what.
5. Before you go: risks, costs, and what the user must do, such as reloading open chats.

## 5. Exit

After the report, call `end_chat` without `chat`, as the last call, then end the turn with one line. Typing `/closeout` is the user's request for it.

The chat stays open in two cases only, and the report says which: the user said to keep it, or a question from step 3 got no answer. Without `end_chat`, the report ends by telling the user to type `/exit`.
