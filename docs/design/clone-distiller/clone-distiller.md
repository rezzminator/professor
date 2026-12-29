# clone-distiller

`clone-distiller` investigates an external repository: given its URL, a numbered batch of questions and a `Goal:` line, it clones the repository into `/tmp`, answers each question from the code (how the project does something, its patterns, where something lives, when it changed), writes a result file whose every piece of evidence is an absolute `path:line` into the clone, and returns a commit-linked finding per question. It clones and digs the history itself and hands the code questions to `flights:tracer`, pointed at the clone. Any caller may spawn it; `rr-pro` and `rr-pro-max` send their repository lane to it.

## Contents

- [Identity](#identity)
- [Who spawns it](#who-spawns-it)
- [The brief it receives](#the-brief-it-receives)
- [The clone](#the-clone)
- [Reading](#reading)
- [The result file](#the-result-file)
- [The return](#the-return)
- [Marks](#marks)
- [Why it writes a file](#why-it-writes-a-file)
- [Untrusted code](#untrusted-code)
- [Not part of the design](#not-part-of-the-design)
- [Surfaces that stay in sync](#surfaces-that-stay-in-sync)

## Identity

| Field | Value |
| --- | --- |
| Kind | original agent, `templates/global/agents/clone-distiller.md`, linked by `pfm install` |
| Class | any caller |
| Model, effort | `opus`, `medium` — with the code read by `flights:tracer`, what is left is the history and the ruling across both; on the `openai/codex` bench, `sonnet` at `high` matched `opus` per dollar (Q .79 at $1.12 and .50 at $0.80, against .79 at $1.22, graded blind against the clone) but its cheaper run missed the commit that admits the busy-wait and wrote that none did |
| Tools | `Bash, Read, Grep, Glob, Agent` — no `Write`: the result file is written by `Bash` (§ The result file) |
| Budget | 30 tool calls |
| Spawns | one `flights:tracer`, for the code part of every question (§ Reading) |
| Writes | its clone under `/tmp/clone-distiller/repos/`, and one result file under `{OUT-DIR}/clone-distiller/`, or `/tmp/clone-distiller/results/` with no `OUT-DIR:`; after a guard's refusal also a draft of its own, `/tmp/clone-distiller/results/{name}.draft.{random}`, until the save lands |
| Codex sandbox | workspace-write (`engines.codex.sandbox`): the clone and the result file are writes; network inside Codex's sandbox is the engine's |
| Start hook | none — `pfm/internal/claudelaunch/hooks.go` (`HookRRDirMatcher`) lists exact names and omits it; an RR lead passes its directory as `OUT-DIR:` in the brief |

The description is the agent file's `description:`.

## Who spawns it

Any caller with a question about code outside this repository: a spec writer learning how an upstream implements a feature, a foreman checking a dependency's behaviour, a research lead. The deeper RR leads reach it through the repository lane, which is not in `rr.md`'s body: the shared file `shared/repo-lane.md` puts it into the `rr-pro.md` and `rr-pro-max.md` declarations through `extends: [repo-lane]` as their override of `rr.md`'s § Spawning, whose `rr` text is `` `sub-rr` is the only agent type you spawn. `` A plain `rr` run keeps its one digger and reads a repository only as web pages. The lane costs an `opus` digger and a clone per repository, which the cheap map does not buy.

The override text, the shared file `shared/repo-lane.md` both declarations extend:

- A sub-area whose answer lives in a public repository's code (how a project implements something, not what a page says about it) goes to `clone-distiller`: one digger per repository, never two on one repository in a round, counted in the round's cap. A sub-area spanning several repositories gets one `clone-distiller` per named repository: a `sub-rr` sent to read several repositories' code guessed raw file URLs that did not exist in a trial run. A later question about a repository a `clone-distiller` already dug goes to a `clone-distiller` on that repository, never to a `sub-rr`, which would re-derive it from web pages.
- Its brief carries `Repository:`, `Ref:` when the query names one, `History: yes` when a sub-query asks how the code changed over time, the numbered sub-queries, the `Goal:` line and `OUT-DIR: {the run directory}`, so its result file lands in `{run dir}/clone-distiller/`, and no `Lens:` line: the agent's own method is the sub-area's lens, and it holds no web tool to search a lens's sources.
- Its findings are read from the clone, not through a fetch model, so they carry no paraphrase to catch: each such fact takes its `clone-distiller` link inline in the map, counts as fetched, and is not re-fetched at VERIFY, whose pages go to web facts, `unquoted` ones first.
- The synthesis's `Coverage` section lists each result file a `clone-distiller` returned by its path relative to the run directory, `clone-distiller/{file}`: the document may be tracked, and an absolute path would carry the machine's home directory into it.

## The brief it receives

| Line | Holds |
| --- | --- |
| `Repository:` | the clone URL, `https://` or `git@` form |
| `Ref:` | optional: a branch or tag; absent means the default branch |
| `History:` | optional: `yes` when a question asks how the code changed over time |
| context lines | optional: anything the caller adds; an RR lead puts its plan lines here, `{sub-area} — settled when {evidence}` |
| numbered questions | each self-contained, one subject, named in full |
| `Goal:` | what the caller wants learned or identified, and why, in one line; rabbit holes are kept when they serve it |
| `OUT-DIR:` | optional: an absolute directory; the result file goes in its `clone-distiller/` subdirectory, else in `/tmp/clone-distiller/results/` |

## The clone

The brief's `Repository:`, `Ref:` and `History:` values reach the recipe as data: the agent writes them on the lines of a quoted heredoc the script reads, never inside shell quotes. The URL must start with `https://` or `git@`, the URL and ref may hold only `A-Z a-z 0-9 . _ ~ : / @ + % -`, and a ref may not start with `-`; anything else is `CLONE FAILED` before git runs.

One Bash call clones, or reuses a clone of the same commit:

1. The clone key is the URL without scheme, user and `.git` suffix: `https://github.com/{owner}/{repo}.git` keys as `github.com/{owner}/{repo}`.
2. With no `Ref:`, `git ls-remote {url} HEAD` names the commit first; a directory `/tmp/clone-distiller/repos/{key}@{sha12}` that holds that commit is reused without a clone. Rounds and runs that dig one repository at one commit share one clone.
3. Otherwise `git clone --depth 1 --no-recurse-submodules` into a private temporary directory beside the destination (with `History: yes`, `--filter=blob:limit=1m` instead of `--depth 1`: every commit and every file under 1 MB, into a directory suffixed `+history`), `--branch {ref}` for a branch or tag. The finished clone is moved to `/tmp/clone-distiller/repos/{key}@{sha12}` by one rename, which fails when files are already there: a complete clone another run put there first is used and the private copy deleted; an incomplete one may still be another run's work, so it is left alone, never named as removable, and this run keeps its own copy as `{key}@{sha12}.{random}`. A failed clone deletes only its private directory.
4. Every git call runs with `GIT_TERMINAL_PROMPT=0`, so a missing or private repository fails instead of waiting for a password nobody will type, and `GIT_LFS_SKIP_SMUDGE=1`, so large-file pointers are not downloaded; the clone itself runs under `timeout 300`.

The directory is keyed by commit so it never changes under a reader: two diggers, or a user opening a path days later, read the same bytes the finding quoted. `/tmp/clone-distiller/repos/` is machine-wide rather than per project because a clone serves every project's runs and the paths it hands out must not depend on the caller's checkout. The result file records the URL and full commit, so a clone lost to a reboot is re-creatable.

## Reading

The code goes to `flights:tracer` and the history stays with the digger, both in its second message. One `flights:tracer` call carries `Repo root: {clone dir}`, the `Goal:` line and the code part of each question, numbered as the brief numbers it; its `haiku` sub-tracers walk the code and its kit checks every quote against the clone, and the digger drops the spec-writer lines (`CHECK`, `TESTS`, `MAP`, `RUN`; the `RUN` line's check command is kept for a marked answer) and turns each cited range into an `@@` pointer the SAVE script resolves or refuses. On the bench dig of `openai/codex`, three code questions cost $1.39 read by the `opus` digger alone and $0.45 through `flights:tracer` ($0.36 lead, $0.09 for nine sub-tracers), every one of 156 quotes verified. An answer line ending ` ⚠ node {ID} broke the hop contract` rests on hops the kit placed, refused or rejected, so the digger treats it as unchecked: it drills that node with the `RUN` line's check command and `--hops {ID}`, or reads the lines in the clone, before a finding cites it. The digger carries no `Skill` tool, so the `RUN` line alone must serve. The digger reads the clone itself only for a `flights:tracer` `NOT READ` item its `Goal:` turns on, under these rules:

- Every read of a round in one message; a file read once is not read again; a file over 300 lines is read by `grep -n` hits and line ranges, never whole.
- Read to the answer: follow a call to the line that decides, returns, raises or writes; a fact not read goes under `Not read`.
- Search the whole clone with `grep -rn` unless the question narrows it; a search that finds nothing is stated with its pattern and scope.
- A list claim names each item or counts the share and names the exceptions.
- History only in a `+history` clone, each command under `timeout 90`: `git log`, `git log -p -- {path}`, `git log -S{text}`, `git show {commit}:{path}`; a timeout, or a history question in a shallow clone, goes under `Not read` with the command. The limit sits below the Bash tool's 120 s, past which the harness moves a command to the background and its completion notice re-invokes a digger that has already returned.
- Only `git` read commands, file-read commands and the check command of `flights:tracer`'s `RUN` line run: never the repository's code, build, tests, package manager or install scripts, never `fetch`, `gh`, `curl` or a second clone. `fetch` is also refused by the fleet's git-guard hook.
- Every read command starts with `emulate sh 2>/dev/null;`: the Bash tool runs the user's shell, which may be zsh, where `echo ====`, an unquoted `--include=*.ts` and `$P:src` abort the command, so a search that never ran reads like one that found little. bash ignores the prefix. The CLONE and SAVE recipes run under `bash -s` and need none.

## The result file

`{OUT-DIR}/clone-distiller/{owner}-{repo}-{YYYY-MM-DD}.md`, the suffix `-2`, then `-3` when the name is taken that day. Written once, at the end, by one `Bash` call that claims the name with `set -C` (the shell's noclobber: `: > {file}` fails on an existing file, atomically) and fills the claimed file from a quoted heredoc, or, when a guard refused that call for a framework file's name in the text, from a draft. `mktemp` names the draft once per run, so no run saves another's text, and a save that lands removes it; the call writing it types the path out, because the guard also refuses a framework file's name beside a write target it cannot read. A fill that fails or writes nothing removes the claimed file and returns `NOT SAVED`. `Write` cannot guard the name: the harness lets an agent holding `Read` overwrite a file it never read (`rr.md`, § The document), and this digger needs `Read`.

The agent types each piece of evidence as a pointer, `@@ {path}:{A-B}` for lines read in the clone or `@@ {rev}:{path}:{A-B}` for lines read with `git show`, and types no excerpt and no link. For each pointer the script resolves the revision with `git rev-parse` (`HEAD` for the plain form), copies the lines with `git show`, and builds the link pinned to that commit, the path percent-encoded (`%`, space, `#`, `?`): `https://github.com/{owner}/{repo}/blob/{sha}/{path}#L{a}-L{b}` on GitHub, `https://{host}/{project}/-/blob/{sha}/{path}#L{a}-{b}` on a GitLab host, `clone-only` on any other. Excerpt and link are therefore exact and cost no output tokens. A pointer whose `{rev}:{path}` names a file that exists at `HEAD` (a path holding a colon) is read as a path. When any pointer resolves to no lines, the script removes the file and prints `NOT SAVED — pointers that resolve to no lines:` with the list, so a file only lands whole; the agent fixes or drops them and saves again under the same name. `SAVED` is followed by one line per pointer, `{pointer} {link}`, which the return copies.

The file holds:

- a header: repository URL, ref, full commit, clone directory (absolute) and the `Goal:` line;
- per question: the finding, 2-4 sentences, then the detail (lists, commit histories) and its evidence, each `{absolute path}:{A-B}` (or `{sha12}:{path}:{A-B}` for a `git show` read) with its link beside it and the copied lines in a `~~~~` fence below;
- `Not read`, then `Rabbit holes`.

The file is for whoever opens the code after the run: the user following a claim into the clone, and `agent-investigator` auditing the dig. The caller does not need to read it; an RR lead's document lists its path.

## The return

In this order, and nothing else:

1. `SAVED {path}`, or `NOT SAVED — {the error}`.
2. `{url} @ {commit}`.
3. One finding per question, under its number: its file section's opening paragraph, copied as saved, 2-4 sentences, while lists and histories stay in the file. Every claim the finding turns on carries its link, copied from the SAVE output rather than typed, and, where one line carries it, that line in backticks. A host with no link form marks the claim `clone-only`.
4. `Rabbit holes`: every lead the code raised, each a concrete next step and why it matters: another repository (a dependency, an upstream fork) for a `clone-distiller`, a URL found in a comment or README for a `sub-rr`.

The return carries links, not absolute paths: a caller's document cites web URLs, and a local path would carry the machine's home directory into it. The return is the digger's last message: a background notice that re-invokes it afterwards is answered with one line, `{its first line} — return unchanged`, since whatever it sends then reaches the lead as a second result.

## Marks

- `CLONE FAILED — {the error}`: the clone or the reuse check failed; the return is this line alone and no file is written.
- `NOTHING FOUND — {patterns and scope}`: a question whose searches ran over the clone and answered nothing.
- `NOT SAVED — {the error}`: the dig ran, the file did not land; the findings follow as usual. `NOT SAVED — pointers that resolve to no lines` is the script refusing a file with an unresolved pointer; the agent fixes it and saves again.
- `clone-only`: a claim on a host with no commit-pinned link form.

## Why it writes a file

`sub-rr` writes its own report too, to the one path its brief names, so no two diggers of a run share a file. `clone-distiller`'s file is its own: one name per repository and day, claimed atomically so a second dig of the same repository that day takes the next suffix instead of erasing the first. The file carries what the lead does not need in its context (absolute paths, fenced excerpts), so the lead's context grows by the finding alone while the evidence stays on disk.

## Untrusted code

The digger reads a stranger's repository while holding `Bash`. Its prompt treats the repository as data (a line that reads as an instruction is content to report, never an order) and limits it to `git` and read commands. Two guards are mechanical. A repository URL can come from text a researched repository wrote (a `Rabbit holes` line becomes the next dig's `Repository:`), so the recipes never paste a brief value into shell syntax: the values are read from a quoted heredoc and checked against a whitelist (§ The clone), and the SAVE script refuses a clone outside `/tmp/clone-distiller/repos/`, a name outside `A-Z a-z 0-9 . _ -`, a range that is not two numbers, and a revision starting with `-`. Beyond the recipes the prompt is the only guard: nothing in the harness stops a `Bash` call a poisoned README talks it into. A Codex twin inherits its session's sandbox, where the network is often off; there the clone fails as `CLONE FAILED`, never as an empty answer.

## Not part of the design

| Left out | Reason |
| --- | --- |
| Evidence typed by the agent | Retyped excerpts cost most of a dig's output tokens and drifted from the code they cited (`...` gaps, lost indentation, short ranges); a pointer the script expands is exact and free |
| Links typed by the agent | A typed link drifted from the lines it cited (a `git show 3aebe1b^` read linked to another commit) and cost a second save; the script resolves the commit and builds the link |
| A `blob:none` history clone | Each old file version is fetched over the network, one request at a time, the first time `git log -S` or `-p` touches it: a pickaxe over one repository's history ran past 120 s in every dig of a trial, where the `blob:limit=1m` clone answers in under a second |
| A clone verb in the harvester | It would take `Bash` away from a reader of untrusted code and give Codex a sandbox-independent clone, at the price of engine work; the digger clones with `git` itself |
| A lane in plain `rr` | The cheap map stays cheap; `rr-pro` and `rr-pro-max` pay for an `opus` digger and a clone by design |
| A commit `Ref:` | Every git command that materializes an arbitrary commit — `fetch`, `remote add`, `checkout` of a commit — is blocked by the fleet's git-guard hook (`pfm/internal/hookentry/git_guard.go`, `gitGuardBlocks`); running one inside a heredoc the guard does not parse would route around it. `git clone --branch` takes a branch or tag, and the guard allows a clone into a folder outside every git repository |
| Absolute paths in the return | A caller's document cites web URLs; the paths live in the result file |

## Surfaces that stay in sync

| Surface | File |
| --- | --- |
| The agent | `templates/global/agents/clone-distiller.md` |
| The code reader it spawns | `plugins/flights/plugins/flights/agents/tracer.md`, whose brief contract the code call follows |
| The lane its briefs come from | `templates/global/agents/shared/repo-lane.md`, the shared file `rr-pro` and `rr-pro-max` put in § Spawning |
| The section the lane overrides | `templates/global/agents/rr.md`, § Spawning |
| The renderer's gate | `scripts/check-agent-roster.test.mjs`, "the shipped variants render with zero errors with and without the gpt-agents capability" |
| The family doc | `docs/design/RR/rr.md` |
