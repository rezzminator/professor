# RR — public coding-agent benchmarks where a context-compaction harness could raise scores

Question: Goal: map the public benchmarks of LLM coding agents on which a context-compaction harness plugin could raise a model's score, and return a ranked, cited list (6 numbered questions: inventory with task/run length/scoring; scaffold-free vs fixed; evidence compaction/context exhaustion changes score; compaction/long-memory-specific benchmarks; cost/tokens reporting; practical entry with Claude Code for top 5).

1. Short/medium repo-repair and code-gen benchmarks (SWE-bench Verified/Pro/Multimodal/Live, Multi-SWE, SWE-PolyBench, Aider Polyglot, LiveCodeBench, BigCodeBench, DevBench, CoreCodeBench) — settled when each has task type, run length/tokens where published, scoring and leaderboard scaffold rule read from its official page/paper.
Lens: ML benchmark auditor — method: read leaderboard submission rules and papers' trajectory statistics; sources: official leaderboard/GitHub submission docs, benchmark papers.

2. Long-horizon benchmarks (Terminal-Bench 1/2, SWE-Lancer, Commit0, SWE-EVO, MLE-bench, PaperBench, RE-Bench/METR time horizon, LoCoBench, NL2Repo-style, ProgramBench, PostTrainBench, newer 2026 ones) with scaffold rules and Claude Code entry — settled when each has task, run length, scoring, scaffold rule, and how to run with Claude Code (Harbor etc.) with cost where published.
Lens: evaluation engineer — method: follow harness docs and submission instructions; sources: Harbor/Terminal-Bench docs, GitHub READMEs, leaderboards, papers.

3. Evidence that context exhaustion/compaction/memory tooling changes scores — settled when numbers with quotes from vendor posts (Anthropic context editing/memory/compaction, OpenAI Codex compaction), Terminal-Bench / SWE-bench Pro analyses, and failure-mode papers are read.
Lens: empirical-systems researcher — method: failure-mode and ablation reading; sources: vendor engineering posts, arXiv papers, leaderboard writeups.

4. Compaction/long-memory-specific benchmarks and cost-or-token-reporting benchmarks, and how to run them — settled when CompactionBench, Compact-Bench, CompAct-Bench, others are read for task/metric/run instructions and each cost-reporting leaderboard is named with its metric.
Lens: benchmark methodologist — method: read benchmark papers and repos for protocol and metrics; sources: arXiv papers, GitHub/HF repos, leaderboards with cost columns.
