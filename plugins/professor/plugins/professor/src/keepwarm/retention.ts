// Keep-warm's session state files' age retention: a session that ended without removing its file (a crash, a kill) leaves it
// behind, so session start deletes every one untouched for 14 days, in one process.

/** Days a session state file, or a write's leftover temporary file, may go untouched before session start deletes it. */
export const STATE_RETENTION_DAYS = 14;

/**
 * Deletes, in each folder `$2`, `$5`, …, the files matching the glob after it older than `$1` minutes, sparing the files
 * matching the glob after that (the running session's); a folder that is not there is no failure. One `find` per folder,
 * so no process runs per file; every folder is tried, and the exit code is the last failure's.
 */
export const RETENTION_SCRIPT = 'm=$1; shift; s=0; while [ $# -ge 3 ]; do if [ -d "$1" ]; then find "$1" -maxdepth 1 -type f -name "$2" ! -name "$3" -mmin +"$m" -exec rm -f {} + || s=$?; fi; shift 3; done; exit $s';

/**
 * The failure text of a retention process's result, or undefined when it failed nowhere that matters: exit 0, or only
 * `find: '…': No such file or directory` lines (GNU and BSD `find` both), a file another session's sweep removed after this
 * `find` listed it. Any other stderr line, or a non-zero exit that wrote nothing, is the failure, named after the exit code.
 */
export function retentionFailure(out: { exitCode: number; stderr: string }): string | undefined {
  if (out.exitCode === 0) return undefined;
  const said = out.stderr.split('\n').map((line) => line.trim()).filter((line) => line !== '');
  const lines = said.filter((line) => !/^find: .*: No such file or directory$/.test(line));
  return said.length > 0 && lines.length === 0 ? undefined : `exited ${String(out.exitCode)}: ${lines.join('\n')}`;
}

/** A session id's shape, a UUID, as a glob: only files so named are a session's, since PROFESSOR_KEEPWARM_STATE_DIR may
 * name a folder that holds other files too. */
export const SESSION_GLOB = '????????-????-????-????-????????????';

/** The one retention process over `dir`, the sessions directory: its state files and the temporary files a write left, the
 * running session's spared. None for a directory that is not absolute (none resolved), as the process runs from `/`. */
export function stateRetentionArgv(dir: string, sessionId: string, days: number = STATE_RETENTION_DAYS): string[] | undefined {
  if (!dir.startsWith('/')) return undefined;
  return ['/bin/sh', '-c', RETENTION_SCRIPT, 'retention', String(days * 1440), dir, `${SESSION_GLOB}.json`, `${sessionId}.json`, dir, `.${SESSION_GLOB}.*.tmp`, `.${sessionId}.*.tmp`];
}
