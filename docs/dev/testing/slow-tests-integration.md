# Slow integration tests

## Contents

- [Test records](#test-records)

Observed durations come from the 2026-09-27 fenced `iso test pfm` capture (`-p 4 -parallel 4`, host 1-minute load 12.83 at start). Entries remain here when their current duration is below one second; source dependencies and tier dispositions still describe their behavior. Tier placement is a decision for this train; it does not claim a move is complete.

## Test records

### TestInternalLaunchPrintExecsDirectlyWithoutTmux

**Source:** [pfm/cmd/pfm/internal_launch_jail_test.go](../../../pfm/cmd/pfm/internal_launch_jail_test.go) · **Observed:** 3.54s · **Class:** process/subprocess

jailTest; exec.Command(os.Args[0], -test.run=...); helper launch uses PFM_TEST_LAUNCH_REAL; reads PFM_TMUX_DIR.

A — launch proof is a real child process even though the path under test avoids tmux.

### TestJailedEvalAttachFromPlainAndNestedTmux

**Source:** [pfm/cmd/pfm/attach_jail_test.go](../../../pfm/cmd/pfm/attach_jail_test.go) line 51 · **Observed:** 0.00s · **Class:** process/tmux

newAttachJail; real pfm index; proveAttach drives tmux/script across plain, nested, and bunker modes.

A — real tmux and shell attach behavior is the contract.

### TestUpdateRunsPostBuildActionsThroughTheSelectedCandidate

**Source:** [pfm/cmd/pfm/update_command_jail_test.go](../../../pfm/cmd/pfm/update_command_jail_test.go) line 74 · **Observed:** 2.05s · **Class:** build/git subprocess

jailTest; newTaggedBuildFixture runs git; update.Run builds/runs candidate actions; reads marker.

A — update verification crosses the fixture repository and candidate process boundary.

### TestStressResolveSixtySocketsTwoHundredPanes

**Source:** [pfm/internal/resolve/tmux_jail_test.go](../../../pfm/internal/resolve/tmux_jail_test.go) line 326 · **Observed:** 12.93s · **Class:** process/tmux

newResolveJail; start/split create 60 real tmux servers and 200 panes; New.Resolve; 200 ms settle.

A — resolution is measured against real tmux servers and pane output.

### TestMCPHandshakeAndAllToolsOverJailedStdio

**Source:** [pfm/internal/mcpserv/server_jail_test.go](../../../pfm/internal/mcpserv/server_jail_test.go) line 22 · **Observed:** 23.11s · **Class:** process/tmux/stdio

newStdioJail starts tmux/Python fixtures; buildFleetBinary runs go build; mcp.CommandTransport runs binary and tools.

A — real MCP binary, stdio, and jailed tmux round trip are the behavior.

### TestFourthEngineNeedsOnlyItsOwnPackage

**Source:** [pfm/cmd/pfm/fourth_engine_test.go](../../../pfm/cmd/pfm/fourth_engine_test.go) line 29 · **Observed:** 4.55s · **Class:** process/re-exec

parent re-execs os.Args[0] with fourthEngineHelper; registers engine surfaces; temp config/path checks.

A — isolation proof deliberately crosses a child test process.

### TestProbeDistinguishesOKMinimumGarbageMissingAndTimeout

**Source:** [pfm/internal/deps/probe_test.go](../../../pfm/internal/deps/probe_test.go) line 15 · **Observed:** 0.27s · **Class:** subprocess timeout

writeProbeStub; Probe -> probeOne -> boundedOutput -> exec.CommandContext; timeout stub runs /bin/sleep 30.

A — real child-process timeout, not CPU; keep in Tier A or add a separate injected runner unit.

### TestProbeSelfDoctorUnsupportedAndTimeoutAreHonest

**Source:** [pfm/internal/deps/probe_test.go](../../../pfm/internal/deps/probe_test.go) line 477 · **Observed:** 0.27s · **Class:** subprocess timeout

shell stubs from writeProbeStub; Probe -> self-doctor boundedOutputWithEnvironment; hung stub executes /bin/sleep 30.

A — self-doctor timeout classification is observed through real command execution, not CPU.

### TestProbeSelfDoctorTimeoutIsNotConflatedWithBroken

**Source:** [pfm/internal/deps/probe_test.go](../../../pfm/internal/deps/probe_test.go) line 576 · **Observed:** 0.27s · **Class:** subprocess timeout

two shell stubs; Probe runs version/help/summary via exec.CommandContext; summary timeout uses /bin/sleep 30.

A — real subprocess timeout and quick non-zero cases cross the unit boundary.

### TestVersionProbeTimeoutIsNotConflatedWithBroken

**Source:** [pfm/internal/deps/probe_test.go](../../../pfm/internal/deps/probe_test.go) line 80 · **Observed:** 0.27s · **Class:** subprocess timeout

writeProbeStub; Probe -> boundedOutput; hung stub is /bin/sleep 30, broken stub exits 7.

A — timeout-vs-broken is process behavior; the old CPU label is false.

### TestMCPMalformedFrameReturnsJSONRPCError

**Source:** [pfm/internal/mcpserv/server_stress_jail_test.go](../../../pfm/internal/mcpserv/server_stress_jail_test.go) line 14 · **Observed:** 3.64s · **Class:** process/stdio

setupBackendPaths; buildFleetBinary; exec.Command(binary, ..., mcp); StdinPipe/StdoutPipe JSON-RPC.

A — direct real MCP daemon process and pipes are under test.

### TestMCPMetadataThreadIdentityRoutesDistinctCodexSeats

**Source:** [pfm/internal/mcpserv/metadata_identity_jail_test.go](../../../pfm/internal/mcpserv/metadata_identity_jail_test.go) line 175 · **Observed:** 3.02s · **Class:** process/tmux plus MCP

metadataIdentityService -> newStdioJail starts tmux/Python rows; in-memory MCP clients call capture/keys/call.

A — MCP transport is in memory, but live seat fixtures are real tmux processes.

### TestBootingRowInteractivePickerJailed

**Source:** [pfm/cmd/pfm/booting_row_jail_test.go](../../../pfm/cmd/pfm/booting_row_jail_test.go) line 181 · **Observed:** 3.00s · **Class:** process/tmux

newBootingPickerJail; real tmux driver exec.Command; jail.startTarget; send-keys and pane/client polling.

A — interactive picker and attach are real tmux behavior.

### TestTerminalShellActionExecsInteractiveZsh

**Source:** [pfm/internal/action/dispatch_test.go](../../../pfm/internal/action/dispatch_test.go) line 28 · **Observed:** 1.57s · **Class:** subprocess/shell

writes .zshrc; re-execs test binary; helper invokes interactive zsh function and marker.

A — interactive zsh execution is explicitly the behavior under test.

### TestOSCTitleWriteNeverTouchesTheWindowName

**Source:** [pfm/internal/gather/rename_second_writer_jail_test.go](../../../pfm/internal/gather/rename_second_writer_jail_test.go) line 117 · **Observed:** 2.28s · **Class:** process/tmux/tty

startRenameProbeServer; tmux commands; TmuxProbe.RenameWindow; writes pane tty escape; polls tmux name/title.

A — tmux pane title/window behavior requires the real server and tty.

### TestRenameWindowLatchSurvivesAScreenTitleEscape

**Source:** [pfm/internal/gather/rename_second_writer_jail_test.go](../../../pfm/internal/gather/rename_second_writer_jail_test.go) line 152 · **Observed:** 2.17s · **Class:** process/tmux/tty

startRenameProbeServer; tmux allow-rename; TmuxProbe.RenameWindow; pane tty screen-title escape.

A — latch behavior is a real second-writer interaction.

### TestAutomaticRenameIsNotTheSecondWriter

**Source:** [pfm/internal/gather/rename_second_writer_jail_test.go](../../../pfm/internal/gather/rename_second_writer_jail_test.go) line 90 · **Observed:** 2.20s · **Class:** process/tmux

startRenameProbeServer; tmux automatic-rename option; TmuxProbe.RenameWindow; settled name query.

A — automatic-rename semantics are external tmux behavior.

### TestScreenTitleEscapeIsTheSecondWriterWhenAllowRenameIsOn

**Source:** [pfm/internal/gather/rename_second_writer_jail_test.go](../../../pfm/internal/gather/rename_second_writer_jail_test.go) line 136 · **Observed:** 2.24s · **Class:** process/tmux/tty

startRenameProbeServer; tmux allow-rename; real pane tty \ek...\e\\; settled window query.

A — screen-title writer behavior cannot be established with an in-process fake alone.

### TestCodexClearRefreshesBaselineAndRetainsFailedRetirement

**Source:** [pfm/internal/picker/refresh_codex_clear_retry_jail_test.go](../../../pfm/internal/picker/refresh_codex_clear_retry_jail_test.go) line 25 · **Observed:** 0.83s · **Class:** process/tmux/SQLite

jailTest; startCodexStatusPane real tmux; temp SQLite store; fleet.ReconcileCodexPanes; indexer reruns.

A — Codex pane status and retirement retry are coupled to real tmux output.

### TestMCPMetadataSignsExplicitTargetWithoutRedirectingIt

**Source:** [pfm/internal/mcpserv/metadata_identity_jail_test.go](../../../pfm/internal/mcpserv/metadata_identity_jail_test.go) line 473 · **Observed:** 1.41s · **Class:** process/tmux plus MCP

metadataIdentityService -> real newStdioJail tmux/Python seats; in-memory MCP call; call capture.

A — explicit target/provenance proof resolves and types into a real pane.

### TestJailedPickerEscDoesNotWritePendingKillOrPrimarySwitch

**Source:** [pfm/cmd/pfm/picker_cancel_jail_test.go](../../../pfm/cmd/pfm/picker_cancel_jail_test.go) line 20 · **Observed:** 1.59s · **Class:** process/tmux

newPickerCancelJail; direct tmux session script; send C-x/Escape; marker, primary, and kill-store reads.

A — picker input and side-effect suppression are interactive tmux behavior.

### TestStressTenSimultaneousKillExits

**Source:** [pfm/internal/kill/tmux_jail_test.go](../../../pfm/internal/kill/tmux_jail_test.go) line 251 · **Observed:** 1.05s · **Class:** process/tmux/SQLite

newKillTmuxJail; 10 tmux reader panes; SQLite killed rows; concurrent NewFinisher.Run; pane/crumb checks.

A — simultaneous process exit and tmux cleanup are the contract.

### TestReconcileCodexPanesRecordsTheNameItReAppliedAfterAClear

**Source:** [pfm/cmd/pfm/reconcile_codex_panes_jail_test.go](../../../pfm/cmd/pfm/reconcile_codex_panes_jail_test.go) line 1132 · **Observed:** 1.44s · **Class:** process/tmux/SQLite

startCodexStatusPane; temp SQLite; fleet.ReconcileCodexPanesWith; fake renamer plus real status pane.

A — live pane status is an external process surface.

### TestReconcileCodexPanesFollowsTheLiveProcessesCurrentRollout

**Source:** [pfm/cmd/pfm/reconcile_codex_panes_jail_test.go](../../../pfm/cmd/pfm/reconcile_codex_panes_jail_test.go) line 709 · **Observed:** 1.36s · **Class:** process/tmux/SQLite

startCodexStatusPane; temp SQLite rollouts/bindings; ReconcileCodexPanesWith; compose live-row check.

A — current process status line is supplied by real tmux.

### TestReconcileCodexPanesSkipsDuplicateNameWithoutUsableBindingQuietly

**Source:** [pfm/cmd/pfm/reconcile_codex_panes_jail_test.go](../../../pfm/cmd/pfm/reconcile_codex_panes_jail_test.go) line 361 · **Observed:** 0.76s · **Class:** process/tmux/SQLite

startCodexStatusPane; temp SQLite names/rollouts; fleet.ReconcileCodexPanes; binding/warning checks.

A — duplicate-name handling is driven by a live tmux status pane.
