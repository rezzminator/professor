# flights:kit-writer and language kits

Flights reads code in any language: its scout, review, show and map tools find where things are defined, where each definition ends and which files are tests, without a parser on the machine. Kits fix lookup by name, outlines and maps in the languages the old patterns read badly; reviews and scouts measured the same with and without them ([bench, tools with and without kits](flights-kit-writer-bench.md#the-tools-with-and-without-kits)).

## Contents

- [Kits are data](#kits-are-data)
- [One engine, shipped kits](#one-engine-shipped-kits)
- [A language without a kit](#a-language-without-a-kit)
- [Who starts the kit writer](#who-starts-the-kit-writer)
- [Proof without a parser](#proof-without-a-parser)
- [The agent](#the-agent)
- [Known limits](#known-limits)
- [Open items](#open-items)

## Kits are data

A kit is data, never code: file endings, comment and string marks, definition patterns, how a body ends, which paths are tests or generated, and its own score.

- **Why:** a project can carry its own kit in its repository, and data from a repository must not run.
- A slow or broken kit is left out and named, never waited for.

## One engine, shipped kits

One engine reads every language through its kit. The languages flights knows are kits shipped with the plugin, 20 of them: Go, Python, TypeScript, JavaScript, Rust, Shell, Zig, C, C++, C#, Dart, Elixir, Haskell, Java, Kotlin, Lua, PHP, Ruby, Scala, Swift.

- **Why:** a second mechanism for unknown languages would drift from the first.
- General patterns read a language without a kit, so no tool stops; its answer then says so.
- What the general patterns read against what the kits read: [bench, general patterns against the kit](flights-kit-writer-bench.md#general-patterns-against-the-kit) and [the patterns the tools carried before](flights-kit-writer-bench.md#the-patterns-the-tools-carried-before-the-kits).

## A language without a kit

A language nobody shipped a kit for gets one written in the project by `flights:kit-writer`: `.professor/.flights/kit/{language}.json` where the project has `.professor/`, else `.flights/kit/{language}.json`.

- Tools look in the worktree first, then in the main checkout. Why: an uncommitted file does not reach a worktree.
- The agent leaves the kit uncommitted; the main chat decides.

## Who starts the kit writer

At chat start flights counts the project's code files by language. A language with a real share and no kit puts one line into Claude Code's main chat: spawn the agent once before the first foreman, lander or reviewer of a build; no build, no kit.

- Codex's main chat gets no such line. Why: Codex has none of the tools that read by kits.
- In a live run in an OCaml project, a chat with a mere question spawned nothing; one with a build spawned the agent first, then the foreman ([bench, live run](flights-kit-writer-bench.md#live-run)).

## Proof without a parser

The agent reads sampled files whole and lists their definitions as a key before any pattern exists. A script scores the kit on that key and on files held out from the writing.

| Measure | Bar |
| --- | --- |
| found | at least 95% |
| whole | at least 90% |
| false | at most 5% |
| tests | at least 95% |

- Under the bar the kit is NOT PROVEN and the tools do not use it.
- The score is bound to the kit's content, so an edit undoes it. It is not signed, so a repository could ship a made-up score, which can only make reads wrong, never run code.
- **At most 6 scores.** Why: runs reached the bar in 1 to 4; past that an agent fits patterns to the held-out files.
- **A form file beside the key:** the agent writes one short definition of every form the sample does not show. Why: v2's Kotlin kit passed its key and missed 2,400 test functions with names in backticks, a form the sample never held ([bench, versions of the agent](flights-kit-writer-bench.md#versions-of-the-agent), v2 to v3).
- **A look over the whole repository:** after the bar the script prints what the kit reads in it (definitions far too long, names defined far too often, long files with nothing found). Why: v1's kits failed on forms outside the sample.

## The agent

- **Model:** Sonnet at effort medium ([bench, model and effort](flights-kit-writer-bench.md#model-and-effort)).
- **Tools:** Read, Write, Edit, Bash and the compaction and effort tools. No Agent: one context holds sample and key.
- **MAIN-ONLY:** the notice reaches the main chat alone, and a kit must stand before the first foreman reads.

## Known limits

- Haskell record fields on the record's first line and class method signatures without a body are not listed.
- Java enum constants on one line list the first alone.
- C and C++ prototypes are not definitions; macros that define tests are outlined only.
- Kotlin names in backticks that hold brackets are read wrong (about 2% of ktlint).
- Operator names in OCaml.
- Zig types: the shipped Zig kit lists functions only.

## Open items

Unbenched:

- Python 3.9 and macOS runs of the engine.
- Whether a kit saves money on a whole build in a language without a shipped kit.

Not reached:

- An OCaml kit that reaches 95% on a second repository.
