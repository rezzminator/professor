
# Iterative improvement

Improve one thing round after round until the cap is spent or nothing real is left to gain. The target and the direction are in the message that named this command; with none there, it is what this chat works on now. A message that only talks about this command starts nothing: answer it.

The user's call is the go for every round and every run inside the cap. Between rounds, and after a compaction, go on without asking and without waiting for a word. Do the work yourself, the edits above all. A sub-agent only measures, reads or grades.

## Before the first round

In this order. Until step 4 is done, no command, yours or a sub-agent's, prints what a case holds.

1. **Goal.** Write the user's goal in his own words, and one number that says how far it is reached. Neither changes later unless he changes it.
2. **Cap.** In dollars. A budget he gave holds. Otherwise set one yourself, small for the target, and tell him in one line. It counts every model call of the work but this chat's own turns: the target's own calls in each probe, the runs, the sub-agents, the graders. Write each into the ledger with its cost as it ends, and start none that could cross the cap.
3. **Lab.** `~/.local/state/pfm/iterative-improvement/{project}/{target}/`. `lab.md` opens with where the work stands and the next step, then one entry a round. `ledger.tsv` has one row a run with its cost. Each version is kept whole, so any of them can come back. A lab that is already there is resumed.
4. **Cases.** Real ones, the heaviest and the strangest of past use, picked from a list of names, sizes and dates. Copy two of them into `holdout/` in the lab before you open any: these two stay unread while you tune, and they decide at the end. Then read each of the others whole and write what a right result holds, before any result is seen.
5. **Today's state.** Take it from what is already on disk: past chats, logs, traces, results. Run the unchanged target only for what those cannot give.

## A round

1. **Look.** Read the last raw result itself, not its score. Follow the largest miss back to the place where it was lost: never seen, seen and dropped, or written wrong. The three need different cures.
2. **Think.** Find three changes that differ in kind, one of them a leap: another structure, another tool, the step removed altogether. Try a leap within the first three rounds. An instruction the target broke twice becomes code, a required field or a check. It is not worded a third time.
3. **Change one thing**, by your own hand, and keep the version before it.
4. **Run one probe.** Start it right before the decision under test, from a copy of a real run, and stop it once the answer shows. The subject has its natural tools and nothing that tells it of a test. First see that the change reached it; a run it did not reach says nothing. Change something before the next probe. Repeat an unchanged version only when chance could explain the difference.
5. **Judge.** An agent that knows neither the change nor which version it grades compares the result with what a right one holds. Where two gradings of one result differ, a version takes the mean of two or more. For code or a page, run it and use it as its user does.
6. **Decide.** Keep what gained more than chance explains, take the rest back. Of two versions no further apart than chance, the one that is cheaper and faster to use stays. Before the next change, write the round into `lab.md` with its numbers, and the next step at its top: after a compaction this file is all you have.
7. **Move on.** The next case is harder and of another kind. A gain that shows on one case only is no gain yet.

Tell the user one short line a round: what changed, what it did, what is spent.

What the user says about a result outranks every score. When he dislikes it, the measure was wrong too: correct it, then go on.

## Ending

Stop at the cap, at his word, or when the last two rounds in `lab.md` gained nothing, one of them a leap. With money left and no such two rounds there, the next round starts. Then run the best version on the two cases set aside, next to the version he started with, and have both graded blind.

What you deliver is the version graded last, unchanged: a change after that is a new round. Put it in its place by the project's own rules, and remove what the probes left behind. Leave with him what the project says only he may approve.

Report in plain words: what he had, what he has now, one real result of each side by side, and what it still gets wrong. Then one line a round: what changed and what it did, the failed ones too, and the money spent. No table of every measure.
