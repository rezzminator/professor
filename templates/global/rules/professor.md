# Prompt files go to `pcm`; docs say only what code cannot

Binds every loop.

- Only `pcm` writes a `CLAUDE.md` or `.claude/**` file, a test fixture's too, however small.
- A ruling changing how the project works goes to `pcm` that turn, not only to memory.
- `pcm-guard` may refuse a shell command whose inline code or heredoc names `CLAUDE.md`, `.claude` or `templates`, even in a string: pass it as a file (`git commit -F /tmp/app/msg.txt`, not `-m` or `python3 - <<EOF`).
- A permanent doc changes only to fix a sentence a change falsified or add what code cannot say: a decision & its reason, how to run/operate, a cross-system contract, user-visible behaviour; it never restates code (`file:line`, code-name lists).
- A doc fix ≤3 lines is the parent's own edit; a larger one or a new doc → `documenter`, briefed per change: doc path, section, the fact as the new text reads, never a file to read or "whatever X flags".
