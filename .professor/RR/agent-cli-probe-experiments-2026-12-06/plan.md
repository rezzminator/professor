# RR — controlled experiments/probes on interactive AI coding-agent CLIs

Question: best practice for running controlled experiments/probes on interactive AI coding-agent CLIs (Claude Code, OpenAI Codex CLI, OpenCode) — e.g. "does model X follow behaviour Y across N turns", A/B of a prompt wording, a plugin on vs off. (4 numbered questions: harness driving modes; isolation; experimental design; cleanup. Goal: input to a short how-to skill; tier 1; cite URLs; flag training-recall vs read.)

1. Driving modes — settled when Harbor/Terminal-Bench, Inspect, SWE-bench harness docs and CLI docs (claude -p / Agent SDK, codex exec, opencode run) state how each drives the CLI and what headless loses (hooks, compaction, TUI-only).
Lens: eval-harness engineering — method: read harness adapter source/docs; sources: harbor repo agents/installed claude_code.py, codex.py, opencode.py, Inspect docs, CLI reference docs.
2. Isolation and credentials — settled when docs name config-dir/HOME env vars (CLAUDE_CONFIG_DIR, CODEX_HOME, OpenCode XDG paths), env var auth, version pinning, telemetry/autoupdate off flags.
Lens: sysadmin/reproducible builds — method: sandboxing by env override; sources: official CLI docs (settings, env vars, config), Harbor/Inspect sandbox docs.
3. Experimental design — settled when published guidance covers repeats/variance, arms, artifact-based grading, judge pitfalls, cache/state contamination, cost metering.
Lens: experimental statistics — method: paired design, CIs, pre-registration; sources: Anthropic evals post (read), "Adding error bars to evals" paper, Inspect epochs docs, prompt caching docs.
4. Cleanup/hygiene — settled when sources state how to kill process trees/tmux sessions and where each CLI stores sessions for deletion/no-persist flags.
Lens: systems ops — method: process-group/tmux cleanup; sources: tmux man page, CLI docs on session persistence (--no-session-persistence, codex --ephemeral), Harbor teardown.
