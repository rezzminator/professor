// Package statusline renders the lines pfm draws under an engine's composer:
// Render, Claude Code's and Codex's main status line; Agents, the facts of a
// Claude Code session's running sub-agents the professor plugin's agent row
// draws; Paced, the front that serves
// a chat's cached line and the detached worker that renders it; SourceEntry, the
// source daemon every render asks; CodexQuotaSource, its Codex rate-limit fetch.
//
//   - render.go: Render, the main line from its payload, and the 🔖 label's tmux window name.
//   - disk_alarm.go: line 1's red ⚠ disk alarm when the chat's volume is under diskspace.Floor.
//   - line_one.go: line 1, the badge, model, effort, places and names, and what a narrow terminal gives up.
//   - runtime.go: Runtime, a render's paths, engine, environment and seams.
//   - input_validation.go: out-of-range payload values degraded to unknown, one note each.
//   - herdr_name.go: a Claude /rename carried to the chat's native Herdr seat; the render's fleet database.
//   - paced.go: Paced, the per-chat front and its detached render worker.
//   - memory.go: Memory, what one worker's renders hand on: prices, ledger, folds and spends, each while its file stands.
//   - meter.go: Meter, the paced worker's hand-off of changed rate limits to the callmeter plugin.
//   - process.go: SpawnDetached and the Codex App Server rate-limit read.
//   - codex_source.go: the source daemon's Codex rate-limit fetch, and a render's ask of it.
//   - command_source.go: a configured command source, its fetch and its row.
//   - codex_weekly.go: the Codex weekly quota row.
//   - rate_limits_cache.go: the quota windows' cache and their reset stamps.
//   - full_width_row.go: quota readings drawn as labelled full-width bars.
//   - cache_window.go: the prompt cache's time left and hit share, 💾1h✓59m28s 94%.
//   - cache_unmeasured.go: the cache segment of an OpenAI model, the time since the last request where a lifetime would stand, 💾∅12m05s 87%.
//   - keepwarm.go: the keep-warm shield (cache-live-control plugin) beside the cache window.
//   - instrument.go: line 2, the chat's instrument row: the context block's width table, clock, spend, cache, and what a narrow terminal gives up.
//   - pulse.go: the context strip, the ▰▱ gauge of the share used (fillBar) and the pulse of the growth a step.
//   - spend_text.go: a spend's forms, words, slashes or dollars alone.
//   - context.go: the main line's spend and the context gauge's facts.
//   - context_capacity.go: context windows from the gateway's catalog, read once per render.
//   - ledger_spend.go: a session's price from the cost ledger.
//   - ledger_view.go: the cost ledger by agent, for Agents, kept while its files stand unchanged.
//   - scan_checkpoint.go: checkpoints that resume the whole-transcript folds.
//   - prune.go: a cache directory's old files removed, at most hourly.
//   - said.go: the warnings said once, not on every draw.
//   - model_segment.go: the model and effort block.
//   - model_switch.go: the handoff-compaction plugin's session state.json (model-switch.json before v2.14.0) read, and the model the main line shows when a switch took or is asked.
//   - model_label.go: a model's names from its id: modelLabel (the agent row's), modelFamily, modelVersion; its price row, looked up once per scan.
//   - session_effort.go: RecordSession and ReadSession, the effort the main line last showed.
//   - palette.go: the 256-colour palette the main line draws in, handed to the agent row through agents_look.go.
//   - agents.go: Agents, every running sub-agent's facts in one read, the door of `pfm statusline --agents`.
//   - agents_look.go: the main line's look and units an agent's facts carry.
//   - agents_running.go: the running sub-agents, read from the session's subagents directory.
//   - agent_ends.go: the agents a transcript's task notifications end, each at the time of its end.
//   - peripheral.go: the fleet segment.
//   - git_source.go: the git segment and the source daemon's fetch behind it.
//   - source_daemon.go: `pfm internal statusline-source`, the daemon of the source package, its list of sources, its config watch and the reader a render asks it through.
//   - subagents.go: what an agent's own transcript says; the machine's served price table.
//   - subagents_nest.go: the agents below an agent's task.
//   - subagents_spend.go: what an agent billed over its whole transcript.
package statusline
