// Package action synthesizes shell actions selected from fleet rows: the launch
// line of every engine and door, and the steps that open one.
//
// types.go: the request for one selected row and the plan it becomes.
// synth.go: the plan of an agent row, and the launcher lines.
// claude_spawn.go: the Claude launch, rendered from the claudelaunch registry.
// codex_args.go: the words and the plugin log variable Codex launches share.
// persona.go: the workbench persona every launch door reads, and OpenCode's launch.
// kept_choices.go: what a relaunched Codex or OpenCode chat keeps of its saved launch, and the plan it runs.
// headless.go: detached, named chats; headless_opencode.go: OpenCode's; headless_omp.go: omp's, on its own context.
// omp_restrictions.go: the flags that restrict an omp chat, which every restore of it keeps.
// omp_cache.go: an omp chat's prompt-cache choice, written and read back as omp's own variable.
// planner.go: the planner per engine, and forks.
// executor.go: Executor.Open, a booting or agent row opened. solo.go: closing a chat's competing hosts.
// gate.go: the question before a mismatched live chat reboots. termios_linux.go, termios_bsd.go: its terminal requests.
// dispatch.go: the one-line protocol to a terminal or a pipe.
// tmux.go: tmux in the configured socket directory. process.go: processes matched by argv, and their end.
package action
