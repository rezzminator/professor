---
name: harness-prompt:tuning-communication
description: 'Stops one bad reply recurring — `/harness-prompt:tuning-communication [complaint]` with the reply pasted or screenshotted, or asks like "tune the harness prompt", "this reply is bad, fix the prompt". Returns the rule, its line and commit. Not for the whole-section rebuild → /professor:harness-prompt-calibration.'
argument-hint: '[complaint]'
---

# Harness Prompt Tuning: Communication

One complaint about how a reply communicated or behaved becomes one committed change to the fleet prompt, the smallest that would have changed that reply.

## Constants

- COMPLAINT: $ARGUMENTS, with the bad reply sent in the same message as a screenshot or pasted text; it may carry the form the user wanted ("should be: …").
- PARTS: `pfm/harness-prompts/share/head.md`, `pfm/harness-prompts/{claude,codex,opencode}/professor.md`, `pfm/harness-prompts/share/tail.md`.
- GENERATED: `pfm/harness-prompts/generated/{claude,codex,opencode}.md`.

## Steps

1. Diagnose: from the reply and COMPLAINT, write the failure as one behaviour sentence — what the reply did, what the user wanted instead. A reply named but not shown is fetched from its chat (chat-professor `last`, or the `chatlog` skill), never guessed.
2. Read: load `law:prompt`, read every part in PARTS whole, then grep them for the behaviour's key noun before writing anything.
3. Decide by what the grep finds:
   - A live rule covers it and the offending chat started before that rule reached GENERATED (the prompt is read once, at launch: compare the chat process's start time, `ps -o lstart= -p {pid}`, with `git log -1 --format=%cI -- pfm/harness-prompts/generated/claude.md` or the rule's commit) → no edit; skip to step 8, reporting that the chat needs a reload.
   - A live rule covers it and the chat had it → the rule leaked: apply `law:prompt` § When a rule fails in practice to that rule — resolve a contradicting rule, add a contrastive ✓/✗ pair, reframe positively; never a second rule beside it.
   - No rule covers it → one new rule in the section that owns the subject, in that section's form and density.
4. Write: the smallest wording that would have changed that reply; a ✓/✗ pair only where the rule alone would not produce the right output. Example values are invented, never the complained-about chat's project, names or words. Every whole example reply under `tail.md` § Example replies still obeys the edited rule; repair the one that breaks it. The hard constraints in `.claude/commands/professor/harness-prompt-calibration.md` § Coordinator brief bind this edit.
5. Generate: `pfm generate`, then `grep -c` the new wording in each GENERATED file; a zero is a failed deploy.
6. Check: `.claude/scripts/test.sh pfm/harness-prompts/harnessprompts.go pfm/internal/codexprompt/fleetprompt.go {each edited part}` answers with a first line beginning `VERDICT PASS`. A fence failure reading `no such file` on a part just edited is the container's stale file view: `.claude/scripts/dev.sh iso run 'sync; echo 2 > /proc/sys/vm/drop_caches'`, then rerun.
7. Commit: `~/.claude/scripts/worktree.sh commit` of the edited parts and GENERATED alone, no push; a red check is fixed and rerun, every other refusal goes to `gitter` verbatim, naming step 6's run as the verification. Subject `fix(harness-prompts): {the rule in one clause}`; body the failure in a sentence, then one bullet per change, `{part}, {section}: {change}`.
8. Report: the behaviour sentence; the rule as written with its `/abs/path/file:line`; the commit; that open chats keep the old prompt until reloaded, the complained-about one included; and that the rule's effect on a live reply is unmeasured unless a `chat-experiment` run measured it.
