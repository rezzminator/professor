# flights:kit-writer bench ledger

The bench behind [flights-kit-writer.md](flights-kit-writer.md): setup, judge and every result. Runs of 2026-12-23.

## Contents

- [Setup](#setup)
- [Versions of the agent](#versions-of-the-agent)
- [General patterns against the kit](#general-patterns-against-the-kit)
- [The patterns the tools carried before the kits](#the-patterns-the-tools-carried-before-the-kits)
- [Shipped kits of the languages known before](#shipped-kits-of-the-languages-known-before)
- [Model and effort](#model-and-effort)
- [Live run](#live-run)
- [The tools with and without kits](#the-tools-with-and-without-kits)

## Setup

- **Judge:** tree-sitter grammars run outside the plugin over every code file of a repository.
- **Input:** public repositories in languages without a kit. The kit is written on one repository and judged on it and on a second one the agent never saw.
- **Prices:** from the runs' transcripts.
- **Runs:** one per row unless said otherwise.

Measures, per definition of a type or function:

| Measure | Meaning |
| --- | --- |
| found | name, kind and line right |
| named | name and line right, any kind |
| whole | last line right among the named |
| false | listed and not there |

## Versions of the agent

Sonnet, effort medium.

### v1

**Change:** general patterns turned into the language's own, key first, held-out files — **Price:** $0.41 to 0.78

Proven on Haskell, Dart, C++ and C on their own key. Second repository: pandoc named 40.9 -> 96.0, bloc 66.4 -> 95.3, spdlog 78.9 -> 91.0.

### v2

**Change:** a look over the whole repository after the bar, generated files marked in the key — **Price:** $0.28 to 0.53, 81 to 156 s

Ten languages proven. Kotlin fell out: ktlint found 47.6 (names in backticks).

### v3 (ships)

**Change:** the form file — **Price:** $0.34 to 0.66

ktlint 98.0, pandoc 97.8, spdlog 95.2, bloc 95.3.

## General patterns against the kit

Found / whole / false in percent, on a repository the kit was not written on (the OCaml row excepted: its own project). Above 5% false there: Dart on bloc (8.7) and C++ on spdlog (5.1); Ruby on fluentd lists more wrong ones with its kit (1.3) than the general patterns do (0.7). A row with no repository names none, and the Zig row has no false figure.

| Language | Repository | General patterns | Kit |
| --- | --- | --- | --- |
| C# | strykernet | 97.2/99.5/8.6 | 100/99.8/0.1 |
| Java | cruisecontrol | 99/100/0 | 100/100/0 |
| Kotlin | ktlint | 42.5/99.9/3.8 | 98.0/100/2.2 |
| Swift | alamofire | 97.7/100/0.4 | 98.7/100/0.1 |
| PHP | guzzle | 100/100/0.9 | 100/100/0 |
| Ruby | fluentd | 99.8/96.3/0.7 | 99.8/99.9/1.3 |
| Elixir | ecto | 99.8/92.2/0.7 | 99.7/99.7/0 |
| Lua | telescope | 53.1/100/1.5 | 98.6/100/0 |
| Scala | cats | 91.8/98.8/1.1 | 98.9/100.0/0 |
| Dart | bloc | 66.4/98.9/10.7 | 95.3/98.5/8.7 |
| Haskell | pandoc (named) | 40.9/94.7/92.0 | 97.8/97.7/3.0 |
| C | curl | 98.4/100/0.1 | 99.9/100/0.5 |
| C++ | spdlog | 78.9/95.9/11.4 | 95.2/98.8/5.1 |
| OCaml | alcotest (named), its own project | 83.4/96.0/6.2 | 99.3/92.9/0 |
| OCaml | lwt, never seen | 65.9/91.6/17.3 | 88.9/89.2/0.8 |

- Dart: most of the kit's false ones are new Dart forms the parser does not know.
- C++: 1,093 parse errors on macros weaken this row's truth.
- OCaml: the kit was written in the [live run](#live-run) and is not shipped. On lwt it missed local functions with parameters inside functions; `class type` methods were counted false.

## The patterns the tools carried before the kits

The patterns that stood in each tool, found by name, on the same repositories.

| Language | Found |
| --- | --- |
| Java | 74 |
| Kotlin | 33 |
| C# | 18 |
| Ruby | 96 |
| TypeScript | 87 |
| Go, Python, JavaScript, Rust | 100 |

An outline listed no method for Java, Kotlin and C#.

## Shipped kits of the languages known before

Judged the same way.

| Language | Repository | Found / whole / false |
| --- | --- | --- |
| Go | caddy | 100/100/0 |
| Python | django | 100/100/0 |
| TypeScript | zod | 99.8/100/2.9 |
| TSX | | 100/100/0 |
| JavaScript | | 100/100/0 |
| Rust | ripgrep | 97.7/100/0.1 |
| Shell | | 93.9/99.2/0 |
| Zig (functions only) | | 100/100 (found / whole) |

## Model and effort

v3. Price and found on the own repository -> the second one (Haskell: named).

| Setup | Dart | Kotlin | Haskell |
| --- | --- | --- | --- |
| Sonnet low | $0.32, 95.8 -> 95.3 | $0.37, 100 -> 98.0 | $0.77, 94.5 -> 80.5 |
| Sonnet medium (ships) | $0.34, 95.8 -> 95.3 | $0.39, 100 -> 98.0 | $0.65, 99.8 -> 97.8 |
| Sonnet medium, second run | $0.42, 95.5 -> 95.7 | $0.38, 99.9 -> 42.6 | $0.66, 94.5 -> 80.6 |
| Sonnet high | $0.57, 95.9 -> 95.2 | $0.45, 100 -> 98.0 | $1.65, 83.2 -> 68.4 |
| Haiku medium | $0.26, 95.8 -> 95.3 (false 9.8) | $0.22, 98.3 -> 96.9 | $0.53, 93.2 -> 75.4 |
| Opus low | $1.10, 96.0 -> 95.4 (false 7.7) | $0.97, second repository 97.9 | $1.26, 94.8 -> 82.5 |

- The second Sonnet medium run on Kotlin read 42.6 because the names kept their backticks; the engine strips them for every kit.
- Dart and Kotlin do not separate the efforts. Haskell varies between runs as much as between setups, so the shipped Haskell kit is the best of its runs, each judged on a second repository, so its figure there is optimistic.

## Live run

A plain Claude Code chat in an OCaml project: no kit shipped, no OCaml on the machine. Two chats, one run each, main chat Sonnet medium.

### A question

A "how does …" question. The line about the missing kit was seen, no agent spawned, right answer.

### A build

A summary line per test suite, with a test.

- The kit agent ran first, proven after one score in 2 min 3 s (22 of 22 held-out definitions found).
- Then the foreman, whose scout read OCaml through the new kit.
- The feature was built with its test and the expected outputs of 42 cases.
- The whole chat: $1.33 in 365 s.

The OCaml kit does not ship: 88.9% found on a project it never saw is under the bar of 95.

## The tools with and without kits

### flights:reviewer

**Model:** Sonnet medium — **Runs:** one each

Six real changes with 8 planted defects each, in C#, Java, Kotlin, Ruby, Swift and TypeScript. Plain Opus found 45 of 48 for $4.39.

| | Without kits | With kits |
| --- | --- | --- |
| Defects found | 47 of 48 | 47 of 48 |
| Price | $2.74 | $2.62 |

### scout

**Runs:** mean of three, range in brackets

16 real past commits in eight repositories (C#, Java, Kotlin, Ruby, Swift, PHP, Elixir, TypeScript), the places each commit changed as key.

| | Without kits | With kits |
| --- | --- | --- |
| Code places opened, of 261 | 251 (235-260) | 241 (229-259) |
| Test places opened, of 93 | 84 (82-86) | 85 (83-87) |
| Price | $0.74 | $0.76 |

### Reading

No measurable difference. The scout's spread sits in two tasks of the Swift repository: in the larger one a single file holds 25 of 45 places and is left out in 1 of 3 runs without kits and 2 of 3 with them. A review reads the diff itself and a scout opens whole parts of files, so neither leaned on the old patterns. What the kits change is [the old patterns](#the-patterns-the-tools-carried-before-the-kits) against [the kits](#general-patterns-against-the-kit): asking for a definition by name, an outline, the map, and which files are tests.
