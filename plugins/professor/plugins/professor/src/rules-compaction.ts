// Which loop a compaction's SessionStart (compact) starts, pure. Claude Code from 2.1.330 names a compacted sub-agent
// in that start's `agent_id` and main's carries none, so the start alone decides, whether or not professor saw the
// compaction. An earlier engine names nothing: each `session.compact` seen is paired with the next start instead.
import { MAIN } from './rules-visible-to';

/** The first Claude Code release seen naming a compacted sub-agent in its start (2.1.300 does not). */
const COMPACT_START_NAMES_LOOP = [2, 1, 330] as const;

/** Whether an engine version (`2.1.331`, `2.1.331-dev`) names the compacted loop in its start; an unreadable one does not. */
export function compactStartNamesLoop(version: string | undefined): boolean {
  const parts = /^(\d+)\.(\d+)\.(\d+)/.exec(version ?? '');
  if (parts === null) return false;
  for (let at = 0; at < COMPACT_START_NAMES_LOOP.length; at++) {
    const diff = Number(parts[at + 1]) - COMPACT_START_NAMES_LOOP[at]!;
    if (diff !== 0) return diff > 0;
  }
  return true;
}

/** The loop a start belongs to, or the compactions it could be (`unpaired`); `compacting` is what still waits for a start. */
export type CompactionStart = { loop: string; compacting: string[] } | { loop: undefined; unpaired: string[]; compacting: string[] };

/**
 * Pairs a SessionStart (compact) with its loop: the `agent_id` it carries, else main on an engine whose start names
 * its loop, else the one compaction `session.compact` saw (`compacting`, oldest first). None or several seen on such
 * an engine is unpairable.
 */
export function compactionStart(agentId: string | undefined, namesLoop: boolean, compacting: readonly string[]): CompactionStart {
  if (agentId || namesLoop) {
    const loop = agentId || MAIN;
    const at = compacting.indexOf(loop);
    return { loop, compacting: compacting.filter((_, index) => index !== at) };
  }
  if (compacting.length === 1) return { loop: compacting[0]!, compacting: [] };
  return { loop: undefined, unpaired: [...compacting], compacting: [] };
}
