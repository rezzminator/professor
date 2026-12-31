# sub-rr

`sub-rr` is the family's digger: it answers one numbered batch of sub-queries for a lead and writes its full report to the path its brief names, and returns that path, a quote-anchored finding per sub-query, each read through its sub-area's lens, a `NOT READ` list of what it could not read, plus every rabbit hole its sources raised. It is spawned only by `rr`, `rr-pro` and `rr-pro-max`, never delegated to directly. This file holds every decision of the digger; the lead's side of the exchange (grouping, the stop rule, verification) is in `rr.md` in this directory.

## Contents

- [Identity](#identity)
- [The brief it receives](#the-brief-it-receives)
- [The fetch path](#the-fetch-path)
- [The return](#the-return)
- [Sources and marks](#sources-and-marks)
- [The report](#the-report)
- [Why it writes its own report](#why-it-writes-its-own-report)
- [What the runs measured](#what-the-runs-measured)
- [Surfaces that stay in sync](#surfaces-that-stay-in-sync)

## Identity

| Field | Value |
| --- | --- |
| Kind | original agent, harvester's `plugins/harvester/omp/agents/sub-rr.md` ([rr.md](rr.md#surfaces-that-stay-in-sync)) |
| Class | `RR-ONLY` |
| Model, effort | `haiku`, `medium` |
| Tools | omp: `web_search, read, write`, with `harvest` and `find_works` from harvester's extension. Claude Code: `WebSearch, WebFetch, Read, Write` and harvester's three |
| Shown to | the three leads alone: in omp harvester's extension takes its line out of every other agent's list, in Claude Code `visibility.visible-to` names them |
| Spawns | nothing: it holds no tool for it |
| Writes | one file, the `Report:` path in its brief, by one `Write` as its last call; it holds no `Edit` or `Bash` |

Description, verbatim: `RR-ONLY searches and fetches the web — rr, rr-pro or rr-pro-max → here. Pass numbered sub-queries, each under a Lens: line, then Goal: and Report:. Returns the report path, a quoted finding per sub-query, NOT READ, then every new rabbit hole. Never ask it for a judgment or a decision.`

## The brief it receives

The lead writes each brief from one group of its frontier (one unsettled sub-area, or several merged past the cap), one block per sub-area:

- its plan line, `{sub-area} — settled when {evidence}`;
- its lens line, `Lens: {field} — method: {how that field settles the question}; sources: {the raw material it starts from}`;
- its sub-queries, numbered on across the brief, self-contained, one subject each, named in full; each is answered through the `Lens:` line above it, a positional match a `haiku` digger makes without judgment;

then, once for the brief:

- the pages already read for its groups, each with what it lacked — the digger skips them;
- one `Goal:` line, the query in one line, identical in every brief of the run, which fills the footer's `{goal}` slot so rabbit holes serve the run and not the page in general;
- last, `Report: {run dir}/sub-rr/{nn}-{group-slug}.md`, absolute, or `Report: none — {reason}` when the run has no directory.

No brief casts the digger as anyone: the lens names methods and sources, never a voice.

A brief short of a part is handled in the prompt, never guessed:

- A sub-query with no `Lens:` line above it is searched as written, and its finding carries no bracket.
- A brief with no `Goal:` line puts each sub-query in its own footer's `{goal}` slot, and the report carries `Goal: none given`.
- A brief with no numbered sub-query gets no call, and the return is `NO SUB-QUERIES — {the brief's first line}`.

## The fetch path

1. Search and fetch. WebSearch each sub-query, at most 8 searches, the first aimed at a `sources:` item of its lens, then wider; `mcp__plugin_harvester_harvester__search_web` stands in for a WebSearch that errors. Fetch the 2-3 best sources, a `sources:` item before a page reporting on one; a source serving two sub-queries is fetched once, and a page the brief lists as already read is skipped. One aimed query, not one per listed item, keeps a lens with a long `sources:` list from multiplying the searches. `read` with `publications` for a paper, book chapter, PDF or document identifier, `search_literature` first when only a title is known; WebFetch otherwise.
2. Retry. Every fetch that failed is fetched once more, on the same source, with the other tool, in the digger's next message before any other call, however many failed. In omp the two tools are `harvest` and `read`. In Claude Code a failed WebFetch is retried with harvester `read`, its URL in `urls`; a failed harvester read with WebFetch on the same URL, or on the identifier's landing page (`https://arxiv.org/abs/{id}`, `https://doi.org/{doi}`).
   - A fetch failed on: an HTTP error or wall (403, 429, 5xx, forbidden, access denied, a captcha, challenge, sign-in or bot wall); an empty or encoded body, a WebFetch answer reporting a raw or compressed PDF among them; a timeout, `The tool call was interrupted` among them; a redirect notice (`REDIRECT DETECTED`); a harvester `error:` line, on any item of a read; a harvester `partial:` line with no page text after it.
   - A fetch did not fail on: a 404 or not-found answer, or a `partial:` line with page text after it, whose text is read and quotable.
   - A failed retry gets no further retry: the source goes in the report's `Sources` list with both errors and in the return's `NOT READ`, and is never cited.
3. Every WebFetch prompt asks the key question first, asks for the exact sentence behind every figure and date, then appends the rabbit-hole footer with the `Goal:` line in its slot. A harvester-read document carries no footer; the digger lists the rabbit holes it raises itself.
4. Report: one `Write` of the full report to the brief's `Report:` path, the last tool call (§ The report).
5. Return: the report path, the findings, `NOT READ`, the `Rabbit holes` list; the `NOT SAVED` line opens it when the Write is refused or fails (§ The return).

The harvester tools cover what WebFetch cannot: a PDF WebFetch returns as an encoded stream, a page too large for it, a leaderboard it cannot render. The retry makes each tool the other's second road, so a source fails only when both did, and the finding goes `unquoted`, empty or into `NOT READ`.

## The return

- The first line is the report's absolute path; then one finding per sub-query, under its number, in 2-4 sentences. With no `Report:` path to write, the message opens with finding 1. A refused or failed Write makes the first line `NOT SAVED — {the Write error}`, the full report following inline in place of the short findings. A compaction or summary never cancels the Write: a digger whose large harvester reads trigger auto-compaction can take the summary for a text-only instruction and return that its Write is still pending, so the prompt rules such a return never valid; the Write lands or the return opens `NOT SAVED`.
- A finding that cites sources opens with a bracket naming each one's class: the `sources:` item of its lens it is, else `other: {what it is}`, as in `2. [court filings, other: news article] …`. The class is a match against the lens line, not a judgment, so the `haiku` digger can make it, and the lead sees at a glance whether a finding rests on raw material or on a page about it. A finding carrying no source (`DIG FAILED`, `NOTHING FOUND`) has no bracket.
- A finding states what the lens's `method:`, done on those sources, shows. When no cited source is a `sources:` item, its last sentence names the one that would settle it, and that search goes under `Rabbit holes`.
- Every figure and date, and the claim the finding turns on, sits inside a verbatim quote: a sentence the fetch result presents as the page's own words, never the fetch model's own prose. A fact it could not quote is marked `unquoted`.
- Sources that disagree are both given, each with its quote, marked `DISPUTED`.
- `NOT READ` follows the findings and precedes the `Rabbit holes` list, one line per item: every source neither tool returned page text for, with both errors, and every sub-query left `NOTHING FOUND` or `DIG FAILED`, each with its next step (another URL or query); `NOT READ: none` when nothing is left.
- One `Rabbit holes` list follows, every rabbit hole the sources surfaced, each a concrete next web-search query and one line on why it matters. The lead decides which to follow; the digger drops none.

## Sources and marks

- A finding links only pages the digger fetched for it. A WebSearch result's title or snippet is a lead to fetch, never a source, and never one side of a `DISPUTED`. The prompt carries one contrastive example at the return step: ✗ an arXiv link seen in search results, cited without a fetch — ✓ fetch it first, or list it under `Rabbit holes`.
- Only a web URL or a document identifier is a source, never a local path; the report's path line is no citation.
- A sub-query whose search errors or whose every fetch fails opens with `DIG FAILED — {the error}`; one whose searches ran and answered nothing opens with `NOTHING FOUND — {the queries tried}`. Both also stand in `NOT READ` with a next step.
- A brief with no numbered sub-query gets no call; the return is `NO SUB-QUERIES — {the brief's first line}`.
- `NOT READ` is the digger's own list (§ The return): a source is on it only after the retry of step 2 failed too.

## The report

The return carries what the lead steers from; the report carries everything the digger knows, for the lead, which Reads it as the digger lands, and for the caller who investigates past the synthesis. It holds:

- the `Goal:` line and the numbered sub-queries;
- under each sub-query's number, everything found: each fact, figure, date, table, command or code excerpt with its verbatim quote and URL, as long as the material needs, not bound to 2-4 sentences, both sides with their quotes where sources disagree;
- a `Sources` list: every page fetched and every search run, each with its URL or query, what it gave and what it lacked, and every failed fetch with its error, a source whose retry failed too with both errors;
- the `Rabbit holes` list, each with where it surfaced.

The quote and source rules of the return bind the report too: a figure sits in a verbatim quote or is marked `unquoted`, and only a fetched web URL or document identifier is cited.

## Why it writes its own report

Up to eight diggers run at once. Each writes one file no other agent holds, so nothing races; the Write is its last call, so the report holds the whole dig; the lead Reads each report as its digger lands (`rr.md` § The lead reads every report). No report path is taken twice: each run has a directory of its own, claimed by the lead, and the lead numbers the reports. The digger held no `Read` until the family moved into the harvester plugin, so Claude Code refused a Write over an existing file; omp's `read` is its second road to a page, and the file is one for all engines. `rr.md` in this directory, § Why each digger writes its own report, weighs the alternatives.

## What the runs measured

Digger returns across the family's runs, counted by script over the transcripts (links inside findings, before the `Rabbit holes` list, against the URLs the digger fetched):

- Citations of pages never fetched ran at 12-36% of findings' links while the rule sat in the closing paragraph; nearly every one was a URL taken from a WebSearch result. With the rule at the return step and its contrastive example, the next run's diggers fell to 5%.
- Harvester reads rose from 0-2 calls a run, when the `tools:` line named harvester tools that no longer existed, to 10-22 calls a run once it named the live ones.
- A preamble line ("Findings ready.", "Enough coverage gathered.") opens most returns. A contrastive example against it backfired: one digger opened with the example's ✗ sentence word for word. The prompt keeps the plain rule and no example; a preamble costs the lead a few tokens it reads past.
- A failed fetch went unretried most of the time while the fetch path held one sentence for it ("`read` with `urls` when a WebFetch fails or returns an encoded or empty body"): a failed WebFetch was retried with a harvester read about 27% of the time, an estimated 604 of 2,275 failed WebFetch calls in 721 digger runs, counted over the family's recorded runs on two hosts. The miss follows the prompt, not the model: diggers on Sonnet left 74% of their failed fetches unretried, diggers on Haiku 5.5 61%. The prompt keeps the retry as its own numbered step.
- Replaying 11 recorded briefs through the digger, each fetch result labelled failed or not by a labeller blind to the prompt version: the one-sentence rule retried 14 of 45 failed fetches (31%). Prompt versions carrying the Retry step as its own numbered step, with the failure list spelled out and "in your next message, before any other call", retried 101 of 140 (72%) over four replays; the text now in the prompt retried 39 of 64 (61%) over its two replays, and 30 of those 39 retries returned page text. The prompt keeps the step, the failure list and the placement.
- A further step sending a harvester result that came back cut off or refused once more through `read`'s `ask` did not hold: two replays retried 43 of 74 (58%), and one replay's reports held 172 figures against 215 under the one-sentence rule. The prompt carries no such step.

## Surfaces that stay in sync

| Surface | File |
| --- | --- |
| The agent | harvester's `plugins/harvester/omp/agents/sub-rr.md` |
| The briefs it receives | `rr.md`, `rr-pro.md` and `rr-pro-max.md` in the same folder, step 2 (the lens line and the run directory) and step 4 (the `Report:` line) |
| The family doc | `docs/design/RR/rr.md` |
