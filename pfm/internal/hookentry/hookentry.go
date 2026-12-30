// Package hookentry holds the body of every pfm internal <entry>: the harness hooks (store-guard, pcm-guard, epic-inject, command-intercept, exit-intercept, resume-unkill, prompt block) and the entries the installer wires as units and shim calls (launch, then, claude-version, clear-kill, agent-open, codex-launch, codex-typed, launcher-repair, update-check). Argv and stdin in, exit code out — the harness's own contract.
//
// hook_payload.go reads and decodes a hook payload, failing open, and writes a PreToolUse deny.
// secret_intercept.go stores a typed /secret value in a private file the model never sees and tells the model its path on the next prompt.
// epic_inject_manifest.go finds the epic manifest a chat's window names and records it injected once per session.
// engine_guard_codex.go tells a Codex main chat from a sub-agent by its rollout, for the worktree script.
// engine_guard_script.go finds the script file a command runs and whether the engine could have changed it.
// pcm_guard_bound.go bounds one call's reading: each program judged once per state, the whole at one cost.
// pcm_guard_py.go reads one python program and follows its names to the paths they are bound to.
// git_guard_worktree.go judges a main chat's run of the worktree script, a project's own or the machine-global one.
// git_guard_settings.go judges whether git holds, unchanged, that script and what a project's settings have it run.
// git_guard_clone.go judges a `git clone`, every caller's into a folder outside every git repository;
// git_guard_clone_path.go finds that folder and the repository holding it.
// herdr_background.go counts the background work a Claude Stop hook lists and names it for the pane.
// herdr_activity_record.go keeps each Claude session's Herdr activity record and hands the
// native Claude panes an older build reported under herdr:claude back to Herdr (pfm install's cutover).
// herdr_shell_resume.go answers the shim's auto-open whether Herdr resumes the pane's agent itself.
// herdr_shell_omp.go gives the omp chat Herdr's restore line names its seat back, or runs omp as that line says.
// herdr_seat_bind.go writes a native seat's new binding, a new session keeping the space its seat's chat wore.
// herdr_hand_opened.go reports the state of an OpenCode its user typed into a Herdr pane, which no seat records.
// herdr_seat_nested.go judges a hook whose engine is not its native seat's: one nested in the seat's engine reports nothing.
// herdr_settle_process.go is the detached settle process: the mode a hook hands it and its
// bounded, backing-off retry of a Herdr state the host's load left undelivered.
// herdr_settle_seat.go carries a native seat's event a slow Herdr kept from its pane to a settle process
// that proves the seat again, and keeps a stall out of the reporter errors.
// herdr_seat_gone.go is the tmux door of the herdr-state verbs, telling a chat server that is gone from a failed call.
// herdr_state_clock.go gives a Herdr reporter its clock and the deadline context its hook runs under.
// herdr_reload_rule.go keeps Herdr's Claude override carrying pfm's plugin-reload rule on Claude's SessionStart.
// herdr_watch_scan.go reads a watch's transcript for Claude's interrupt entry, waiting for one not yet created.
// clear_close.go ends the chat, pane and terminal a /clear d or /clear e started a successor for.
// prompt_clear.go clears a typed command command-intercept blocked out of the input box Claude Code puts it back
// into: pfm internal command-intercept clear, started detached.
// herdr_tmux_seat.go binds and ends a tmux chat's seat on its engine's session start and end.
// herdr_tmux_exit.go closes the terminals a tmux chat is attached from when its end is a full close.
// hook_event.go runs every synchronous pfm hook of one Claude event in this one process, each under its own record.
// hook_event_answer.go folds the answers of one event's hooks into the one Claude Code reads.
// install_ping.go sends pfm install's install ping and the daily one, printing nothing.
// pcm_guard_inline.go reads the inline code an interpreter call carries (python -c, node -e,
// --eval) by the paths it names, for pcm-guard, the literal paths a program's write calls name, and a
// trusted script's code by those writes alone.
// launch_kind.go asks Claude Code's help whether a one-word prompt is a command newer than pfm's list of them.
// launch_typed.go starts the Claude chat launch.go decided a person typed, through crosschat (chatrouter.Verbs.Typed);
// launch_wait.go waits for the end of one typed with no terminal to show it in, and gives its exit code.
// codex_screen.go runs a Codex TUI pfm starts itself on a server of its own, through crosschat.
// codex_typed.go is the shell's cx: a Codex chat in the terminal it is typed in.
// seat_engine.go is what crosschat starts as the engine of a chat pfm launched, and, as its settings say, of one it starts itself, which it plans first: it keeps pfm's records of the
// start and becomes the engine, or the native seat's host in Herdr (seat_engine_place.go: its pane or tmux server; seat_engine_record.go: what it keeps; seat_engine_codex_server.go: a Codex chat's own app server, no seat; seat_engine_omp.go: the session omp's arguments name, and the restrictions a lost omp chat starts with again).
// seathost_close.go decides what an ended engine does to its seat: restart the reload it awaits, hand its pane to the user's shell, or close it.
// seat_engine_replaced.go retires, at a start, the seats of chats `reload --new` replaced.
// seathost_shell.go hands the pane of a chat ended by a plain /exit to the user's shell, retiring its seat.
// seathost_engine.go builds and runs a seat's foreground engine from its recipe and the current pane.
// seathost_omp.go keeps on an omp's seat the chat it ended in, which /new may have moved it to.
// seathost_exit.go logs an engine's non-zero exit with the pane's last lines, and judges a resumed start that died.
// seathost_image.go re-execs a seat-host from the installed pfm when an install replaced its binary,
// an ended engine's close resuming there.
// seathost_recipe.go is a seat's recorded recipe as each engine start runs it: config reread, MCP file rewritten.
// seathost_retry.go asks the pane, after a failed engine start, whether to retry or close.
package hookentry
