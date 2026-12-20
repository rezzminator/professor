# RR — Profile of benchmarks built to measure context compaction in coding agents, and whether a Claude Code compaction plugin can run on them

Question: a complete, end-to-end profile of the benchmarks built specifically to measure context compaction (memory-condensing) in coding agents, for a reader new to benchmarks who builds a compaction plugin for Claude Code and wants to know whether and how to run his plugin on each (CompactionBench, Compact-Bench, CompAct-Bench, plus neighbours compactbench, MemGym CODEQA, VibeMemBench, SWE-ContextBench and any others through Dec 2026).

1. Compact-Bench (USTC, arXiv 2610.31710) — settled when authors/dates, paper full text incl. appendix G (harness, how C(H) is plugged in), GitHub repo README (licence, install/run commands, adapter interface) and HF dataset card are read and quoted.
Lens: reproducibility engineering — method: read repo README/entrypoints and dataset card, trace the summarizer/prompt injection point; sources: github.com/cai-jianfeng/compact-bench, huggingface.co/datasets/caijanfeng/compact-bench, arXiv HTML.
2. CompactionBench (Microsoft Research, preprints.org 202611.0780) — settled when full paper (task construction from SWE-EVO, triggers, metrics, baselines, results table, limits) is read and a code/dataset/leaderboard search with named queries is recorded.
Lens: systems-evaluation methodology — method: read experimental setup and appendix, then registry search for artifacts; sources: preprint PDF, preprints.org page, GitHub/HF/MSR search, SWE-EVO.
3. CompAct-Bench (Fudan/Tencent/Tsinghua, arXiv 2611.25673) — settled when full paper (appendix included) is read, the site's leaderboard/submission rules and any repo/dataset located or recorded as none found with searches.
Lens: benchmark-governance audit — method: check leaderboard rules, artifact availability, scoring protocol; sources: arXiv paper/HTML, compaction-eval.github.io, GitHub/HF search.
4. Neighbours — settled when compactbench/compactbench README, MemGym CODEQA 2605.20833, VibeMemBench 2609.23570, SWE-ContextBench 2602.08316 are each profiled briefly (makers, URLs, scored, runnable, pluggable) and a search for further compaction/agent-memory coding benchmarks through Dec 2026 (e.g. 2610.31778, 2610.02163, 2608.06503) is recorded.
Lens: literature survey — method: citation-chasing and registry search; sources: arXiv, GitHub, HF.
