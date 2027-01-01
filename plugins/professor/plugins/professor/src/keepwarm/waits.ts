import type { AgentInfo, ClassicHookInputs } from 'claude-code';
export type TaskSummary = NonNullable<ClassicHookInputs['Stop']['background_tasks']>[number];
export interface WaitItem { id: string; kind: string; label: string }
export interface EndedItem { item: WaitItem; ended: 'completed' | 'failed' | 'killed' }
export interface WaitSnapshot { known: boolean; items: WaitItem[]; ended?: EndedItem[] }
export function sanitizeLabel(text: string): string {
  const clean = text.replace(/[\u0000-\u0008\u000e-\u001f\u007f-\u009f]/g, '').replace(/\s+/g, ' ').trim();
  const chars = Array.from(clean);
  return chars.length > 40 ? chars.slice(0, 40).join('') + '…' : clean;
}
/**
 * Whether a task is an artifact watch: a websocket monitor Claude Code keeps for a published page, which never ends a wait.
 * shortcut: the Stop payload carries no `ambient` flag, so a `monitor` whose id has Claude Code's websocket-monitor prefix (`s` + 8 base-36) counts as one unless this chat's own Monitor call started it; upgrade when `background_tasks` names it.
 */
export function artifactWatch(task: Pick<TaskSummary, 'id' | 'type'>, started: ReadonlySet<string>): boolean {
  return task.type === 'monitor' && /^s[0-9a-z]{8}$/.test(task.id) && !started.has(task.id);
}
export function fromStop(tasks: readonly TaskSummary[] | undefined, _now: number, started: ReadonlySet<string> = new Set()): WaitSnapshot {
  if (!Array.isArray(tasks)) return { known: false, items: [] };
  const items: WaitItem[] = [], ended: EndedItem[] = [];
  for (const task of tasks) {
    if (artifactWatch(task, started)) continue;
    const kind = task.type === 'subagent' ? 'agent' : task.type === 'shell' ? 'command' : task.type;
    const item = { id: task.id, kind, label: sanitizeLabel(task.type === 'shell' ? task.command || task.description : task.description) };
    if (task.status === 'completed' || task.status === 'failed' || task.status === 'killed') ended.push({ item, ended: task.status });
    else if (!items.some(other => other.id === item.id)) items.push(item);
  }
  return { known: true, items, ...(ended.length ? { ended } : {}) };
}
export function reconcile(items: readonly WaitItem[], agents: readonly Pick<AgentInfo, 'id' | 'status'>[], pendingOnly = false): { items: WaitItem[]; ended: EndedItem[] } {
  const kept: WaitItem[] = [], ended: EndedItem[] = [];
  const statuses = new Map(agents.map(agent => [agent.id, agent.status]));
  for (const item of items) {
    const status = item.kind === 'agent' ? statuses.get(item.id) : undefined;
    if (status === 'completed' || status === 'failed' || status === 'killed') ended.push({ item, ended: status });
    else if (!pendingOnly || item.kind !== 'agent' || agentPending(status)) kept.push(item);
  }
  return { items: kept, ended };
}
/** Whether an agent still holds its waiter: not started yet, running a turn, or held on its own background work or Agent call. */
export function agentPending(status: string | undefined): boolean { return status === 'pending' || status === 'running' || status === 'waiting'; }
/** An agent as Claude Code's agent list gives it; `kind`, `teammateId` and `startTime` are absent from older Claude Code builds' records. */
export type ListedAgent = Pick<AgentInfo, 'id' | 'status' | 'parentId' | 'description'> & { kind?: string; teammateId?: string; startTime?: number };
/** The main chat's wait as a plugin reload finds it: each subagent the main loop spawned (no `parentId`) that is still pending, running
 * or waiting, an `agent` item spelled as `fromStop` spells a sub-agent task, with when it started. A teammate is never one: `kind` is
 * `local_agent`, or, on a build listing no `kind`, the agent has no `teammateId`. Shells, Monitors and sub-agents' own waits are not
 * listed by Claude Code, so they return at the next Stop. */
export function fromAgents(agents: readonly ListedAgent[]): { items: WaitItem[]; started: Map<string, number> } {
  const listed = agents.filter(agent => agentPending(agent.status) && !agent.parentId && (agent.kind === undefined ? agent.teammateId === undefined : agent.kind === 'local_agent'));
  return { items: listed.map(agent => ({ id: agent.id, kind: 'agent', label: sanitizeLabel(agent.description) })), started: new Map(listed.flatMap(agent => typeof agent.startTime === 'number' && Number.isFinite(agent.startTime) && agent.startTime > 0 ? [[agent.id, agent.startTime] as const] : [])) };
}
export function firstSeen(items: readonly WaitItem[], previous: ReadonlyMap<string, number>, now: number): Map<string, number> {
  return new Map(items.map(item => [item.id, Math.min(previous.get(item.id) ?? now, now)]));
}

export function ownedFromTool(tool: string, input: Record<string, unknown>, result: unknown): WaitItem | null {
  if (!result || typeof result !== 'object') return null;
  const r = result as Record<string, unknown>;
  if (r.error || r.status === 'completed' || r.backgroundEndsWithFinalResponse) return null;
  let id: unknown, kind: string, label: unknown;
  if (tool === 'Bash') { id = r.backgroundTaskId; kind = 'command'; label = input.command; }
  else if (tool === 'Agent') { id = r.agentId ?? r.agent_id ?? r.taskId; kind = 'agent'; label = input.description ?? r.description; }
  else if (tool === 'Skill' && r.background === true) { id = r.agentId; kind = 'agent'; label = r.commandName; }
  else if (tool === 'Monitor') { id = r.taskId; kind = 'monitor'; label = 'Monitor'; }
  else if (tool === 'Workflow') { id = r.taskId; kind = 'workflow'; label = r.workflowName ?? 'Workflow'; }
  else return null;
  return typeof id === 'string' && id.length > 0 ? { id, kind, label: sanitizeLabel(typeof label === 'string' ? label : 'your background work') } : null;
}

/** Whether the last user message is this plugin's own poke, raw or as Claude Code wraps a coordinator send; tools may follow it. */
export function warmReceipt(messages: readonly { role: string; text: string; toolUses: readonly unknown[] }[], expected: string): { own: boolean } {
  const index = messages.findLastIndex(m => m.role === 'user');
  if (index < 0) return { own: false };
  const text = messages[index]!.text;
  const wrapped = `The coordinator sent a message while you were working:\n${expected}\n\nAddress this before completing your current task.`;
  return { own: text === expected || text === wrapped };
}
