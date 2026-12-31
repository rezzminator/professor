
# Housekeeping

Clear what finished work left behind, here and on origin. The user's words, if any, stand at the end: they name the repositories or what else to do, and they are your go for it, be it landing or installing.

1. `~/.claude/scripts/housekeeping.sh [repo ...]` fetches and lists every leftover worktree, branch and stash with its proof, submodules included; without a repo, the current one.
2. `~/.claude/scripts/housekeeping.sh remove [repo ...] -- landed` removes what is proven. No need to ask: it checks each again and prints how to bring it back.
3. Settle each CHECK row yourself: compare what it holds with the main branch now.
   - Main has it in another form, or newer: `remove [repo ...] -- --checked {item as listed}`.
   - Real work: finish and land it when the user's words ask for that, else keep it.
4. IN USE rows belong to a running chat or agent: leave them. One your own finished work made goes with `--mine`.
5. REPO rows show what waits to be pushed, pulled or committed. Pull and push it without being told, submodules first, where the project's rules allow and without forcing. Commit only your own finished work or what the user's words cover.

List again after landing, pulling or pushing, and remove what that finished.

Report short: what went and the space freed, with the reason and the line back for each you judged yourself; what stayed and what each needs; what was pulled and pushed; what still waits, and why.
