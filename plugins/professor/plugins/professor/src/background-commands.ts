// Which background commands a finished sub-agent leaves running, pure. A sub-agent whose shell or monitor still runs
// stays alive so that command's end can wake it: the result reaches that sub-agent alone, never its parent, so once it
// stops, a command still running only holds it open, its report held from the parent until the command ends. The
// engine lists every background task of the session with no owner, so ownership comes from the sub-agent's own
// transcript: the task ids its Bash and Monitor results started.

/** One task of a SubagentStop's `background_tasks`, as the engine sends it. */
export type BackgroundTask = { id: string; type: string; status?: string; description?: string; command?: string };

/** The task types that are commands: a Bash call run in or moved to the background, and a Monitor. */
export const COMMAND_TYPES: ReadonlySet<string> = new Set(['shell', 'monitor']);

/** The task ids `transcript`'s tool results started, and how many of its lines naming one could not be parsed (a line
 * still being written is cut). Bash names its task `backgroundTaskId`, Monitor `taskId` beside its `timeoutMs`. */
export function startedTaskIds(transcript: string): { ids: Set<string>; unparsed: number } {
  const ids = new Set<string>();
  let unparsed = 0;
  for (const line of transcript.split('\n')) {
    if (!line.includes('"backgroundTaskId"') && !line.includes('"taskId"')) continue;
    let entry: unknown;
    try { entry = JSON.parse(line); } catch {
      unparsed++;
      continue;
    }
    const result = typeof entry === 'object' && entry !== null ? (entry as { toolUseResult?: unknown }).toolUseResult : undefined;
    if (typeof result !== 'object' || result === null) continue;
    const { backgroundTaskId, taskId, timeoutMs } = result as { backgroundTaskId?: unknown; taskId?: unknown; timeoutMs?: unknown };
    if (typeof backgroundTaskId === 'string') ids.add(backgroundTaskId);
    if (typeof taskId === 'string' && typeof timeoutMs === 'number') ids.add(taskId);
  }
  return { ids, unparsed };
}

/** The commands of `tasks` the sub-agent started: the ones to stop as it stops. */
export function commandsToStop(started: ReadonlySet<string>, tasks: readonly BackgroundTask[] | undefined): BackgroundTask[] {
  return (tasks ?? []).filter((task) => COMMAND_TYPES.has(task.type) && started.has(task.id));
}

/** Whether `tasks` hold any command at all: none, and the transcript goes unread. */
export function anyCommand(tasks: readonly BackgroundTask[] | undefined): boolean {
  return (tasks ?? []).some((task) => COMMAND_TYPES.has(task.type));
}
