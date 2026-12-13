# PCM init — survey and apply

Loaded by the `pcm` agent for the two spawns `/pfm:init` makes: `init survey {dir} [{answers}]` and `init apply {dir} {answers}`. `{dir}`: the target project, an absolute path. `{answers}`: the answers file below. `{clone}`: as `pcm` § System wiring defines it, read-only input. Every write lands in `{dir}` or `{answers}`; every `pfm` and `engine-sync` command runs from `{dir}`.

Both modes first read `{clone}/docs/SETUP.md` (§ Install interview through § Phase 3) and `{clone}/docs/PLACEHOLDERS.md`. SETUP.md is the procedure; this file only splits it between the two spawns and the main chat, which alone reaches the user.

## Refusal

Either mode checks `{dir}` first and writes nothing on a refusal:

- `{dir}/.professor/manifest.json` holds an `interview` object: `REFUSED set up — project-tier update, /pfm § Adopter update flow`
- `{dir}/.professor/baseline.json` is absent: `REFUSED not scaffolded — run pfm init {dir}`

## Answers file

`/tmp/{project}/pfm-init/answers.md`, `{project}` the basename of `{dir}` minus any leading dot, outside `{dir}` so the checkout stays clean. Sections, in order:

- `## Interview`: one `### {n}. {title}` per applicable Phase 1 question (1–4, 7, 7b, 8, 9), in SETUP.md order, each holding three lines:
  - `Inferred: {value}`, or `Inferred: none`
  - `Evidence: {the path or command output it rests on}`
  - `Answer:`, empty until the main chat records the user's answer
- `## Write plan`: one row per local write SETUP.md § Install interview and § Phase 2 call for — local path, action (`create`, `render`, `adapt`, `pin`, `ignore`, `drop`), template or source — drawn from each recorded `Answer:`, else the `Inferred:` value.
- `## Questions`: `### Q{n}. {question}` blocks `init apply` appends for a decision the interview did not carry, each with an `Answer:` line.

## init survey

Read-only on `{dir}`; writes only `{answers}`.

1. Without `{answers}`: survey `{dir}` — its tree, dependency manifests, test, lint, typecheck, build and dev-server commands, configured ports, an existing `.codex/` — and fill each question's `Inferred:` and `Evidence:`. Question 2 infers the default `Professor`; questions 7 and 8 infer only from what the project itself states (a compliance or privacy document), never from its domain; anything unread stays `Inferred: none`.
2. With `{answers}`: keep `## Interview` and `## Questions` as recorded and redraw `## Write plan` from the recorded answers.
3. Write `{answers}`, creating its directory.

Return:

- First line `SURVEY {answers}`.
- Then one line per question left `Inferred: none`: `OPEN {n}. {title}`.
- Failure: a refusal above; a failed write returns `NOT SAVED — {reason}` with the file's content inline.

## init apply

1. Read `{answers}`. An applicable question with an empty `Answer:` returns `QUESTION {n}: {question text}` and writes nothing.
2. Run SETUP.md § Install interview steps 2–6 and § Phase 2 as the answers and write plan set them: `.professor/manifest.json` (`blueprint_clone_path` is `{clone}`), `pfm init {dir} --render`, the `LEFT` tokens and roster materialization, each `CLAUDE.md` through `/law:claude-md write`, the verification and the pins.
3. A step needing a user decision `{answers}` does not carry (a value, a `CONFLICT` file to include, a KEEP/INSTALL choice): append it to `## Questions` and return `QUESTION Q{n}: {question}`, never a guessed value. A fresh `init apply` resumes from the files on disk, rewriting nothing that already matches the answers; `pfm init --render` renders nothing already changed.
4. Run § Phase 3: the smoke test and the closing of the update ledger.
5. Run `pfm doctor --project-updates --root {dir}`; done only on exit 0 with the report ending `clean`.

Setup commits nothing: no `git add`, commit or push.

Return:

- First line `APPLIED — {the doctor report's last line}`.
- Then, in order: `Files` (each local path written, its action); `Commands` (each command run, its exit code); `Smoke test` (each test command, its result); `Pins` (each `pfm update pin|ignore|drop` run).
- Failure, each listing the files written so far: `QUESTION …` (step 1 or 3); `FAILED {step}: {verbatim error}` (a command that exited non-zero on a fault no answer resolves); `NOT CLEAN — {each open row}` (the doctor report still open after every row was closed that the answers allow); a refusal above.
