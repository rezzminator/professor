// Tool visibility's failure classification and diagnostics, pure. Operational failures keep the
// documented fail-open result; the screen must say what was not checked and why. What reaches the screen,
// a runaway plugin's included, is failure-screen.ts's to decide.
import type { HookFailure } from 'claude-code';
import { causeText, message } from './failure-screen';

/** A definition file that no longer exists (ENOENT), or whose folder became a file (ENOTDIR): removed between its listing and its read, as a deleted worktree's.
 * The worker may preserve an errno code or serialize it into the message; the engine wraps `$.fs.read` failures as `...failed: ENOENT`, so the token is matched after the start, a space or a colon (not inside a path like `/defs/ENOENT.md`). */
export function missingDefinition(error: unknown): boolean {
  if (typeof error === 'object' && error !== null && 'code' in error && typeof error.code === 'string') return error.code === 'ENOENT' || error.code === 'ENOTDIR';
  return /(?:^|[\s:])(?:ENOENT|ENOTDIR)\b/.test(message(error)); // shortcut: a path with ` ENOENT` after a space still reads as errno; no engine path does
}

/** A host mode that takes no tools: no session bound in this process, or a session run with `--tools ""`. A normal state, not a fault. */
export function registrationRefused(error: unknown): boolean {
  return /no session is bound in this process|has no built-in tools \(--tools ""\)/.test(message(error));
}

/** A session that offers no `/reload-plugins` (a headless run) cannot reload and has nothing to repair. */
export function noReloadCommand(error: unknown): boolean {
  return /no command named \/reload-plugins in this session/.test(message(error));
}

/** Claude Code refuses `$.command.run` in a session stopped with no input since: the chat is idle by its owner's choice, not broken. */
export function sessionStopped(error: unknown): boolean {
  return /the session was stopped and nobody has sent input since/.test(message(error));
}

export function unresolvedLoopText(agentId: string, action: string): string {
  return `professor: loop ${agentId} resolves to no agent type while ${action}; proceeding unchecked: its listings, spawns and tool calls are left whole; restore its agent-list entry or SubagentStart type announcement to resume visibility checks`;
}

/** An engine-owned loop (a fork of its own: compaction, memory) carries an id no agent list row or announcement names; no rule governs it. */
export function engineLoopText(agentId: string, action: string): string {
  return `professor: loop ${agentId} is the engine's own (no agent list row or SubagentStart names it) while ${action}; no visibility rule governs it, its listings, spawns and tool calls are left whole`;
}

export function hookFailureText(hook: string, failure: Pick<HookFailure, 'kind' | 'message'>, context: string): string {
  return `${hook} failed; proceeding unchecked (${context}; ${causeText(failure)})`;
}

const FAILURE_CAUSES = {
  'check-failed': (reason: string) => `checking calls failed: ${reason}; they go through`,
  'rewrite-failed': (reason: string) => `rewriting listings failed: ${reason}; they are left whole`,
  'agent-list-failed': (reason: string) => `listing agents failed: ${reason}; each loop takes its announced type, else is treated as unknown`,
};

/** A check, rewrite or agent-list failure's cause, the screen's burst key: the failure kind and its message, never the loop, tool or listing. */
export function failureCause(kind: keyof typeof FAILURE_CAUSES, reason: string): string {
  return FAILURE_CAUSES[kind](reason);
}

/** A Skill call whose skill argument names nothing: only the Skill tool itself is checked. */
export function skillUnnamedText(skill: unknown, loop: string): string {
  const what = skill === undefined || skill === null ? 'absent' : typeof skill === 'string' ? 'blank' : `a ${typeof skill}`;
  return `professor: a Skill call from loop ${loop} names no skill (its skill argument is ${what}); only the Skill tool itself is checked`;
}

/** The agent list could not be read: the loop takes the type SubagentStart announced, else it is unknown and goes unchecked. */
export function agentListFailedText(agentId: string, action: string, reason: string, type: string | undefined): string {
  return `professor: listing agents failed: ${reason} while ${action}; loop ${agentId} ${type ? `takes its announced type ${type}` : 'is treated as unknown'}`;
}
