// Package deps owns the external-command contract for pfm: which commands it may run on which
// platform, how it starts, signals and waits on them, and how it probes what is installed.
//
// Entry points: Registry (registry.go) and Resolve (resolve.go) gate a command by platform; Runner, with
// RealRunner and FakeRunner (runner.go), runs one; Probe (probe.go) reads the installed versions.
// Files:
//   - registry.go: the command registry and its version parsers.
//   - registry_chat_memory.go: its entries for the per-chat memory limit.
//   - resolve.go: Resolve and Executable, the one lookup door and its cache; the platform gate
//     Resolve and RealRunner share; LookPathIn, a lookup on another process's PATH.
//   - runner.go: the process runner, real and fake: run, start, detach, kill, group signals.
//   - runner_script.go: the FakeRunner's Run answers: Script, Handle (computed at call time), the ledger.
//   - test_allowance.go: AllowInTest, a test's leave to run a real command a door refuses in tests.
//   - unit_net.go: ArmUnitNet, the armed unit binary's refusal of every start and host-tool lookup;
//     ServeUnitNet, the stand-ins testjail plays in process there.
//   - runner_capped.go: cappedBuffer, the bounded output buffer behind RunOptions.OutputLimit.
//   - runner_output.go: StartOutput, the output and exit a FakeRunner child plays at Start.
//   - runner_group.go: signalGroup, and the group SIGKILL repeated while a member of the group lives.
//   - runner_group_linux.go, runner_group_darwin.go: GroupGone, when a refused group signal means the group is
//     gone; killGroup, the one door that SIGKILLs a whole group.
//   - probe.go: the version and self-doctor probes and their results.
//   - version.go: EmbeddedVersion, the version parser for a command whose output has no fixed shape.
//   - probe_bound.go: one bounded probe call, its bound on the probe clock and how it ended.
//   - probe_home.go: the throwaway engine home a probe runs an engine in.
//   - commit_gate.go: the commit section a deadline may not interrupt once it starts.
//   - environment.go: the child environments: one key set once, git's repository variables dropped.
//   - dial.go: the unix socket doors, a client's and an owner-only server's.
package deps
