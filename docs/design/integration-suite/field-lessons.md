# Field lessons

On 2026-12-08 the [`/design:test-suite`](../../../templates/global/commands/design/test-suite.md) command was audited against the fix history of two suites built from it: this repository's journey (with its hermetic tier and the fence) and a web product's browser-driven release suite. This file holds, per lesson, the rule the command now states, the failure it prevents and the evidence. Where it differs from [laws.md](laws.md), [validity.md](validity.md) or [journey-tree.md](journey-tree.md), this file and the command govern.

## Contents

- [Time is measured, never judged](#time-is-measured-never-judged)
- [Settled screens and armed waits](#settled-screens-and-armed-waits)
- [The CI machine](#the-ci-machine)
- [Operating-system differences](#operating-system-differences)
- [Tiers that cannot touch the host](#tiers-that-cannot-touch-the-host)
- [The product's own shared state](#the-products-own-shared-state)
- [Seed data](#seed-data)
- [The release machine and the upgrade](#the-release-machine-and-the-upgrade)
- [The log gate in practice](#the-log-gate-in-practice)
- [Parallel-run hygiene](#parallel-run-hygiene)
- [The owner's hand](#the-owners-hand)
- [Fakes and mocks in practice](#fakes-and-mocks-in-practice)
- [Scheduled jobs](#scheduled-jobs)
- [LLM reviewers](#llm-reviewers)
- [Evidence that cannot fail](#evidence-that-cannot-fail)
- [What the owner removed](#what-the-owner-removed)

## Time is measured, never judged

**Rule.** A run's wall time is printed on every run with the machine's load and CPU count. Over its target a run prints one warning and still passes; a per-branch target is optional; the only time-based failure is one hung-only limit ending a wait that would never finish. No test, step, fixture or harness wait sleeps, takes a duration or asserts elapsed time: there is one wait door taking a named condition, a scan check with no exceptions, and a tripwire in every unit test binary that fails a test making product code wait on the real clock. A clock moves only when the test moves it.

**Prevents.** A loaded machine turning a correct run red. In this repository gate steps timed out around load 50, and wall-ceiling assertions failed with correct results in 8 of 10 gate runs and in 0 of 52 run alone.

**Evidence.** 4d43dbee4 (no test waits on wall-clock time: zero real-clock sites in 3214 Go test files and 84 shell test files), 82c68a466, e58bc74ee, 94179ea15. The other suite added a rerun-alone rule to tell contention from a defect, which a warning makes unnecessary. Owner ruling 2026-12-08: limits warn, they never fail; a red test is fixed, never rerun to green.

## Settled screens and armed waits

**Rule.** A step acts only on a settled screen: the element read has changed and reads the same on two polls, or the program's end-of-frame marker arrived; the terminal driver shows a frame only when no synchronized update is open. A browser step navigates only once the page's own requests ended. A wait is armed before the action that causes its effect, and the awaited condition is the one the next action depends on, never an earlier correlate.

**Prevents.** A half-drawn frame read as a valid older state, a second key sent, the wrong row opened; a fast answer missed; a navigation cancelling in-flight queries and logging a false error in every concurrent step's window.

**Evidence.** c2ff266b4, 6c4088c8f, 027beadbf, 3f66107bc, b70108198, 21da41cfa, 30208f906, 1f84cec23, 1d1a48a77: seven mid-repaint fixes and seven acted-before-ready fixes, several macOS-only because of smaller terminal reads. The browser suite failed three nodes in one trial on a navigation that cancelled a dashboard's queries.

## The CI machine

**Rule.** The lower tiers' blocking command also runs natively on the CI runner's image. Gate and harness scripts are written for the strictest shell, core utilities and inherited signal state, and carry self-tests for a lost creation race and an ignored signal. Every job has a time bound and prints its CPUs and memory; parallelism is sized to the runner; the gate runs on the runtime the product ships; one command runs one operating system's tree on CI against uncommitted work.

**Prevents.** Green in the project's container, red on the hosted runner.

**Evidence.** 6766e18f0 (a `mkdir` that exits 0 when it loses the creation race), 211c7dcbc (six steps red on the runner, green in the fence), 0f93a193c, 249257504, 1da3b0ecf, a530cb377, 477259e02 (the one-OS CI run; before it, other-OS reds surfaced only at three release cuts). The browser suite ran four browsers on a two-CPU runner into its 30-minute bound, and gated a deploy on a runtime version it did not ship.

## Operating-system differences

**Rule.** Steps type only commands every listed operating system accepts; a real kernel difference lives in a per-OS twin file; socket scratch roots are short; instrumentation running inside the product is proven on each listed OS before it is switched on there.

**Prevents.** Reds found one CI round at a time.

**Evidence.** f3ce88db9, 7f89dff64, 3cd0232c8, dd11aaa3f, e360d2fd2, 80ff07b33, 3e79af606 (31 failing tests), 65e2ff3bd (104 against 108 byte socket paths), and the coverage runtime fault already described in [journey-tree.md](journey-tree.md) § Profile and coverage.

## Tiers that cannot touch the host

**Rule.** Every tier's entry point refuses to run where it could touch live state, on evidence an exported variable cannot fake. The unit tier arms a tripwire refusing any real process start or host-tool lookup. Isolation is proven by a run with hostile ambient files planted and over a tracked-files-only view of the checkout.

**Prevents.** On 2026-10-31 a unit run on the host overwrote the operator's live state database through an inherited variable; nine tests read a git-ignored configuration file and failed on one machine only.

**Evidence.** e8c10000f, 856719f40, c7ed2f011, f9f47ebd7, 2cb1e89c2, 4d0f9223a, and twelve unit-isolation changes moving real processes behind seams.

## The product's own shared state

**Rule.** Under together nodes, machine-wide steps wait until the product's own background jobs are at rest. Shared-store access goes through one helper that waits out a lock; a shared file is replaced by one atomic rename. A per-identity server-side allowance (one-time-code replay window, lockout count) belongs to the branch owning the identity, and a helper that cannot sign in fails naming the sign-in. The harness meters its own requests against the product's rate limit and fails by name before the limit does. Where a downstream serialises per entity, steps on that entity chain. Ports and mock bases are allocated per run from one registry, a held one refused by name.

**Prevents.** Unique names and scoped reads are not enough: the product's own timers, locks and limits fail a sibling.

**Evidence.** bd6c7c942 (twelve of seventeen database calls had no lock wait), dc8428f7e, ba254e973, 9122e9e2a, 4ee2611db. The browser suite spent the backend's per-address request limit from one address, exhausted a shared account's one-time-code replay window, and collided on mock ports keyed by worker number.

## Seed data

**Rule.** Seed data is checked against the current schema and the previous release's; every seed is re-runnable over a store already holding an earlier release's rows; a seed check that cannot look fails.

**Prevents.** Seeds that pass locally and die on a unique key or a renamed table on the release machine.

**Evidence.** Thirteen fixes in the browser suite before one command compared seed files with schema and code and dry-ran them on both shapes.

## The release machine and the upgrade

**Rule.** Where the upgrade is proven on a machine keeping the previous release's state, every step and seed is re-runnable on that state. The upgrade step carries what the previous release created (sessions, links already sent, work in flight), an unobservable carry proven by its refusal. Every environment-specific name and address is read from the target, and any other origin is refused.

**Prevents.** An upgrade proof over a fresh seed only; harness assumptions true locally and false on the release machine (a per-deployment cookie name, a link minted for another host, a secure cookie dropped over plain http).

**Evidence.** The browser suite's persistent pre-release machine and its fifteen fixes of this class.

## The log gate in practice

**Rule.** The gate is proven against each environment's log format. A step's declaration stays open for the declared relay lag of asynchronous sources, and a concurrent sibling's declared errors are judged before a step fails for them. An allow entry is as narrow as one route and one line, pinned by a test holding the exact real line beside a sibling line that must still fail. One deliberately faulted, plainly named step proves the gate sees.

**Prevents.** False reds that teach people to distrust the gate, and a gate with nothing to see.

**Evidence.** This repository's gate drove severity fixes in the product (fa9adf5eb, 71c90efcd). The browser suite needed eight fixes for format, relay lag (browser lines arriving 6 ms after a step's window) and siblings, and one deliberate browser log line as its positive control.

## Parallel-run hygiene

**Rule.** Every executable a test writes goes through one door no concurrent fork can inherit, and every harness descriptor is close-on-exec. Cleanup runs on every way a run can end, its guard set before the command creating the resource. Every kept cache and scratch area has a size limit with an enforcement point, and a full disk fails under its own name.

**Prevents.** "Text file busy", terminals hung open, listeners and locks alive after close; stacks leaked by a killed run; a full scratch disk printed as hundreds of test failures.

**Evidence.** fdd5469c5, 013a19699, 007a7a48b, 3cd0232c8, 538b0c80f (a build cache at 96 GB against a 15 GB limit), a4edcb008, d4db64e39. The browser suite had twenty-seven scripts that trapped exit only.

## The owner's hand

**Rule.** A UI step presses and types through one door behaving like a person and failing when a person could not reach the control: no forced click, script click or load-by-address as an action. A row is chosen by moving to it and reading it selected, never by counting key presses. Once the program owning a screen exited, the step asserts from state.

**Prevents.** A release passing with a screen a user could not operate; one blind key press opening the neighbouring row; a last frame the operating system already revoked.

**Evidence.** dd11aaa3f, c2ff266b4, 3cd0232c8. The browser suite replaced a seven-size reachability sweep of about three hours with the hand door.

## Fakes and mocks in practice

**Rule.** A fake reproduces the real dependency's event order as well as its shapes. An assertion of absence stands only beside proof the fake can produce the presence. The hermetic and live tiers reach a mock through an endpoint override accepting only a loopback address, which the production profile refuses at boot; one test asserts the refusal and one check that the run used the mock. A gate step proves it ran what it names by enumeration or count, and a permission refusal is tested where permissions bind, not as root.

**Prevents.** A fix keyed on a field the real dependency never sends passing the suite; a green that ran nothing.

**Evidence.** f3ce88db9, 21da41cfa, 5d5fb9a31, 2cb1e89c2, 255e1618e. The browser suite's loopback transcription mock and its boot guard.

## Scheduled jobs

**Rule.** A time-driven job is proven by arranging the time-dependent state (backdated rows) and invoking its handler, never by waiting for the schedule.

**Prevents.** A one-hour soak that cost a night of restarts.

**Evidence.** The browser suite proves eighteen background jobs this way with no wait.

## LLM reviewers

**Rule.** An LLM reading screenshots is an advisory reviewer, never a verdict. It needs a plain-words label of what each screen should show and a check that the picture is of the intended page.

**Prevents.** Variance read as a result (24 flags, then 13, on one picture set) and an error screen passed because its label did not name it.

**Evidence.** The browser suite's reader, about 120,000 tokens per slice.

## Evidence that cannot fail

**Rule.** Evidence reads are portable across the listed operating systems, a failed read is noted and skipped, and a CI job uploads the evidence on a red.

**Prevents.** The evidence path aborting the report before the cause prints.

**Evidence.** 71c90efcd (an OS-specific process read aborted a failed step), 7f89dff64, 183ea1497, 716498217.

## What the owner removed

On 2026-12-08 the owner removed:

- the escapes file: escapes are listed in the design document and named in a comment at their assertion; neither suite ever kept the file;
- every statement of when a tier runs on CI or on pull requests, a project ruling and not the design's;
- the mandatory per-branch time budget, now optional;
- the machine kept after a failure: the evidence is kept, the machine removed;
- the 20-to-60-line step file: the design's declared size ceiling is the only bound, and this repository's step files average 137 lines.

Kept by the same ruling: no known-gap list, and a red test is fixed, never quarantined or retried.
