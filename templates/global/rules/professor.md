# Prompt files go to `pcm`; docs say only what code cannot

Binds every loop; `pcm` includes a project's own `pcm-line`, for one or two decided lines in one file.

- Only `pcm` writes a `CLAUDE.md` or `.claude/**` file, a test fixture's too, however small; `~/.claude/user-info.md` is the main chat's own.
- A ruling changing how the project works goes to `pcm` that turn, not only to memory.
- `pcm-guard` may refuse a shell command whose inline code or heredoc names `CLAUDE.md`, `.claude` or `templates`, even in a string: pass it as a file (`git commit -F /tmp/app/msg.txt`, not `-m` or `python3 - <<EOF`).
- A permanent doc changes only to fix a sentence a change falsified or add what code cannot say: decision & reason, how to run/operate, cross-system contract, user-visible behaviour; never restating code (`file:line`, code-name lists).
- Doc fix ≤3 lines: the parent's own edit; larger or new doc: `documenter`, briefed per change: doc path, section, fact as the new text reads, never a file to read or "whatever X flags".
