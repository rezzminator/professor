---
name: design:test-suite
description: Designs every test tier — its validity law, the live tier as one tree of owner steps, the project's testing rules; `/design:test-suite <project|subsystem>`, "design our test suite", "refactor the e2e suite", before building any test harness. Returns a design document and the rules, placed or waiting; edits no code. Source-tree layout → /design:codebase.
argument-hint: <project|subsystem>
---

# Integration Suite

Each rule's reasoning, and the harness contract of step 6, live in the design record, read from disk:

```bash
DESIGN="$(cd "$(dirname "$(readlink -f "$HOME/.claude/commands/design/test-suite.md")")/../../../../docs/design/integration-suite" && pwd)"
```

Run it first; when it fails, or `$DESIGN` lacks `journey-tree.md`, `laws.md`, `validity.md`, `field-lessons.md` or `test-rules.md`, stop and report `DESIGN-UNREACHABLE <the directory the cd tried>`. `<file> § <heading>` names a section of a file in `$DESIGN`; one ending a line holds that line's reasoning: read it before a judgement the line leaves open. This command governs where a design section differs; `journey-tree.md § What it replaced` lists the sections it supersedes. Before step 1, read `$DESIGN/journey-tree.md` whole.

## Inputs

- target: a project's test suite, or one subsystem. With no live tier (a library, a tool with no running state, an owner who asks for none), every step runs, the live-tier parts answering `none — <reason>`.
- live tree: the entry registries (router, command tree, job registry, tool list; a library's exported interface), build configuration, settings schema and existing tests, read from code, never docs or memory.
- fix history: the version-control log and issue tracker, source of the escapes.
- orientation file: the project's test tiers, isolation rules and what a test run may never touch; each absent one is an Open ruling.
- owner: the step 10 rulings.

## Terms

- unit tier: every door behind a seam, parallel, seconds; hermetic tier: the real binary or server as a separate process against scripted mocks, loopback network only; live tier: the installed product on a machine, driven through the owner's entries.
- door: an outside-world contact (clock, process, filesystem, network, environment); seam: the one interface in front of a door, its fake in the fakes directory, the one test-tree directory of fakes.
- entry: a way the owner starts an action (keys typed into a real terminal, a click in a real browser, the public command line, an integration's own call); internal entry: one the owner never uses (a hidden subcommand, a direct call into product code).
- machine: the disposable host the live tier runs on (a container booting the real service manager, a VM, a CI runner), set up as the owner's own.
- step: one owner action through an entry, what the owner then sees, and the reads of the state underneath; one small file.
- tree: the one file ordering the steps; node: one place in it, named by its path from the root, its id and its run filter.
- chain: children run in order, each from the state its predecessor left; together node: one whose children run concurrently; branch: a together node's child with its whole subtree; join: the node after a together node, started once every branch finished; trunk: the chain of the owner's commonest day, root to leaf.
- escape: a defect a user met while the suite passed; the step walking its path passed blind.
- watched red: the product statement a test guards broken in a scratch copy, the test seen failing on it with readable evidence; never committed.
- log gate: the activity-log records written while a step ran, read after it; an undeclared error record fails the step.
- consistency check: every live entity listed once, its process and window present, no orphan process, no stale indicator, its name equal on every surface.

## Names

Names are kebab-case domain words, one string on every surface (file stem, node name, run filter, log field): no single letter, date, bug id, ordinal, wave or team word; unique among siblings. A name stating a property (durable, recovers, idempotent, exclusive, retries) needs a body creating the violating condition: restart, kill, replay, concurrent, expire, revoke, or a scripted fault. A resource a step creates (account, session, workspace, record) takes a run-unique name from the harness.

## Laws

### Where each tier gates

- Gates: when each tier runs is an owner ruling (step 10). The live tree runs on every OS the Tiers section lists, paid or credentialed dependencies through their recorded mocks or fakes, all real in the release run. No run below release holds a credential or calls a paid or live dependency; each denies outbound network where the platform allows. `laws.md § Law 1` `field-lessons.md § What the owner removed`
- CI machine: the unit and hermetic blocking commands also run natively on the runner's image, on the shipped runtime, parallelism sized to the runner; gate and harness scripts target the strictest shell, core utilities and inherited signal state, self-tested on a lost creation race and an ignored signal; each CI job prints its CPUs and memory under a hung-only time bound; one command runs one OS's tree on CI over uncommitted work. `field-lessons.md § The CI machine`
- Mocks: one scripted mock per external dependency family, speaking its real protocol both ways (replies; events and callbacks into the product) from a scenario file, shapes and event order recorded from the real dependency at release, re-recorded when a defect traces to one it lacked; an unscripted request fails the test by name. Every internal fake, in the fakes directory, passes the real implementation's contract cases (event order included), run against both. A did-not-happen assertion counts only beside proof the double can make it happen. No test swaps a product module in place for an inline stand-in. `laws.md § Law 2` `field-lessons.md § Fakes and mocks in practice`
- Tier spend: a tier holds only what the one below cannot observe: hermetic, a process boundary, real I/O, a boot path or the assembled artifact; live, the owner's path reaching a decision. A step never re-proves a decision a unit test pins; another literal input is a table-driven unit case. `laws.md § Law 3`
- Boot: hermetic boots the production entry point from the build output as a separate process, with production's module resolution and configuration path; live installs as the owner does. An in-process boot needs a self-test proving one instance of every stateful library and identical behaviour in both modes. `laws.md § Law 4`
- LLM steps: one end-to-end release run on a weaker, non-frontier model at its highest reasoning setting (both owner rulings) passes on the asserted end state, never the model's claim. `laws.md § Law 5`

### The live tree

- Shape: one tree file, one small file per step. Read, the tree is the plan; run, the report: every node's verdict on one timeline. `journey-tree.md § The shape` `field-lessons.md § What the owner removed`
- Fork or chain: steps only sharing a starting point fork, as siblings or branches; a step chains under another only when it needs what that one left. A failed step blocks only its descendants; every other branch runs and reports.
- Ownership: a together node's branches run at once, each owning what it creates under a run-unique name (session, server, account, workspace), reading only that, and stopping what it started when its subtree ends, failed or not. Machine-wide checks and machine-changing steps (install, restart, upgrade, uninstall) run only at joins, alone. `laws.md § Law 10`
- Shared state: under a together node the product's shared state is a resource: a machine-wide step waits for background jobs to rest; shared-store access goes through one lock-waiting helper; a shared file is replaced by one atomic rename; a per-identity server-side allowance (one-time-code replay window, lockout count) belongs to the identity's branch, a helper that cannot sign in failing by naming the sign-in; the harness meters requests against the product's rate limit, failing by name first; steps on an entity a downstream serialises chain; ports and mock bases come per run from one registry, a held one refused by name. `field-lessons.md § The product's own shared state`
- Entries: every action is the owner's: typed into a real terminal running the owner's login shell with the multiplexer inside, clicked in a real browser, or run as the public command. A direct command or internal entry only reads state, seeds or tears down; neither it, a forced or script click, nor a load by address stands in for an action. Every press and keystroke goes through one input function acting as a person, failing where a person could not reach the control; a row is chosen by moving to it and reading it selected, never by counting presses; once a screen's program exits, the step asserts from state. `laws.md § Law 33` `field-lessons.md § The owner's hand`
- Operating systems: steps type only commands every listed OS accepts; a real kernel difference lives in a per-OS twin step file; socket scratch roots are short; in-product instrumentation (coverage, profiling) is proven on a listed OS before it is switched on there. `field-lessons.md § Operating-system differences`
- Step: hands first, then reads. Act through the entry; wait for what the owner sees, a short literal they would recognise, never a pattern over layout; then read the state behind the screen (the product's machine-readable listing, its database, the multiplexer's or browser's own state, the process table, the files it wrote) and assert exact values; the read is the second check, never a substitute for the first. Side effects are caught once, globally: the log gate after every step, the consistency check at each branch's end over what it owns and machine-wide at each join.
- Settled: a step acts only on a settled screen: the element it read changed and reads the same on two polls, or the program's end-of-frame marker arrived (the terminal driver shows a frame only with no synchronized update open); a browser step navigates only once the page's own requests ended. A wait is armed before the action causing its effect, on the condition the next action needs, never an earlier correlate (a file written, a log line). `field-lessons.md § Settled screens and armed waits`
- Breadth: the tree grows from evidence only. An escape becomes an assertion on the step that walked past it, watched red on the unfixed code, a comment at the assertion naming the defect; where no step walked its path, the tree gains one that does. A new feature adds a step. Combinations are never multiplied out. `validity.md § Law 35` `field-lessons.md § What the owner removed`
- Not covered: a step the product or its fakes cannot play, or a defect this repository cannot fix (upstream, absent hardware), is left out and named under Not covered with what it needs or its external reference: never skipped, never a placeholder node, never a known-gap list.
- Machine: the live tree runs on a machine it may spend, set up as the owner's own (login shell, multiplexer or browser, projects and nested projects, configuration, launcher), network only as the design declares. Every container, directory and artifact is named for its run, so runs never collide; a failure keeps the evidence and removes the machine, a pass removes both; a machine-keep flag, if offered, is off by default. `laws.md § Law 34` `field-lessons.md § What the owner removed`
- Seeds: every seed is checked against the current and the previous release's schema and re-runs over a store holding an earlier release's rows; a seed check that cannot look fails. `field-lessons.md § Seed data`
- Upgrade: an upgrade proven on a machine keeping the previous release's state re-runs every step and seed on it; the upgrade step carries what that release created (signed-in sessions, links sent, work in flight), a carry it cannot observe proven by its refusal; every environment-specific name and address (cookie, origin, host, port, log form) is read from the target, any other origin refused. `field-lessons.md § The release machine and the upgrade`
- Speed: every run prints its wall time, machine load and CPU count. The whole tree and the unit and hermetic tiers carry a time target, a branch optionally; the tree's is set on the first green trunk, before another branch is written. A run over target prints one warning line, measured and target seconds, and exits zero; time fails a run only through a hung-only limit (Observation, CI machine). `journey-tree.md § Speed` `field-lessons.md § Time is measured, never judged`

### What a verdict means

- Verdict: a test or step passes on its assertions plus a clean log slice, an error it causes on purpose declared by the step. No expected value comes from an LLM's claim; an LLM reading screenshots only advises, given a plain-words label of what each screen should show and a check that the picture is the intended page. `laws.md § Law 11` `field-lessons.md § LLM reviewers`
- Log gate: proven on each environment's log format; a declaration stays open for the declared relay lag of asynchronous log sources; a concurrent sibling's declared errors are judged before a step fails for them; an allow entry spans one route and one line at most, pinned by a test holding the exact real line beside a sibling line that must still fail; one deliberately faulted, plainly named step proves the gate sees. `field-lessons.md § The log gate in practice`
- Oracle: the expected side is a literal, fixture, golden or test-created value, never a call into product code or a value read from rendered assets (message, translation, template files). Assert the value differing between correct and broken behaviour (code, actor, destination, stored row), never existence, truthiness, any value, a length alone, a disjunction of accepted values, an exception's class without its code, or an exit status alone. A count derives from what the test created. Where a test and a ratified spec disagree, the product is wrong. Two product artifacts that must agree (a store's schema, the code's definitions) get one drift test. LLM output is asserted by its parsed structure, its recorded response replayed at the hermetic tier, and its deterministic post-processing. `laws.md § Law 12`
- Watched red: every test and step is watched red once, when written, on a one-statement break of the product code it guards (no inserted exit or throw); a guard with allow and deny outcomes both ways, a bound at the boundary and one step either side. The change adding the test names the break. `laws.md § Law 13`
- Three outcomes: every check, runner, filter and CI step has pass, fail and could-not-look, the last exiting non-zero under its own name: an enumerator that read nothing, a missing log slice, an unreachable dependency, a killed run. No test skips itself; an unreachable dependency or a missing credential is an error. A CI job that `needs:` another runs `if: always()` and checks each needed job's result: a skipped required check counts as passed. `laws.md § Law 15` `field-lessons.md § Time is measured, never judged`
- Evidence: a failed step keeps what the owner needs to see the failure: every terminal's screen as text and raw bytes (a browser's screenshot and page), the log slice, the product's listing and the process table, the screen also printed in the test log; a passing step keeps nothing. Evidence never fails the report: reads portable across the listed OSes, a failed read noted and skipped, CI uploading it on a red. `field-lessons.md § Evidence that cannot fail`
- Observation: a probe reads, never consumes (a queue's attributes, never its message). No test, step, fixture or harness wait sleeps, takes a duration, or asserts elapsed time or its own speed: every wait goes through one wait function on a named, observable condition; one hung-only limit ends a wait that would never finish, printing what it waited for and the last value seen. Only the clock seam is faked, never every timer, and it moves only when the test moves it; a time-driven job is proven by arranging its time-dependent state (backdated rows) and invoking its handler, never by awaiting its schedule. `laws.md § Law 16` `field-lessons.md § Time is measured, never judged` `field-lessons.md § Scheduled jobs`
- Scoped reads: every read of a store another test or branch writes filters on an id it created (no count, first row or "the only" row over shared state); shared identities are provisioned by the machine setup and read, never asserted as a test's own. `laws.md § Law 10`
- Activity log: a product with a runtime writes one structured log per environment root, at debug under test; every record carries its operation and the ids in play; the harness injects the run id and node path into every process and request it starts, the product carrying them through its queues and jobs. One redaction test covers credentials, tokens, prompt bodies and personal data. `laws.md § Law 17`
- Goldens: output whose bytes are the interface (an emitted command, a generated file, a rendered structure) is pinned by a golden changed in the output's commit, never generated from rendered assets nor written by the test comparing it, its first capture reviewed before it pins. Meaning-bearing copy (legal, safety, an AI disclosure, an attribution, owner-ruled wording) is pinned per locale by a literal in exactly one test. Other copy is asserted structurally (element, key, position), save on a terminal screen, where the text is the structure. `laws.md § Law 18`
- Flakes: a flaky test is a defect with an owner, fixed, never quarantined or retried. The unit and hermetic tiers run shuffled in one scheduled leg; a failure seen only shuffled, or only while branches overlap, is a shared-state defect. `validity.md § Law 21`
- Bound to the tree: a verdict counts only for the tree it ran on; a gate accepts only a run on the change it gates. `validity.md § Law 22`

### What a test may not be

- Blocking command: the design names each tier's exact blocking command, which collects every test file exactly once; every CI step running a check blocks and proves by an enumeration or a count that it ran what it names. A container running as root proves no permission refusal: such a test runs where permissions bind. `validity.md § Law 23` `field-lessons.md § Evidence that cannot fail`
- Retirement: an old suite is a list of claims to check, never a source of fixtures or expected values. Each claim guarding an escape lands as an assertion on the step or test walking its path; the retiring change names every other claim it drops, and why. `journey-tree.md § Retiring an old suite`
- Product only: tests cover behaviour a user, operator or integration invokes on the running or installed product. Build, lint, format and generate scripts, CI structure, the toolchain and dependency versions are not product: a configuration invariant lives in one policy lint, a version pin in the lockfile. `validity.md § Law 25`
- Migrations: the mechanism is tested with fabricated migrations in the scratch-migration directory (ordering, a half-applied step, a rollback, a second run changing nothing); the schema by introspecting a freshly migrated store against the code's definitions; the upgrade from the previous release is a live step. No test names a shipped migration, parses migration text, migrates to a named version or restores a dump outside the machine setup. `validity.md § Law 26`
- Source is no subject: no test opens product source, configuration, prompts or build output as its subject; a source invariant is a lint rule with one planted violation; an absence is asserted only by such a rule, tagged security or privacy. A file the product wrote at run time is output (Goldens). `validity.md § Law 27`
- One contract: one test per contract per tier; tests differing only in a literal are one table-driven test; a token-based clone detector runs over the test tree under its own baseline. `validity.md § Law 28`
- Environment: the suite assembles its configuration from its own run root and gives one result under any ambient configuration. In one scheduled leg, and on every change touching the settings paths, the unit tier runs twice, under the base configuration and with every settings key perturbed to a valid alternative, results identical. A test resolves no setting at import time. `validity.md § Law 29`
- Host: every tier's entry point refuses to run where it could touch live state (the live tier's off its machine), exiting non-zero with one line, never a skip, its admission check on evidence an exported variable cannot fake. Every unit test binary arms a tripwire failing a test whose product code starts a real process, looks up a host tool or waits on the real clock, naming the production site. Isolation is proven by a run with hostile ambient files planted (ignored configuration, global version-control configuration, local settings) and one over a tracked-files-only checkout. `field-lessons.md § Tiers that cannot touch the host`
- Run hygiene: every executable a test writes goes through one writer no concurrent fork can inherit; every harness descriptor is close-on-exec; cleanup runs however a run ends (interrupt, terminate, hang-up, exit), its guard set before the command creating the resource; every kept cache and scratch area has a size limit with an enforcement point; a full disk fails by name. `field-lessons.md § Parallel-run hygiene`
- Doubles: fakes and stubs live only in the fakes directory. Production never selects an in-process stand-in or a no-op from configuration nor substitutes a no-op for a missing key: it refuses to boot, one hermetic boot with every required key blank asserting a refusal naming each. The hermetic and live tiers reach a mock through an endpoint override accepting only a loopback address, refused at boot by the production profile: one test asserting the refusal, one check that the run used the mock. Production source, contracts and CI files never name a test file or path, save a CI file's blocking command. `validity.md § Law 30` `field-lessons.md § Fakes and mocks in practice`
- Fixtures: test, step and harness files stay under the design's declared size ceiling; fixtures carry no absolute host path, captured process id or personal data, and a captured run log is never a fixture. `validity.md § Law 31`

## Refused shapes

Each shape is a rule in the project's linter, or one small script where the linter cannot express it, with one planted violation, run by the blocking command; violations already in the tree sit in a shrink-only baseline anchored on signatures (the enclosing symbol plus the normalised statement), never a line number. A finding's message says what to write instead and names the rule governing it (§ Rules). What each searches for: `validity.md § The refused shapes`

| Shape | Law | Scope |
| --- | --- | --- |
| Fail-open verdict | Three outcomes, Flakes | checks, scanners, lint rules, filters, runner configurations, CI files |
| Weak oracle | Oracle | every test tree |
| Tautological oracle | Oracle, Goldens | every test tree |
| Unscoped read | Scoped reads, Ownership | test trees of a tier sharing a store; branch steps |
| Wall-clock wait | Observation | every test, test-support and fixture file and the harness; no baseline |
| Consuming probe | Observation | step files and the harness |
| Toolchain as product | Product only | every test tree |
| Shipped migration content | Migrations | every test tree outside the scratch-migration directory |
| Lint-as-test, tombstone | Source is no subject | every test tree |
| Self-skip | Three outcomes, Not covered | every test tree |
| Double in production, test cited by production | Doubles | production source, contracts, CI files |
| Second logging path | Activity log | production source of a product with a runtime |
| Line-anchored exemption | Refused shapes | baselines and allow lists |
| Machine in a fixture | Fixtures | fixture directories |
| Internal entry, forced or script click, load by address as action | Entries | step files |

## Rules

A rule gives the agent writing a test this project's own answer at the file it is writing. `test-rules.md § Why three carriers`

- Which: one per concern where a writer who knows how to test still goes wrong here, because the project has its own answer: its door, its fake, its command, its owner's decision. Each names its evidence: an escape, a refused shape's violation count, a decision of this run. No evidence, no rule; a small project may get one, or `none — <reason>`. A rule never restates what already reaches the writer: the flights testing rule its builder carries, the testing manual, another rule.
- Kinds: waits, reach of a tier, live steps, surface contract, protected measurement, OS doors, hand runs; an open list, never a quota. When each is placed, on which files, and what it holds: `test-rules.md § Kinds`
- Shape: it opens on the moment of the mistake. One list, in this order: the right call, copyable; one `✗ <what the writer was about to type> → ✓ <what to write>` item per mistake; limits and exemptions; last, the guard's command and the lines review alone holds. Reasons and long mechanism go to the testing manual or the design document. `test-rules.md § A filled rule`
- Guard: a refused shape or a § Checks row wherever a check can hold the law.
- Placement: `/law:rules` § Placing a rule from a design. The pointer line of a rule on test files goes in the testing manual's Where a test lives section; of a rule on product files, in the orientation file.

## Layout

The live tier's files, named for the stack in the design; nothing else is written for it:

```text
harness/       product-agnostic: tree walker, step context, terminal or browser driver; tested in the normal gate
<suite>/
  tree         the one tree file
  state        the value handed down the tree
  step_<name>  one step each
  reads        the shared state reads, the consistency check, the log gate
machine/       the machine definition; the script that builds and boots it, runs the suite inside, collects the evidence
```

## Procedure

Steps 1–3 run together, then 4–10 in order.

### 1. Read the product

Read `journey-tree.md § Reading the product`.

- Entries: from the built product's registries, never docs, every capability with the owner's entries into it, one collection pass per surface, each naming what it could not read; an empty pass is `DERIVE-FAILED` until its enumerator provably ran.
- Escapes: from the fix history, every fixed defect a user met that no test caught, by area and entry; the areas breaking again get the trunk first.
- Existing tests: per tier, what each holds and its blocking command; which stay and which retire (Retirement).

### 2. Doors and seams

Read `integration-suite.md § 3. Doors` and `laws.md § Law 2`.

- Trace every door; the seam plan gives each mechanism one seam (one clock, process runner, environment reader, client interface per external service), its fake in the fakes directory; the harness's hung-only limit reads the clock seam.
- The mocks per dependency family (Mocks); the rendered-from set (message, translation, template files) from the build configuration.
- Up to ten environment edge-case fixtures that bite this project (a read-only home, a symlinked configuration directory, a case-folding filesystem, a webhook delivered twice, clock skew, an expired credential, two concurrent writers), none for a behaviour the product lacks.

### 3. Research

Read `integration-suite.md § 4. Research`.

Run two cited passes: the nearest neighbour projects (their CI configurations, testing docs, regression post-mortems) and the literature. Each adopted finding becomes a decision with its source under Prior art; a source not fetched is named unverified; a question only this machine can answer (the concurrency sweet spot, the boot cost) is marked `measure here`. Without a fetch tool, report `RESEARCH-NOT-RUN — no fetch tool`.

### 4. The machine

Read `laws.md § Law 34`. With no live tier, sections 5–7 read `none — <reason>`.

Define it per Machine: the owner's setup read from the owner's own machine, the dependencies (real, recorded mock or fake), the service manager when the product installs services, the network policy, the admission check, an image built once per hash of its inputs and never rebuilt by a product edit, and what is kept across runs (an image, a module cache) and what each run removes.

### 5. The tree

Read `journey-tree.md § The shape`.

- Draw the trunk first: the owner's commonest day from install to uninstall, through the entries the escapes cluster on.
- Fork, chain and place the joins per Fork or chain, Ownership and Step.
- One row per step: `<node path> · types or clicks:<the exact keys or command> · sees:<the literal> · underneath:<each state read and its exact value> · escapes:<the escapes it asserts>`. A step played by several branches is one function working from the state handed down, never from names written into it.
- Define the consistency check over what the product shows at once.

Drawn for an invented editor product, `═` marking branches that run together:

```text
install
├─ day                     together
│  ├═ cli ─ list ─ export
│  ├═ editor ─ open-project ─ edit ─ reload ─ close ─ reopen-from-history
│  ╚═ second-account ─ sign-in ─ switch ─ sign-out
├─ consistency             the whole machine after the day
├─ restart ─ sessions-return
└─ uninstall               the owner's own files untouched
```

### 6. Harness

Read `journey-tree.md § The harness`: the contract, binding as § Laws does. Adapt it to the product's own test language and write every item of it into the design's Harness section: runner, tree, context, terminal or browser, evidence, machine, and each self-test with its exact value.

### 7. Activity log

Read `laws.md § Law 17`. With no runtime (a library, a UI component suite), section 8 reads `none — <reason>`.

The logger itself (module, record, levels, redaction and its test, rotation) comes from the project's `/design:observability` design; with none, run `/design:observability design logging <target>` first, its build a step before the suite's. Hold it to Activity log and design what the tests add: one JSON-lines stream per environment root, one destination for a product of several processes; the injected run id and node path on every record; the seams of step 2 wrapped, never the call sites; the level per environment; the log gate's reader (a filter by time window, level, run and node).

### 8. Speed

Read `journey-tree.md § Speed`.

Set the targets per Speed, a branch's through the run filter. The per-change policy: while working, the affected unit and hermetic tests and the touched branch through the run filter. Price nothing on paper: a trunk over the tree's target re-cuts the tree before another branch is written.

### 9. Rules

Read `test-rules.md` whole and load `/law:rules`.

Count each refused shape's violations in the test tree; with the escapes of step 1 and this run's decisions they are the evidence. Write each rule § Rules admits into `rules/` beside `design.md`. After step 10, place each rule whose right call exists; one whose door, fake or script is still to be built waits for that build step, one resting on an open ruling for that ruling.

### 10. Owner review

The owner rules: when each tier runs; a real dependency versus a mock or fake, per tier; the machine's setup against the owner's own; the OSes the tree runs on; the trunk and which escapes go first; the speed targets; the logging framework; the LLM and setting running the LLM-driven steps at release; the size ceiling. Present each research finding and draft decision in one plain line; each ruling moves from Open rulings into the section it changes. With no owner present, every item stays under Open rulings, recommendation first, and the document is marked `DRAFT — unruled`.

## Output and build order

Write the design document to the path the request names, else `<the project's design-doc directory, else docs/design>/<target>-integration-suite/design.md`, its rules in `rules/` beside it, and state the path in the reply. Edit no product code and no test: a placed rule and its pointer line are the run's only edits to the project. Each section is a `## <n>. <name>` heading:

1. Tiers: per tier what it asserts, what it fakes, when it runs as the owner ruled, its exact blocking command and boot; the OSes the tree runs on; the settings paths triggering the double run; when the scheduled leg runs
2. The product read: entries, the escapes by area and entry, the existing tests kept and retiring
3. Doors and seams: the seam plan, the fakes directory, the mocks, the fixtures, the rendered-from set
4. Prior art: adopted, avoided, `measure here`, each with its source
5. The machine
6. The tree: the drawing, the step rows, the consistency check
7. Harness: the contract adapted to the stack, the layout, the self-tests
8. Activity log
9. Speed: the targets, the per-change policy
10. Rules: per rule its file, scope, evidence, guard, pointer line and state (placed at a path, or waiting for a build step or a ruling)
11. Build order: below
12. Not covered: every step and surface left out, with what it needs or its external reference
13. Open rulings

A section with nothing to design has `none — <reason>` as its whole body; a tier with no tests is its Tiers line `<tier>: none — <reason>`.

Build order, by risk and dependency; on a live tier each phase ends on a run the owner can watch:

1. Run isolation, the blocking commands, the unit and hermetic speed targets.
2. Seams, fakes with their contract suites, and fixtures; then the packages converted in batches with disjoint file sets.
3. The activity log, then the mocks.
4. The harness with its self-tests, then the machine.
5. The trunk, green end to end on every listed OS, its wall time measured, then watched red three times: a break in two of its paths and the revert of a real past fix, each failing exactly the expected step with a readable screen, only its descendants blocked, the other branches passing.
6. The fork: the remaining branches, several builders at once, each owning one branch (its step files and its own tree-file lines; the shared state and reads files changed only by adding). A step's builder lands the assertions for the escapes it walks past. A branch joins when green alone three times through the run filter, every step watched red; the whole tree is done when green twice, its timeline showing the branches overlapping.
7. The tree wired into CI on every listed OS, run when the owner ruled; the old suite retired in that change (Retirement).

Each waiting rule lands in the phase that builds the last thing it names: hand runs in 1; waits, reach of a tier and OS doors in 2; live steps in 4; a surface contract in 5 or 6, with the steps citing its clauses; a protected measurement with the script that writes it.

With no live tier, steps 4–7 drop, and done is one green run of the blocking commands on the change.

## Checks

The refused-shape rules plus these rows, run by the blocking command in the project's linter or one checks script, each with the three-state protocol of `/design:codebase` § Protocol, each proving its inputs non-empty before comparing:

| Check | FAIL on | ERROR on |
| --- | --- | --- |
| `collected` | a test file the blocking command does not collect, or collects twice; a listed OS with no CI job running the tree | the CI configuration or the blocking run's log unreadable |
| `names` | beyond its baseline, a name breaking Names, or a property word whose test body creates no violating condition | no names read |
| `clones` | a clone in the test tree beyond its baseline | the detector absent, or it matched no files |
| `size` | a test, step or harness file above the size ceiling beyond its baseline | the ceiling not declared |
| `env-twice` | the unit tier's results differ between the base and the perturbed configuration | no scheduled-leg result readable |

Before the reply the run itself runs `rule` and `globs` (`/law:rules` § Placing a rule from a design) over the rules of section 10, their lines in the reply.

## Where enforcement ends

Read `integration-suite.md § The threat model`.

The checks stop accident, laziness and the pull toward green, not forgery. Every baseline and the size ceiling are read at the merge base and in the working tree, the stricter applying, so a loosening takes effect only from the next landing. At every landing the suite reviewer reads what no check judges: every loosening; a re-run sample of the named watched reds; each added step's screen literal and reads against what the owner sees and what lies underneath; each escape's step against the defect's path; a chain whose steps only share a starting point, which forks.

## Hand-off

The design is reviewed before anything is built: a trunk off the owner's commonest day, a chain that should fork, a branch reading what it does not own, a step acting through an internal entry, an escape with no step, a check whose broken state would read as PASS. The project's testing manual carries the per-change duty under its Suite duties section (a feature lands with its watched-red step or test; an escape's fix with its assertion per Breadth), the refused shapes under What not to test and each rule's pointer line under Where a test lives; a law only the design document holds is not in force. Whether a rule works is read later from history: `test-rules.md § Reading the effect`

In a project installed from this blueprint, a flights foreman builds the suite in Build order, one per branch on the fork; the flights lander runs the blocking commands, the touched branch while it fixes and the whole tree in its full gate, and does the reviewer's reading. Elsewhere the owner assigns the build, the runs and the review.

The suite's weight is part of its verdict: one tree of small owner steps, typed through the owner's own entries, running together and growing only from escapes.
