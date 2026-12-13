---
# professor: SOURCE TEMPLATE — edit here for a framework change (routes through the `pcm` agent); project-scaffold customization belongs in its installed local source; engine mirrors are never hand-edited.
name: pfm:reload
description: 'USER-ONLY — never run this without the user''s permission. usage: pfm chat reload [--account N] [--model M] [--effort E] [--cache 1h|5m (or --1h, --5m, --cache on|off)] [--new [--hide]] [--force] [--then "prompt"] [--sock socket]; --hide (with --new) hides the conversation left behind from the picker; --force reboots over running sub-agents and background shells, stopping them'
---

# `/pfm:reload [--account N] [--model M] [--effort E] [--cache 1h|5m (or --1h, --5m, --cache on|off)] [--new [--hide]] [--force] [--then "<prompt>"]` — reboot this chat in place

Run this ONCE via the Bash tool — and make it your LAST action, the chat is about to exit:

```
~/.local/bin/pfm chat reload [--account N] [--model M] [--effort E] [--cache 1h|5m (or --1h, --5m, --cache on|off)] [--new [--hide]] [--force] [--then "<prompt>"]
```

**Never reload while a sub-agent is running.** The reboot stops every sub-agent, workflow and
background shell in flight, with no recovery; scheduled tasks ride along. The reload refuses by
itself while such work runs. Wait until every sub-agent has returned; pass `--force` only when the
user has explicitly told you to kill them.

**Every setting has a flag. There are no positional arguments.** Whatever words the request
used, map them to a flag first:

| the request says | pass |
| --- | --- |
| "cache off", "5m cache", "short cache" | `--cache 5m` |
| "cache on", "1h cache", "long cache" | `--cache 1h` |
| "account 2", "switch seats", "other account" | `--account 2` |
| "then continue with X" | `--then "X"` |
| "reload as <model>", "reload on opus" | `--model <model>` |
| "high effort", "think harder", "low effort" | `--effort high` / `--effort low` |
| "fresh", "new conversation", "start over here" | `--new` |
| "fresh and hide the old one", "replace this chat" | `--new --hide` |
| "kill everything", "force", "even with agents running" | `--force` |
| nothing in particular | no flags at all |

On a seat whose tools include `forward_compaction`, a model change asked in chat ("change the
model", "jump into opus", "switch to sonnet") is no reload: it is a `forward_compaction` call with
`model`, which switches without a reboot; `--model` is for a reload the user asked for itself.

`pfm chat reload cache off` is not a call — `cache` is not an argument, and the command will
refuse it. If a rejection ever comes back, read the flag it names rather than reshuffling the
words.

**Do not pass `--sock`.** With no `--sock`, the command finds the CALLING chat's own pane by
itself — Claude panes from tmux, Codex from the fleet-bound thread identity. `--sock` exists only
to reboot a DIFFERENT chat from outside it, which is not what this command is for.

**Typed by the human, `/pfm:reload …` never reaches the model** — the `pfm internal command-intercept`
UserPromptSubmit hook executes it and blocks the prompt (Claude seats only; Codex and OpenCode seats
still route through this body). This body is for the calls the user asked the model to make — a limit
rescue, a config change that needs a fresh session.

With no flags, the current engine account is preserved. The chat auto-exits and reboots in the
same window and pane; split siblings are untouched. With `--then`, the script waits for the reborn
chat's input box, then types and submits the prompt. On a native Herdr Claude chat the worker
stores the prompt in `reload-herdr-<seat>.then`, beside its log, before typing `/exit`; a prompt it
could not type is never lost — its error names that file, and the reborn chat's next prompt carries
it once, marked `PFM RELOAD FOLLOW-UP NOT TYPED`.

After running it, reply with ONE short line and END YOUR TURN immediately. The worker types `/exit`
only once your turn has ended (it holds up to two minutes for the pane to go idle, then refuses
without typing). When `/exit` opens Claude Code's background-work exit dialog, the worker confirms
it if it lists only scheduled tasks; if it lists sub-agents, background shells, workflows or other
work the reboot would stop, the worker dismisses it (Esc), leaves the chat running and discards a
`--then` prompt unsent — `--force` confirms it instead, stopping that work. If the chat still has
not exited after 20s, the worker takes back whatever it put on the screen — the dialog or the typed
`/exit` — and leaves the chat running. Either way its log says why: `reload-<socket>.log` for a
tmux chat, `reload-herdr-<seat>.log` for a native Herdr chat (beside its `reload-herdr-<seat>.pid`
schedule record; ending the chat removes the record and keeps the log).

## Cache-only reboot — `/pfm:reload --cache 1h|5m`

For Claude, `--cache` selects the reborn chat's starting prompt-cache TTL,
handed to the cache-live-control plugin as `CACHE_LIVE_CONTROL_MAIN_TTL=1h|5m`
in the launch's process environment; the plugin owns every TTL from then on,
main chat and sub-agents alike.
With no `--account`, `/pfm:reload --cache 5m` keeps the current account.
With no `--cache`, reload carries the chat's recorded cache choice. A chat
without a launch record uses its selected account's configured cache.

## Fresh conversation — `/pfm:reload --new [--hide]`

`--new` reboots into a NEW session id in the same pane, account, and cwd — the old conversation
is untouched and stays resumable from the picker. Add `--hide` and the conversation left behind is
hidden from the picker instead (a permanent kill recorded once the reboot completes — never before,
so a reload that fails leaves the live chat listed; `pfm chat unkill <id>` brings it back).
`--hide` needs `--new`: a reload that resumes the same conversation cannot hide it. Pairs with
`--then`: reboot fresh, hide the chat being replaced, hand the reborn chat its first prompt.

## Model and effort — `/pfm:reload --model M --effort E`

Both pin what the REBORN pane is born with; neither changes the conversation. `--model` takes the
engine's own model name. `--effort` takes one of `low`, `medium`, `high`, `xhigh`, `max` on Claude,
or `minimal`, `low`, `medium`, `high`, `xhigh`, `max`, `ultra` on Codex — an unknown value is
refused by name with the accepted set, never silently dropped. Omit either and the seat keeps what
it is running now. The same two flags spell the same thing on `pfm chat new`, so a seat's tier is
requested identically whether it is being born or rebooted.

## Reloading onto another account (limit rescue)

When the user sends you to another account because the current one's usage limit is nearly
exhausted and work remains:

1. **Land in-flight work first**: every sub-agent returned, every workflow and background task
   finished or checkpointed.
2. **Pick a different configured account for the current engine** from `pfm config show`.
3. **Reload with a baton prompt**:
   `~/.local/bin/pfm chat reload --account <other-n> --then "Continue: <what you were doing + the next concrete step>"`
4. One short line to the user (which account you moved to and why), end turn. The reborn you
   reads the `--then` prompt and continues on the fresh account's budget.
