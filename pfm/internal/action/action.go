// Package action synthesizes shell actions selected from fleet rows: the launch
// line of every engine and door, and the steps that open one.
//
// types.go: the request for one selected row and the plan it becomes.
// synth.go: Synthesize, a plan for every row kind.
// claude_spawn.go: the Claude launch, rendered from the claudelaunch registry.
// codex_args.go: the words and the plugin log variable Codex launches share.
// persona.go: the workbench persona every launch door reads, and OpenCode's launch.
// kept_choices.go: what a relaunched Codex or OpenCode chat keeps of its saved launch, and the plan it runs.
// headless.go: detached, named chats. planner.go: the planner per engine, and forks.
// executor.go: Executor.Open, the one door that opens a row. solo.go: closing a chat's competing hosts.
// gate.go: the question before a mismatched live chat reboots. termios_linux.go, termios_bsd.go: its terminal requests.
// dispatch.go: the one-line protocol to a terminal or a pipe. launch_watch.go: the watch on a new pane's start.
// tmux.go: tmux in the configured socket directory. process.go: processes matched by argv, and their end.
package action
