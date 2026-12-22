# RR — Profile of benchmarks built to measure context compaction in coding agents, and whether a Claude Code compaction plugin can run on them

Question: a complete, end-to-end profile of the benchmarks built specifically to measure context compaction (memory-condensing) in coding agents, for a reader new to benchmarks who builds a compaction plugin for Claude Code and wants to know whether and how to run his plugin on each. Targets: CompactionBench (Microsoft Research), Compact-Bench (arXiv 2610.31710), CompAct-Bench (arXiv 2611.25673); neighbours compactbench, MemGym CODEQA, VibeMemBench, SWE-ContextBench and any further ones through December 2026. Per benchmark: makers, URLs, what is measured, comparisons, runnability and pluggability, leaderboard, limits; then a comparison table and a ranking.

## Answer

Of the three named compaction benchmarks, only [Compact-Bench from USTC](https://github.com/cai-jianfeng/compact-bench) can be run by an outsider today: its code is Apache-2.0 and it is started with `python run.py --model YOUR_SUMMARIZER_MODEL`, and the single place a custom compaction method would go is the `compress(H_msgs, variant="claude")` function, which you edit by hand because it is not a plug-in interface ([e1_runner.py](https://raw.githubusercontent.com/cai-jianfeng/compact-bench/main/harness/e1_runner.py)). [CompactionBench](https://www.microsoft.com/en-us/research/wp-content/uploads/2026/10/CompactionBench_preprint.pdf) ships no code or data that I found and runs on the "OpenClaude" harness, and [CompAct-Bench](https://github.com/compaction-eval/CompAct-Bench) is a static project site with no code or dataset that I found. None of the three runs Claude Code itself as the coding agent; the non-coding [compactbench](https://github.com/compactbench/compactbench) is the only one with a documented custom-compactor class.

Conventions. "Quote" = sentence as returned by the reader tool; a quote marked (digger) came from a digger's report and was not in my verification sample. Dates are as of 2026-12-20.

---

## 1. Compact-Bench (USTC) — arXiv 2610.31710

Not to be confused with CompAct-Bench (section 3) or CompactionBench (section 2).

**1. Makers.** Authors: "Ruopei Sun, Jianfeng Cai, Kangwen Zhao, Wengang Zhou, Houqiang Li" ([arXiv abs](https://arxiv.org/abs/2610.31710)); University of Science and Technology of China (digger, reading the paper header; [arXiv HTML](https://arxiv.org/html/2610.31710v1) states the stamp "arXiv:2610.31710v1 [cs.SE] 22 Oct 2026"). Dates: "Submitted on 22 Oct 2026 (v1), last revised 28 Oct 2026 (this version, v2)" ([arXiv abs](https://arxiv.org/abs/2610.31710)). Contact email: none found in the paper text (digger did not search the arXiv listing separately). Venue: none stated (digger). arXiv paper licence CC BY-NC-ND 4.0 (digger).

**2. URLs.**
- Paper: https://arxiv.org/abs/2610.31710
- Code: https://github.com/cai-jianfeng/compact-bench — "The framework is under Apache-2.0 (`LICENSE`)." ([repo](https://github.com/cai-jianfeng/compact-bench))
- Dataset: https://huggingface.co/datasets/caijanfeng/compact-bench (Apache-2.0, 211 MB, Dataset Viewer disabled; digger).
- Project site: none found. Leaderboard: none found. Searched: README, dataset card and paper text were read; the word "leaderboard/submission" does not occur in the paper (digger); no web search run for either.
- The paper names a "compact-bench-reproducibility.zip" (scoring code, tool schemas, Appendix L; digger); its location was not found.

**3. What it measures.** Three tracks. (a) Task Preservation: the same cached repository state is continued two ways, PRE from the full history and POST from the summary only; "Phase A caches a history after at most 10 steps", continuation "an eight-step limit"; "FAIL_TO_PASS tests judge both outcomes"; stable damage = POST fails in at least two of three runs ([arXiv HTML](https://arxiv.org/html/2610.31710v1)). Inputs: localized SWE-bench repairs from 7 repositories (35 instances, 22 validated PRE-pass cases). (b) Recurring-Detail Retention: "A pair matches if its literal value occurs as a case-sensitive substring in" the summary (details = paths, SHAs, PR ids, error types, URLs, key-values, IPs); 146 sessions. (c) Production-Chain Retention: summaries from live systems at real compaction boundaries, 106 sessions. Compaction is therefore not triggered by a context limit: the history is cut at an artificial boundary after Phase A. Score = fraction of PRE-passes that fail after compaction (damage), and fraction of future literal details that appear in the summary (retention). No single worked example was traced (example pytest-10081 named in the abstract summary is not confirmed in any fetched text; digger found only the README's "two known excluded tasks" `pytest-dev__pytest-10051`/`-7236`).

**4. Compared.** 14 summarizer backbones, 5 production prompts (Claude Code, Codex, Gemini CLI, opencode, Kimi Code), plus a non-LLM `anchor_index` extractor. Headline: "Across 14 summarizer backbones, stable damage ranges from 5-64% of 22 full-history successes"; Table 2 (digger): Claude Opus 4.8 5% (1/22) up to DeepSeek-Flash 64% (14/22); "Repeated runs confirm 120 of the 126 first-round damaged instance–backbone pairs"; Kimi-K3 summarizer with Kimi Code prompt 19/22, Claude Code prompt 18/22 (digger). "LLM summaries retain at most 16.0% of recurring details, compared with 79.1% for mechanical extraction" ([arXiv abs](https://arxiv.org/abs/2610.31710)). Production chains: "mean retention is 15.7% at the first boundary (n=106)" (digger, [paper](https://arxiv.org/pdf/2610.31710)); later boundaries n=27, 6, 1. Spread: Wilson 95% intervals for damage rates; single run for prompt comparison; no spread for retention tracks.

**5. Runnable by an outsider?** Yes, with caveats.
- Install/run: `python run.py --model YOUR_SUMMARIZER_MODEL` (or Docker `docker compose run --build --rm bench --model ...`); `python run.py --track production` needs no API; Linux, Python 3.9+, git and patch; "A full task run needs several GB of disk space and model API access." Keys: `CB_API_KEY`; `CB_AGENT_MODEL` is the "Fixed continuation agent; default `kimi-k3`"; "Data comes from `caijanfeng/compact-bench` by default." ([repo](https://github.com/cai-jianfeng/compact-bench)). Cost and GPU: not stated.
- Not everything is public: the package "excludes private session payloads ... and cached Task Preservation histories and working-tree snapshots" (digger); `CB_REGENERATE_STATE=1` regenerates Phase A, which the authors say changes results (digger).
- Swap point: `def compress(H_msgs, variant="claude"):` builds `user = C.build_transcript(H_msgs) + "\n\n" + C.PROMPTS[variant]` and returns `C.summarize(C.AGENT_MODEL, user, C.key_for_model(C.AGENT_MODEL), max_tokens=6144)`; POST receives `{"role": "user", "content": "The conversation so far has been compacted. What follows is the summary:\n\n" + S}` ([e1_runner.py](https://raw.githubusercontent.com/cai-jianfeng/compact-bench/main/harness/e1_runner.py)). `PROMPTS` keys "claude", "codex", "opencode", "gemini", "kimi" (digger). So a custom hand-off prompt or a pre-generated summary can enter only by editing the harness, not by config; the README documents `--prompt` selecting one of the five built-in prompts (digger). A structured hand-off written by the agent inside Claude Code (objective, rules, decisions, done, remaining, findings) would have to be produced offline from the transcript and fed in as S: this is my reading, not a supported path.
- Claude Code is not the continuation agent: the loop is a Messages-API tool loop with `read_file` and `run_command` (digger; paper Appendix G).
- Unresolved conflict: the paper says the summarizer varies while the continuation agent is fixed at Kimi-K3, yet `compress()` calls `C.summarize(C.AGENT_MODEL, ...)`; where `AGENT_MODEL` is set (`--model` or `CB_AGENT_MODEL`) was not seen (digger). Decides whether summarizer and agent can differ.

**6. Leaderboard.** None found; no submission rules.

**7. Limits.** "Results are conditional on the tested repository repairs, continuation agent, and budget." "Private session payloads and cached repair states are unavailable." Detail-retention "captures literal recurrence" (all from my [arXiv HTML](https://arxiv.org/html/2610.31710v1) fetch). Others (digger): Claude Code's prompt yields ~10,000-character summaries versus 1,600–5,200 for others (length confound); output caps differ by arm (6,144 vs 16,384 tokens); no seed parameter. External criticism: none searched, none found.

---

## 2. CompactionBench (Microsoft Research / UIUC) — preprints.org 202611.0780

**1. Makers.** Banruo Liu, Haoran Qiu, Íñigo Goiri, Jingran Zhou, Rodrigo Fonseca, Ricardo Bianchini, Fan Lai, Esha Choukse ([MS Research page](https://www.microsoft.com/en-us/research/publication/benchmarking-long-horizon-agent-context-compaction-with-compactionbench/)); affiliations from the preprints.org copy (digger): UIUC (Liu, Lai), Microsoft Azure Research (Qiu, Goiri, Fonseca, Choukse), Microsoft AI (Zhou), Microsoft Azure (Bianchini). Contact: none found. Dates DISPUTED: MS page lists "November 2026" / "published: 2026-11-01" (digger); preprints.org copy "Posted Date: 9 November 2026" (digger); PDF path reads /2026/10/. Venue: Preprints.org, "Not peer-reviewed version", DOI https://doi.org/10.20944/preprints202611.0780.v1; no later version seen.

**2. URLs.** Paper: [PDF](https://www.microsoft.com/en-us/research/wp-content/uploads/2026/10/CompactionBench_preprint.pdf), [preprints.org](https://www.preprints.org/manuscript/202611.0780) (bot wall for both tools; a download copy was read). Project site, code, dataset, leaderboard: none found. Searched (digger): "CompactionBench github", "CompactionBench huggingface dataset", "APEC asynchronous progressive compaction code", the paper title plus "code repository"; the MS page links only paper, DOI and BibTeX ([page](https://www.microsoft.com/en-us/research/publication/benchmarking-long-horizon-agent-context-compaction-with-compactionbench/)). Look-alikes (not this benchmark): compactbench/compactbench, NightFrost42/agent-compaction-bench, aisa-group/compaction (digger). Source data: SWE-EVO (https://github.com/SWE-EVO/SWE-EVO, MIT, public dataset; digger; arXiv 2512.18470 not fetched).

**3. What it measures.** "The main evaluation in Table 3 uses eight release transitions across four repositories, containing 315 changelog items (Table 6)." A release transition is one task; its changelog items are successive requests in one resumed agent session ("We decompose a repository's release history into changelog features and concatenate them semantically", digger quote of the PDF). Compaction fires inside the session: "compaction triggered at (400K − 128K) × ρ, where ρ is the trigger ratio" (verified, [PDF](https://www.microsoft.com/en-us/research/wp-content/uploads/2026/10/CompactionBench_preprint.pdf)). Scored: "(M1) task accuracy, (M2) total token cost, and (M3) task completion time", averaged "across five repeated trials"; accuracy = final cumulative patch against repository tests, weighted by test count (digger). No single transition was walked through end to end (the digger could not find one).

**4. Compared.** Methods: Sync-H, Sync-L, Prune-H, Prune-L, Async-L, PEC, APEC (digger). Main model GPT-5.6 Sol, sensitivity GPT-5.4 (digger). Table 3 (digger extraction, accuracy % / total cost $ / minutes): Sync-H 69.29 / 21.93 / 29.25; Sync-L 73.04 / 18.54 / 30.77; Async-L 70.70 / 18.30 / 28.99; Prune-H 72.40 / 20.80 / 25.55; Prune-L 71.52 / 20.22 / 33.24; PEC 76.74 / 14.75 / 29.89; APEC 77.95 / 16.37 / 27.82. "It achieves the highest accuracy at 77.95%, improving over Sync-H, Sync-L, and Async-L by 8.66, 4.91, and 7.25 points, respectively." The cost figure appears twice: "total cost by 25.3% relative to Sync-H" in the body and "up to 25.4%" in the abstract (both verified; 25.3 vs 25.4 left unreconciled in the paper). No variance or confidence interval is reported; APEC–PEC gap is 1.21 points (digger).

**5. Runnable?** No: no code, data or licence for the benchmark found. Harness: "We use OpenClaude (Gitlawb, 2026) as the coding-agent harness and implement compaction on top of its agent loop", run through a custom adapter into a "Pier" execution framework that the paper does not reference (digger). Pluggability: "APEC is harness-agnostic and treats summarization as a black box." (verified) but no interface is published; the paper only gives pseudocode names (`SUMMARIZE(msg, S_cap)` etc., digger). A Claude Code hand-off plugin could in principle sit in that slot; this is unverified and unreproducible without the adapter.

**6. Leaderboard.** None found.

**7. Limits.** "we do not claim that COMPACTIONBENCH matches every production token, tool, or session-length distribution"; cost model is "an analytical estimate" (digger). Digger observations: 8 transitions, 1 main model, 1 harness, no variance; Table 5 best config (85.81%) differs from default (78.93%); "frontier models" in the abstract rests on two OpenAI models. Production telemetry (7.8% of sessions compact, 44.2% of tokens; [MS page](https://www.microsoft.com/en-us/research/publication/benchmarking-long-horizon-agent-context-compaction-with-compactionbench/)) is not public.

---

## 3. CompAct-Bench (Fudan / Tencent Hunyuan / Tsinghua) — arXiv 2611.25673

**1. Makers.** Jiayi Chen, Lizhe Chen, Yujia Chen, Shihan Dou, Ming Zhang, Chendi Ge, Shiguang Ni, Tao Gui, Qi Zhang, Xuanjing Huang, Maxm Pan; Fudan University, Hunyuan Team Tencent, SIGS Tsinghua; corresponding Tao Gui and Maxm Pan ([project site](https://compaction-eval.github.io/CompAct-Bench/)). Contact (digger, from PDF): jiayichen25@m.fudan.edu.cn, maxmpan@tencent.com. First published: "[Submitted on 19 Nov 2026]", only v1 listed ([arXiv abs](https://arxiv.org/abs/2611.25673)). Venue DISPUTED: site says "Submitted to ICLR 2027"; the GitHub README says "The page summarizes the ICLR 2026 paper included at `assets/compact-bench-paper.pdf`" ([repo](https://github.com/compaction-eval/CompAct-Bench)). Neither is an acceptance.

**2. URLs.** Paper https://arxiv.org/abs/2611.25673; site https://compaction-eval.github.io/CompAct-Bench/ (its "leaderboard" is a rendering of the paper's Table 2); repo https://github.com/compaction-eval/CompAct-Bench (static site: index.html, script.js, styles.css, README.md, assets, js; "No description, website, or topics provided"; no licence shown; Releases empty — verified as quoted, absence inferred from listing). Code, dataset, submission rules: none found. Searched (digger): "CompAct-Bench github compaction-eval", "CompAct-Bench huggingface dataset compaction", "CompAct-Bench ZhiqiEliWang github", "CompAct-Bench leaderboard submit model results submission"; repos Kinfe123/compaction-eval and ZhiqiEliWang/compaction-integrity surfaced but were not fetched.

**3. What it measures.** 200 tasks: "79 Search, 96 Coding, and 25 Workspace tasks" (digger, PDF App. C.1); each a trajectory of at least eight rounds solved in all three screening runs. A reference trajectory is cut at 25/50/75% ("Successful trajectories are cut at 25 / 50 / 75%, an evaluated LM compacts the history Hb into Mb", [site](https://compaction-eval.github.io/CompAct-Bench/)); the compactor must reduce it to 10% of its length (character-controlled by an iterative calibration loop; digger). A fixed executor resumes with "at most T − b actions" and is scored "strict Avg@3" with each domain's native evaluator. Coding example (digger, App. H.4): SWE-bench `sympy__sympy-19040`, T=30, boundary after action 22, 8 continuation actions, 2.2k–2.4k character compactions, Avg@3 about 33.3%; coding executor swe_agent with Claude Opus 4.8, boundary state rebuilt by replaying the first b tool calls in a fresh sandbox.

**4. Compared.** Twelve compactor LMs. Overall (Search / Coding / Workspace / Overall, digger from Table 2): Claude Opus 5 62.0 / 81.2 / 40.0 / 68.5; Gemini 3.8 Flash 57.0 / 75.0 / 56.0 / 65.5; Kimi K3 50.6 / 79.2 / 32.0 / 62.0; GPT-5.6-Sol 51.9 / 76.0 / 20.0 / 59.5; ... Doubao Seed 2.1 Pro 31.6 / 67.7 / 8.0 / 46.0. "average post-compaction accuracy falls to 56.7%, and the best model reaches only 68.5%" ([site](https://compaction-eval.github.io/CompAct-Bench/)). Coding spans 66.7–81.2%, 95% bootstrap CIs about ±8–10 points (digger, Table 12); coding rises with later cuts (64.0% to 86.1%). One compaction per instance, three continuations each.

**5. Runnable?** No: no code, data, harness, licence or cost figure; Workspace uses "an internal CompanyBench suite" ([site](https://compaction-eval.github.io/CompAct-Bench/), also paper). Interface in prose only: "M_b = C_φ(H_b; r)"; the compactor prompt is a plain user message ("Please summarize the above history concisely. Target length: approximately {target_ratio}% of original length...", digger, Table 5). A non-LM or agent-written hand-off method is not discussed; the 10% length control assumes it can be re-prompted to shorten (digger). Claude Code appears only in related work, not as executor (digger). Using it would mean re-implementing the swe_agent harness and the replay.

**6. Leaderboard.** None accepting submissions; no rules (site and repo, digger and my fetch).

**7. Limits.** Workspace internal and CI wide (Opus 5 Workspace 40.0 [20.0, 60.0]); "This construction conditions the benchmark on tasks the executor can solve without compaction."; single compaction per instance; one retention ratio (10%); executor Claude Opus 4.8 while top compactor is Claude Opus 5 (digger's observation, unverified as bias). The site's quiz is "Entirely unscientific" (my site fetch).

---

## 4. Neighbours (brief; all from diggers' PDF/README reads unless marked)

**compactbench** — https://github.com/compactbench/compactbench, site compactbench.com. Not coding: "gives your compactor a long, adversarial conversation, compacts it again and again ... and after every compaction asks a fixed reader model structured questions about what survived"; "No LLM judge." (verified). Apache-2.0, `pip install 'compactbench[providers]'` (verified), `compactbench run --method built-in:hybrid-ledger --suite starter --provider anthropic --model ...` (digger). Custom compactor: "class MyCompactor(Compactor): ... async def compact(self, request: CompactionRequest) -> CompactionArtifact:" (verified), run with `--method path/to/my_compactor.py:MyCompactor`. Leaderboard: "ranked scores come from a hidden Elite set generated fresh for each run" (verified); submit at compactbench.com/submit; rules (digger, methodology page): complete every case, token budget 1,024 tokens in Season 1, reader on its own endpoint. Ships a Claude Code plugin installed with "/plugin install compactbench --marketplace compactbench/compactbench" with skills `forget-less`, `measure-compaction` (checked: the page gives that command; the skills are teaching/measuring aids, not a hook into native compaction; digger). Makers not named in the README. Leaderboard scores and the reader model were not read.

**MemGym / MEMGYM-CODEQA** — arXiv 2605.20833; Wujiang Xu et al. (Rutgers, Capital One, Princeton, Microsoft Research), preprint. Five-track memory benchmark (τ²-bench, SWE-Gym, WebArena-Infinity, DR, CODEQA); "score difference between paired baseline-vs-memory runs ... is what we call memory gain"; SWE-Gym gain 0.0 (Sonnet 4.5) and −1.0 (Haiku 4.5); MIT for wrappers and data per paper; repo github.com/WujiangXu/MemGym found by search, NOT READ. Memory-method comparison (rolling Summary, A-Mem, MemoryBank, LightMem, SimpleMem), not a compaction hook; Claude Code run unverified.

**VibeMemBench** — arXiv 2609.23570; Alibaba / SIAT (Fan, Shi, Li, ... Ye). 111 SWE-rebench repair targets, "Resolved" = test predicate passes; "Eleven of the twelve solver and system pairings stay at or below the matched memory-off baseline." Code at github.com/AlibabaResearch/DAMO-ConvAI/tree/main/VibeMemBench (not fetched, no licence stated). Memory is pre-run retrieval, not compaction.

**SWE-ContextBench** — arXiv 2602.08316; Oxford/Edinburgh/MemoraX et al. 1,476 tasks, test-based; Claude Sonnet 4.5 (Claude Code) baseline 19.68%, oracle summary 23.40%; Lite Oracle Summary 26.26% to 34.34%. Oracle summaries are gold, so upper bounds; no code URL or licence found; no leaderboard.

**Further found** (digger, not profiled in depth): "Benchmarks Are Surprisingly Compaction-Friendly" arXiv 2610.31778 (OpenCode scaffold, PaperBench/ProgramBench; "the first compaction summary already drops about one third of the task's anticheating rules"; code shorthand "aisa-group/compaction", licence not stated); AutoCompact arXiv 2610.02163 (a trained compaction policy, 39.6% vs base 30.4% on SWE-bench Verified; no code); TRACE arXiv 2608.06503 (AppWorld, prompt optimisation; code github.com/nokia-applied-research/Trace, not fetched); Beyond Token Savings arXiv 2609.32961 (65 policies on SWE-bench Verified and Terminal-Bench); MemDev-Bench arXiv 2610.27524 (uses Claude Code with DeepSeek-V4-Flash, compaction disabled); DreamBench-SWE arXiv 2608.20664; Recoverable Context Compression arXiv 2612.12493 (latest found, Dec 2026, no code release found). Search found no December-2026 compaction benchmark beyond these.

---

## Comparison table

| | Compact-Bench (USTC) | CompactionBench (MSR) | CompAct-Bench (Fudan) | compactbench | MemGym CODEQA / VibeMemBench / SWE-ContextBench |
|---|---|---|---|---|---|
| Maker | USTC, 5 authors, arXiv 22 Oct 2026 | MSR + UIUC, 8 authors, preprint Nov 2026 | Fudan/Tencent/Tsinghua, arXiv 19 Nov 2026 | compactbench org (makers not named in README) | Rutgers+; Alibaba/SIAT; Oxford+ |
| URLs | arXiv, GitHub, HF; no site/leaderboard | PDF and preprints.org only | arXiv, site, static GitHub; no code/data | GitHub, compactbench.com | arXiv; repos for MemGym and VibeMemBench not read; none for SWE-ContextBench |
| Tasks | 35 SWE-bench repairs; 146 sessions; 106 chains | 8 release transitions, 315 items | 200 (96 SWE-bench) | 48 mixed cases per ranked run (not coding) | 111 targets (Vibe); 1,476 (SWE-Context) |
| Scored | damage rate PRE vs POST; literal detail retention | accuracy, cost, time | Avg@3 after 10% compaction | probe answers after repeated compaction | resolve rate with memory vs without |
| Runnable today | Yes (partly; snapshots excluded) | No | No | Yes | Unverified / partly |
| Custom method pluggable | Edit `compress()`; not a plug-in | No interface; harness unreleased | No (prose only) | Yes, `Compactor` class | Memory modules, not compaction |
| Claude Code usable | No (own tool loop) | No (OpenClaude harness) | No (swe_agent) | Plugin of skills, compactor via Python wrapper | SWE-ContextBench runs Claude Code in authors' setup (digger) |

## Ranking for a Claude Code compaction plugin

1. Compact-Bench (USTC): the only coding-focused one with public Apache-2.0 code and data, and its swap point is one short function; you must edit it and generate your hand-off text outside its tool loop, and the frozen histories are partly not public.
2. compactbench: easiest custom-compactor interface and a public ranked leaderboard, but it tests question answering, not coding.
3. CompAct-Bench: well specified and the most coding-relevant protocol, but nothing runnable; you would re-implement it.
4. CompactionBench: strongest on cost and time realism but no artefacts at all.
Neighbours measure memory retrieval or whole-method comparisons, not compaction plugins.

## Coverage

- Compact-Bench USTC (reproducibility engineering): partial — code, licence, swap function verified; summarizer-vs-agent model conflict, reproducibility zip and a worked example open; sub-rr/01-compact-bench-ustc.md
- CompactionBench Microsoft (systems-evaluation methodology): partial — full paper read and artefact search recorded; no worked example, harness adapter unseen; sub-rr/02-compactionbench-microsoft.md
- CompAct-Bench Fudan (benchmark-governance audit): settled — paper, site, repo read; no code/dataset/leaderboard rules found; two look-alike repos unfetched; sub-rr/03-compact-bench-fudan.md
- Neighbours (literature survey): partial — compactbench, MemGym, VibeMemBench, SWE-ContextBench read as papers/README; MemGym and VibeMemBench repos not read; sub-rr/04-neighbour-benchmarks.md

Digging ended: stopped after round 1 at the brief's read budget (about 45 reads/searches, exceeded by the four diggers); no round-2 diggers were sent although three sub-areas are partial. This is none of the three standard conditions and is stated as it is.

## Verification

34 statements checked on 7 pages (Compact-Bench repo, its e1_runner.py, arXiv abs 2610.31710, CompAct-Bench repo, arXiv abs 2611.25673, compactbench repo, CompactionBench PDF; the PDF needed a second tool).
- NOT ON PAGE (arXiv abs 2611.25673): the "best model reaches only 68.5%" figure, the 200/96 task counts, and the wording "internal CompanyBench suite" are not in the abstract page; I cite them from the project site and the digger's PDF read instead, and the abstract says "an internal CompanyBench evaluation".
- NOT ON PAGE (CompAct-Bench repo): "no code or data release" is not stated; it is my inference from the file listing and an absent licence.
- NOT ON PAGE (compactbench): the bare command "/plugin install compactbench" is wrong; the page gives "/plugin install compactbench --marketplace compactbench/compactbench".
- UNCHECKED: the first WebFetch of the CompactionBench PDF returned only binary metadata; the facts were confirmed through the harvester read instead. Not sampled: Compact-Bench Table 2 numbers, CompAct-Bench Table 2/12 numbers, the MemGym, VibeMemBench, SWE-ContextBench and "further found" figures (marked digger).

## Open rabbit holes

- Where `AGENT_MODEL` is set in Compact-Bench's `cb_common.py`, and whether the summarizer can differ from the continuation agent — dug, unsettled.
- Compact-Bench reproducibility zip (Appendix L) and its location; a traced example task (e.g. pytest-10081); contact emails — undug.
- CompactionBench: per-task appendix example, the OpenClaude and "Pier" harnesses, and any later version or repo; the third-party stratavell APEC-style repo — undug.
- CompAct-Bench: github.com/Kinfe123/compaction-eval and github.com/ZhiqiEliWang/compaction-integrity (look-alike repos), the venue year dispute (ICLR 2026 vs 2027) — undug.
- compactbench: Season 1 leaderboard scores and reader model — undug.
- MemGym repo README (github.com/WujiangXu/MemGym), VibeMemBench repo licence, SWE-ContextBench code release, TRACE repo, aisa-group/compaction URL, DreamBench-SWE v2.0.5 runner, arXiv 2609.20804 harness-design study — undug.
- Whether and how Claude Code's own compaction hooks could feed any of these (not researched here) — undug.
