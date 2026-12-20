import type { EngineInterface } from 'claude-code';
import { abortOnly, untilAborted } from '../src/abort';
import { anyCommand, commandsToStop, startedTaskIds, type BackgroundTask } from '../src/background-commands';
import { message, plog, type DoorsState } from './doors';

// Background-command cleanup's adapter, called from professor.ts's classic.SubagentStop: every decision lives in
// src/background-commands.ts. As a sub-agent stops, each shell or monitor it started that still runs is stopped
// through TaskStop, called as the sub-agent's own, so the sub-agent ends and its report reaches its parent. Every failure is logged with its
// context and the stop goes on; a wait cut by the hook's abort leaves the rest running, one debug row.

const FILE = 'background-commands.ts';
const HOOK = 'classic.SubagentStop';

export type SubagentStopEvent = { agent_id: string; agent_type: string; agent_transcript_path?: string; background_tasks?: BackgroundTask[] };

export async function stopBackgroundCommands($: EngineInterface, doors: DoorsState, e: SubagentStopEvent, signal: AbortSignal | undefined): Promise<void> {
  if (!anyCommand(e.background_tasks)) return;
  const agent = `agent ${e.agent_id} (${e.agent_type})`;
  const path = e.agent_transcript_path;
  if (path === undefined || path === '') {
    plog($, doors, 'error', 'commands-unowned', `professor: ${agent} stopped with background commands running and no transcript path; none is stopped`, HOOK, { agentId: e.agent_id }, FILE);
    return;
  }
  let transcript: string;
  try {
    transcript = await untilAborted(() => $.fs.read(path), signal);
  } catch (error) {
    if (cut(error, $, doors, agent, 'reading its transcript')) return;
    plog($, doors, 'error', 'transcript-unread', `professor: reading the transcript of ${agent} failed (${message(error)}); its background commands keep running`, HOOK, { agentId: e.agent_id, path, error: message(error) }, FILE);
    return;
  }
  const { ids, unparsed } = startedTaskIds(transcript);
  if (unparsed > 0) plog($, doors, 'debug', 'transcript-lines-unparsed', `professor: ${unparsed} transcript ${unparsed === 1 ? 'line' : 'lines'} of ${agent} naming a task id did not parse; a command only such a line started keeps running`, HOOK, { agentId: e.agent_id, path, unparsed }, FILE);
  await Promise.all(commandsToStop(ids, e.background_tasks).map((task) => stopOne($, doors, agent, e.agent_id, task, signal)));
}

async function stopOne($: EngineInterface, doors: DoorsState, agent: string, agentId: string, task: BackgroundTask, signal: AbortSignal | undefined): Promise<void> {
  // Ids and type alone: the plugin log never holds a tool input, and a task's command and description are one.
  const detail = { agentId, taskId: task.id, type: task.type };
  try {
    const answer = await untilAborted(() => $.agent.call({ tool: 'TaskStop', input: { task_id: task.id }, agentId }, { signal }), signal);
    if (answer.deny !== undefined) {
      plog($, doors, 'error', 'command-stop-denied', `professor: stopping background ${task.type} ${task.id} of ${agent} was refused (${answer.deny}); it keeps the sub-agent open until it ends`, HOOK, { ...detail, deny: answer.deny }, FILE);
      return;
    }
    plog($, doors, 'info', 'command-stopped', `professor: stopped background ${task.type} ${task.id} of ${agent} as it stopped`, HOOK, detail, FILE);
  } catch (error) {
    if (cut(error, $, doors, agent, `stopping ${task.id}`)) return;
    plog($, doors, 'error', 'command-stop-failed', `professor: stopping background ${task.type} ${task.id} of ${agent} failed (${message(error)}); it keeps the sub-agent open until it ends`, HOOK, { ...detail, error: message(error) }, FILE);
  }
}

/** True for the hook's own abort, logged as one debug row; anything else is left to the caller's error row. */
function cut(error: unknown, $: EngineInterface, doors: DoorsState, agent: string, action: string): boolean {
  try { abortOnly(error); } catch { return false; }
  plog($, doors, 'debug', 'hook-aborted', `professor: ${action} for ${agent} was cut short by the hook's abort; its background commands keep running`, HOOK, { error: message(error) }, FILE);
  return true;
}
