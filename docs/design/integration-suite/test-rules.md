# The testing rules

Which rules [`/design:test-suite`](../../../templates/global/commands/design/test-suite.md) writes for a project, what one looks like, and how to tell later whether it works. Where and when a rule is placed is `/law:rules` § Placing a rule from a design.

## Contents

- [Why three carriers](#why-three-carriers)
- [Kinds](#kinds)
- [A filled rule](#a-filled-rule)
- [Reading the effect](#reading-the-effect)

## Why three carriers

Under Claude Code alone, a path-scoped rule misses about four test writers in five. A shell command loads it only when it is nothing but plain reads of the file; behind a `cd` to another directory or into a pipe the same read loads nothing, and a grep, a script or a shell write almost never does. A writer whose first touch is an Edit or a Write gets the rule only with that write. Engine-sync's rule hook closes most of that gap: any shell command naming a matching file delivers the rule. One line in the orientation file, which every writer holds, names the rule too; the writer reads the rule file by its own path, which works in any command shape. A check reaches every writer, so its failure message carries the law. In this repository fixed sleeps went to zero once three checks without exceptions held the wait law, although most writers never saw its rule; a sentence alone lowered the count and did not end it. Figures: [rules.md § Reach, measured](../rules/rules.md#reach-measured).

## Kinds

Seven kinds seen to work. The list is open, and a project takes only those its evidence calls for.

### Waits

**Placed when:** the suite has a wait door — **Scope:** every test, fixture, harness and shell test file

The wait functions, the fake clock, and how "nothing happened" is judged.

### Reach of a tier

**Placed when:** tiers differ in what they may touch — **Scope:** that tier's test files, the other tiers left out by glob or named exempt

What the tier may touch; one item per real thing, giving its fake and the seam the fake enters by; where a test that needs the real thing goes.

### Live steps

**Placed when:** a live tree exists — **Scope:** the step files, the tree file, the harness

Acting as the person through the one input function; reads behind the screen that only read; a wait armed before the act; run-unique names; the evidence kept on a failure.

### Surface contract

**Placed when:** one user-visible surface made of several parts keeps breaking, two escapes or more — **Scope:** the product files that make up the surface, not the tests

Numbered clauses stating how the surface behaves, each cited by its number from the step that pins it. The one command a change to these files runs before it is done. A clause changes before its step, in the same change; a case no clause covers goes to the owner.

### Protected measurement

**Placed when:** a baseline, golden or recorded fixture may be written only by a script, or costs money to redo — **Scope:** those files

The script that writes them, what makes the measurement void, and whose word a new one needs.

### OS doors

**Placed when:** the tree runs on two operating systems or more — **Scope:** product, tests and scripts

Where an operating-system difference lives, and that a fake answers as each system does.

### Hand runs

**Placed when:** starting the product by hand can touch the owner's live state — **Scope:** the files such a run is started for

How to start it isolated, what to check before and after, and what to clean up.

## A filled rule

A waits rule for an invented bookkeeping service. Its reader is mid-task with a line half typed, so the right call comes first and each mistake is one line to match against. A paragraph holding many clauses has to be parsed before it helps.

```markdown
---
paths:
  - "ledger/**/test_*.py"
  - "ledger/tests/**"
---

# A ledger test waits on a named condition, never on time

Binds every agent writing a ledger test or fixture; exempt: the wait door, `ledger/tests/support/wait.py`.

- Wait with `wait.until("invoice posted", lambda: store.status(invoice_id) == "posted")`.
- ✗ `time.sleep(2)` before an assertion → ✓ `wait.until` on the value the assertion reads.
- ✗ `datetime.now()` → ✓ the `fake_clock` fixture, moved by `fake_clock.advance(hours=1)`.
- ✗ a pause, then "no mail was sent" → ✓ send a marker mail the same way, wait for it, assert it is the only one.
- `wait.HUNG_LIMIT` is the one time limit; reaching it reports a hung test, never a slow one.
- Guard: `make check-waits` fails `time.sleep` and `datetime.now`; review alone holds the other lines.
```

Its guard prints `ledger/tests/test_mail.py:14: time.sleep — write wait.until("<condition>", <check>); read .claude/rules/ledger-test-waits.md`. Its pointer line in the project's orientation file reads: Before writing a ledger test or fixture: read `.claude/rules/ledger-test-waits.md`.

## Reading the effect

Count the rule's violations per 1,000 added test lines in the version-control history, before and after the commit that placed it. A rule that moved nothing needs a check, not more words. A check holds only what it matches: a zero there says nothing about the lines review alone holds.
