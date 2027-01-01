import type { AgentInfo } from 'claude-code';
import type { ListedAgent, WaitItem } from './waits';
/** What can be known of one pending item without the model: a field that cannot be read is absent, never guessed. `status` is Claude
 * Code's own word for an agent; `size` and `writtenAt` are a command's output file. */
export interface PokeItem extends WaitItem { firstSeenAt: number; status?: string; activeAt?: number; path?: string; size?: number; writtenAt?: number }
export type RosterAgent = ListedAgent & { lastRequest?: { at?: number } } & Partial<Pick<AgentInfo, 'type'>>;
/** The file Claude Code writes an item's output to, from the call that started the item: the tool's own record, else the line its text names it on. */
export function outputPath(result: unknown, text: string | undefined): string | undefined {
  const r = (typeof result === 'object' && result !== null ? result : {}) as Record<string, unknown>;
  const path = r.backgroundOutputPath ?? r.outputFile ?? /Output is being written to: (\/\S+\.output)/.exec(text ?? '')?.[1];
  return typeof path === 'string' && path.startsWith('/') && !/[\s`]/.test(path) ? path : undefined;
}
const time = (n: unknown): number[] => typeof n === 'number' && Number.isFinite(n) && n > 0 ? [n] : [];
export function pokeItem({ item, firstSeenAt, agent, seenActiveAt, path, file }: { item: WaitItem; firstSeenAt: number; agent?: RosterAgent; seenActiveAt?: number; path?: string; file?: { size: number; mtimeMs?: number } }): PokeItem {
  const base = { ...item, firstSeenAt }, written = time(file?.mtimeMs);
  // An agent's file is its transcript: its last write is the agent's last activity, its size says nothing.
  if (item.kind === 'agent') {
    const active = [...time(seenActiveAt), ...time(agent?.lastRequest?.at), ...written];
    return { ...base, ...(agent ? { status: agent.status } : {}), ...(active.length ? { activeAt: Math.max(...active) } : {}), ...(path && file ? { path } : {}) };
  }
  return path && file ? { ...base, path, size: file.size, ...(written.length ? { writtenAt: written[0] } : {}) } : base;
}
