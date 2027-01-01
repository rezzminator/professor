// The plugin-log library: level files under one directory per plugin, rows bounded and keyed in one order,
// rotation past a cap, and a loss-free write queue.
// This is professor's own logging module; edit it here.
// It runs in the function-hook sandbox: no Node API; every write is a /bin/sh process run through the caller's
// `PluginLogIo`, which also reads the lock and stats the level files.

export type PluginLogLevel = 'error' | 'warning' | 'info' | 'debug';
export type PluginLogFields = { plugin: string; /** The plugin's own release version, never shortened; `unknown` when the caller cannot tell. */ version: string; level: PluginLogLevel; event: string; msg: string; where: string; session?: string; detail?: Record<string, unknown>; /** The row's own time, when it is not the writing time. */ ts?: string };

/** A level file past this size moves aside to `.1`, older generations shifting up. */
export const PLUGIN_LOG_CAP_BYTES = 20971520;
/** Rotated generations each level file keeps (`.1` newest … `.5`). */
export const PLUGIN_LOG_KEEP = 5;
/** One row's bound in UTF-8 bytes, its newline included. */
export const ROW_MAX_BYTES = 4096;
/** At most this many unwritten rows are held for the next flush; past it the oldest go, counted. */
export const PLUGIN_LOG_HOLD_ROWS = 2_000;
/** A lock whose holder's epoch is more than this many seconds older than the writer's is broken, its pid alive or not. */
export const LOCK_STALE_SECONDS = 30;
/** Claim attempts before a writer gives up on a live holder; each waits 0.05 s, so about 10 s with no clock read. */
export const LOCK_WAIT_ROUNDS = 200;
/** Rounds a lock may read empty (a claimer killed between creating it and writing its token) before it is broken. */
export const LOCK_EMPTY_ROUNDS = 20;
/** Rows one append process carries. */
export const APPEND_BATCH_ROWS = 64;

const LEVEL_FILES: Record<PluginLogLevel, string> = { error: 'errors.jsonl', warning: 'warnings.jsonl', info: 'info.jsonl', debug: 'debug.jsonl' };

/** `$PLUGIN_LOG_DIR/{plugin}` when the override is set, else `{home}/.local/state/{plugin}/logs`; undefined is logging off. */
export function pluginLogDir(override: string | undefined, home: string | undefined, plugin: string): string | undefined {
  if (override) return `${override.replace(/\/+$/, '')}/${plugin}`;
  return home ? `${home.replace(/\/+$/, '')}/.local/state/${plugin}/logs` : undefined;
}

/** The screen shows error rows only; warning, info and debug rows go to their files. */
export function onScreen(level: PluginLogLevel): boolean {
  return level === 'error';
}

/** UTF-8 byte count without TextEncoder. */
function utf8Bytes(text: string): number {
  let bytes = 0;
  for (const char of text) { const point = char.codePointAt(0)!; bytes += point <= 0x7f ? 1 : point <= 0x7ff ? 2 : point <= 0xffff ? 3 : 4; }
  return bytes;
}

/** Longest code-point prefix of `text` for which `fits` holds (fits('') must hold). */
function fitPrefix(text: string, fits: (prefix: string) => boolean): string {
  const chars = Array.from(text);
  let low = 0; let high = chars.length;
  while (low < high) {
    const at = Math.ceil((low + high) / 2);
    if (fits(chars.slice(0, at).join(''))) low = at; else high = at - 1;
  }
  return chars.slice(0, low).join('');
}

/**
 * One JSONL row, keys in order ts, plugin, version, level, event, msg, where, session, detail; at most ROW_MAX_BYTES with its
 * newline. An oversized row's detail becomes {truncated, bytes} (bytes: the whole row's), then msg, session, where,
 * event and plugin shorten in that order; it never throws on size.
 */
export function levelRow(fields: PluginLogFields, nowMs: number): string {
  if (!Object.prototype.hasOwnProperty.call(LEVEL_FILES, fields.level)) throw new Error(`plugin log invalid level: ${String(fields.level)}`);
  const own = fields.ts === undefined ? Number.NaN : Date.parse(fields.ts);
  const row: Record<string, unknown> = { ts: new Date(Number.isFinite(own) ? own : nowMs).toISOString(), plugin: fields.plugin, version: fields.version, level: fields.level, event: fields.event, msg: fields.msg, where: fields.where, ...(fields.session ? { session: fields.session } : {}), ...(fields.detail !== undefined ? { detail: fields.detail } : {}) };
  const serialize = () => `${JSON.stringify(row)}\n`;
  const bytes = utf8Bytes(serialize());
  if (bytes <= ROW_MAX_BYTES) return serialize();
  row.detail = { truncated: true, bytes };
  for (const key of ['msg', 'session', 'where', 'event', 'plugin']) {
    if (typeof row[key] !== 'string') continue;
    row[key] = fitPrefix(row[key] as string, (prefix) => { row[key] = prefix; return utf8Bytes(serialize()) <= ROW_MAX_BYTES; });
    if (key === 'session' && row.session === '') delete row.session;
    if (utf8Bytes(serialize()) <= ROW_MAX_BYTES) return serialize();
  }
  return serialize();
}

/**
 * A file lock, `$lock`, holding one line: the token `{pid} {epoch} {batch}` (`epoch` the writer's now in whole seconds
 * and `batch` a random id, both passed in by the JS side, so no `date`). Claimed by a noclobber create in a subshell,
 * a fork with no exec. A holder whose pid is dead (`kill -0`) or whose epoch is more than `LOCK_STALE_SECONDS` older
 * than ours is broken: the lock moves aside to `$lock.dead.{pid}`, and when the moved token is not the stale one read
 * (a writer took the lock meanwhile) it is put back by the same noclobber create. A holder equal to this writer's own
 * token (a breaker moved its lock aside and put it back) means it holds the lock: no wait. Another live holder is waited
 * on for `LOCK_WAIT_ROUNDS` rounds of 0.05 s. A lock that reads empty for `LOCK_EMPTY_ROUNDS` rounds lost its claimer
 * between create and write, and is broken.
 * A directory `$lock` is the v1 writer's lock, its token in `$lock/pid`: broken by the same rules, its stage and dead
 * directories of dead pids swept with it. A v1 writer breaking or releasing it first renames that token to
 * `$lock/pid.claim.{epoch}.{pid}`, so a directory lock with no token but a claim is held by the claim's pid and epoch.
 * `lk_held` re-reads the lock before each step and, when it no longer holds this writer's token, claims it again: two
 * writers breaking one stale lock at once can move a fresh holder's lock aside, and this bounds the two holders' overlap
 * to one step (a row's append, one write, or one rotation check).
 * `unlock` releases on the success path: the lock first reads `{token} done`, then moves to `$lock.released` (`mv -f`,
 * the one exec of an uncontended append), so a run killed at any point after its append, or aborted after its exit, is
 * known to have written its batch. A `{token} done` lock another writer breaks is first copied to `$lock.done`, a slot of
 * its own, so the breaker's own release never overwrites that proof. No EXIT-trap release.
 * A re-claim `lk_held` cannot make in `LOCK_WAIT_ROUNDS` rounds empties `over` and lets the rest of the batch append
 * unlocked, never re-claiming: its earlier rows are written, and a failure would queue them again.
 * Usage: `lock LOCKPATH EPOCH BATCH` … `lk_held` … `unlock`; the script that embeds it defines `fail FILE CAUSE` and
 * reads `over` as its rotation switch.
 */
export const LOCK_FN = `lk_stale() {
  lk_p=\${1%% *}; lk_e=\${1#* }; lk_e=\${lk_e%% *}
  case $lk_p in ''|*[!0-9]*) return 0 ;; esac
  case $lk_e in ''|*[!0-9]*) return 0 ;; esac
  ! kill -0 "$lk_p" 2>/dev/null || [ $((lk_epoch - lk_e)) -gt ${LOCK_STALE_SECONDS} ]
}
lk_sweep() {
  for lk_s in "$lk_lock".[0-9]* "$lk_lock".dead.[0-9]*; do
    lk_p=\${lk_s##*.}
    case $lk_p in ''|*[!0-9]*) continue ;; esac
    if [ "$lk_p" != "$$" ] && [ -e "$lk_s" ] && ! kill -0 "$lk_p" 2>/dev/null; then rm -rf "$lk_s" 2>/dev/null || :; fi
  done
}
lk_break() {
  lk_dead="$lk_lock.dead.$$"
  if [ -e "$lk_dead" ]; then rm -rf "$lk_dead" 2>/dev/null || :; fi
  mv -f "$lk_lock" "$lk_dead" 2>/dev/null || return 0
  lk_moved=
  if [ -d "$lk_dead" ]; then IFS= read -r lk_moved < "$lk_dead/pid" 2>/dev/null || :
  else IFS= read -r lk_moved < "$lk_dead" 2>/dev/null || :
  fi
  if [ "$lk_moved" != "$1" ] && [ -n "$lk_moved" ]; then
    # A v1 directory goes back only onto a free path: \`mv\` onto an existing file fails, so a v2 claim made meanwhile stands.
    if [ -d "$lk_dead" ]; then [ -e "$lk_lock" ] || mv "$lk_dead" "$lk_lock" 2>/dev/null || :
    else ( set -C; printf '%s\\n' "$lk_moved" > "$lk_lock" ) 2>/dev/null || :
    fi
  fi
  rm -rf "$lk_dead" 2>/dev/null || :
  lk_sweep
}
lock() {
  lk_lock=$1; lk_epoch=$2; lk_batch=$3; lk_token="$$ $2 $3"; lk_round=0; lk_empty=0; lk_lost=
  while :; do
    lk_round=$((lk_round + 1))
    [ "$lk_round" -le ${LOCK_WAIT_ROUNDS} ] || { [ -z "\${lk_soft-}" ] || return 1; fail "$lk_lock" 'lock held by another writer'; }
    lk_holder=
    if [ -d "$lk_lock" ]; then
      IFS= read -r lk_holder < "$lk_lock/pid" 2>/dev/null || :
      if [ -z "$lk_holder" ]; then
        for lk_c in "$lk_lock"/pid.claim.*; do
          [ -e "$lk_c" ] || continue
          lk_c=\${lk_c##*/pid.claim.}; lk_holder="\${lk_c#*.} \${lk_c%%.*}"
        done
      fi
    elif ( set -C; printf '%s\\n' "$lk_token" > "$lk_lock" ) 2>/dev/null; then break
    else IFS= read -r lk_holder < "$lk_lock" 2>/dev/null || :
    fi
    [ "$lk_holder" != "$lk_token" ] || break
    if [ -n "$lk_holder" ]; then
      lk_empty=0
      if lk_stale "$lk_holder"; then
        case $lk_holder in *' done') printf '%s\\n' "$lk_holder" > "$lk_lock.done" 2>/dev/null || : ;; esac
        lk_break "$lk_holder"; continue
      fi
    elif [ ! -e "$lk_lock" ]; then continue
    else
      lk_empty=$((lk_empty + 1))
      if [ "$lk_empty" -ge ${LOCK_EMPTY_ROUNDS} ]; then lk_empty=0; lk_break ''; continue; fi
    fi
    sleep 0.05
  done
  trap 'exit 1' HUP INT TERM
}
lk_held() {
  lk_holder=
  IFS= read -r lk_holder < "$lk_lock" 2>/dev/null || :
  [ "$lk_holder" != "$lk_token" ] && [ -z "$lk_lost" ] || return 0
  # A re-claim that times out lets the batch finish unlocked, rotation off (\`over\` emptied): its earlier rows are on disk,
  # and failing now would queue them again.
  lk_soft=1; lock "$lk_lock" "$lk_epoch" "$lk_batch" || { over=; lk_lost=1; }; lk_soft=
}
unlock() {
  lk_holder=
  IFS= read -r lk_holder < "$lk_lock" 2>/dev/null || :
  if [ "$lk_holder" = "$lk_token" ]; then
    # The batch is on disk: a breaker moving the lock away meanwhile fails neither step, or the batch would be queued again.
    printf '%s done\\n' "$lk_token" 2>/dev/null > "$lk_lock" || :
    mv -f "$lk_lock" "$lk_lock.released" 2>/dev/null || :
  fi
}`;

/**
 * Appends `file row` pairs under the directory's lock, builtins only. Its operands: dir, plugin, version, epoch, batch, and the
 * level files the JS side found over the cap (space-separated); only those are re-measured (`wc -c`) and rotated, under
 * the lock, so two writers never both move a full file aside.
 */
export const APPEND_SCRIPT = `set -eu
umask 077
dir=$1; plugin=$2; version=$3; epoch=$4; batch=$5; over=$6; shift 6
fail() { printf '%s: %s\\n' "$1" "$2" >&2; exit 1; }
# No operand starts with '-': a relative directory is passed as ./dir, so no command reads it as an option.
case $dir in /*) ;; *) dir=./$dir;; esac
odd=1
for arg do
  if [ "$odd" = 1 ]; then
    case "$arg" in errors.jsonl|warnings.jsonl|info.jsonl|debug.jsonl) ;; *) printf '%s: invalid level file: %s\\n' "$dir" "$arg" >&2; exit 2;; esac
    odd=0
  else odd=1
  fi
done
[ -d "$dir" ] || mkdir -p "$dir" || fail "$dir" 'cannot create the log directory'
${LOCK_FN}
lock "$dir/.lock" "$epoch" "$batch"
checked=
# A level file the JS side found over the cap, not yet re-measured in this run.
due() {
  case " $over " in *" $1 "*) ;; *) return 1;; esac
  case " $checked " in *" $1 "*) return 1;; esac
  checked="$checked $1"
}
cap() {
  if [ -f "$1" ]; then
    bytes=$(wc -c < "$1") || exit 1
    bytes=$((bytes))
    if [ "$bytes" -gt ${PLUGIN_LOG_CAP_BYTES} ]; then
      n=${PLUGIN_LOG_KEEP}; while [ "$n" -gt 1 ]; do n=$((n - 1)); if [ -e "$1.$n" ]; then mv -f "$1.$n" "$1.$((n + 1))" || exit 1; fi; done
      mv -f "$1" "$1.1" || exit 1; return 0
    fi
  fi
  return 1
}
# The cap row of a moved file: debug.jsonl is a ring, its row at debug in the new debug.jsonl; any other file's is a warning.
capped() {
  if [ "$1" = debug.jsonl ]; then level=debug; into=debug.jsonl; else level=warning; into=warnings.jsonl; fi
  msg='level file exceeded ${PLUGIN_LOG_CAP_BYTES} bytes; moved aside'
  detail=$(printf '{"file":"%s"}' "$1")
  truncated=false
  while :; do
    notice=$(printf '{"ts":"%s","plugin":"%s","version":"%s","level":"%s","event":"log-capped","msg":"%s","where":"src/plugin-log.ts#APPEND_SCRIPT"%s,"detail":%s}' "$ts" "$plugin" "$version" "$level" "$msg" "$session" "$detail")
    # BSD wc pads its count with spaces, which would land in the row: arithmetic expansion drops them.
    bytes=$(printf '%s\\n' "$notice" | wc -c) || exit 1
    bytes=$((bytes))
    [ "$bytes" -gt ${ROW_MAX_BYTES} ] || break
    if [ "$truncated" = false ]; then
      detail=$(printf '{"truncated":true,"bytes":%s}' "$bytes"); truncated=true
    else
      [ -n "$msg" ] || fail "$dir/$into" 'cap row metadata exceeds ${ROW_MAX_BYTES} bytes'
      msg=\${msg%?}
    fi
  done
  printf '%s\\n' "$notice" >> "$dir/$into"
}
while [ "$#" -gt 0 ]; do
  file=$1; row=$2; shift 2
  ts=\${row#*\\"ts\\":\\"}; ts=\${ts%%\\"*}
  header=\${row%?}; header=\${header%?}; header=\${header%%,\\"detail\\":*}
  case "$header" in *',"session":'*) session=',"session":'\${header##*,\\"session\\":};; *) session=;; esac
  path=$dir/$file
  lk_held
  if due "$file" && cap "$path"; then
    if [ "$file" != warnings.jsonl ] && [ "$file" != debug.jsonl ] && due warnings.jsonl && cap "$dir/warnings.jsonl"; then capped warnings.jsonl; fi
    capped "$file"
  fi
  printf '%s' "$row" >> "$path"
done
unlock`;

/** One append batch's identity: the writer's now in whole seconds and a random id; the lock's token carries both. */
export type AppendBatch = { epoch: number; id: string; over: readonly string[] };

/** The level file of each row, in order; a row of no known level throws. */
function levelFiles(rows: readonly string[]): string[] {
  return rows.map((row) => {
    const level: unknown = JSON.parse(row).level;
    const file = typeof level === 'string' && Object.prototype.hasOwnProperty.call(LEVEL_FILES, level) ? LEVEL_FILES[level as PluginLogLevel] : undefined;
    if (file === undefined) throw new Error(`plugin log invalid level: ${String(level)}`);
    return file;
  });
}

/** The append process for at most `APPEND_BATCH_ROWS` rows: `/bin/sh -c APPEND_SCRIPT plugin-log dir plugin version epoch batch over file row…`. */
export function appendArgv(dir: string, plugin: string, version: string, batch: AppendBatch, rows: readonly string[]): string[] {
  const files = levelFiles(rows);
  return ['/bin/sh', '-c', APPEND_SCRIPT, 'plugin-log', dir, plugin, version, String(batch.epoch), batch.id, batch.over.join(' '), ...rows.flatMap((row, at) => [files[at]!, row])];
}

/** The writer's working directory: `/` for an absolute log directory, so a removed session directory never fails the spawn; a relative one keeps the session's. */
export function pluginLogCwd(dir: string): string | undefined {
  return dir.startsWith('/') ? '/' : undefined;
}

/** A failed batch goes back to the front of `pending`, order kept; past the hold the oldest go. Returns how many went. */
export function requeueRows(pending: string[], rows: readonly string[], hold: number = PLUGIN_LOG_HOLD_ROWS): number {
  pending.unshift(...rows);
  const dropped = Math.max(0, pending.length - hold);
  if (dropped > 0) pending.splice(0, dropped);
  return dropped;
}

/**
 * What a flush needs from the host, each bound by the caller to `$`: `run` is `$.process.run` with `cwd` when given
 * (and the caller's timeout), `read` is `$.fs.read` as text, `stat` is `$.fs.stat`. A rejection is a failure.
 */
export type PluginLogIo = {
  run(argv: string[], cwd: string | undefined): Promise<{ exitCode: number; stdout: string; stderr: string }>;
  read(path: string): Promise<string>;
  stat(path: string): Promise<{ size: number }>;
};

/** A `$.process.run` its abandoned hook dispatch aborted, or its timeout killed: the batch may have been written, nothing to show.
 * shortcut: Claude Code says so only in the message, "$.process.run(/bin/sh) aborted[: still running after {N}ms]"; match a typed abort once it has one. */
export const runAborted = (cause: string): boolean => /\$\.process\.run\([^)]*\) aborted(: still running after \d+ms)?$/.test(cause);

/** Consecutive failed flushes, aborts not counted, before the screen line. */
export const PLUGIN_LOG_SCREEN_STREAK = 3;

/**
 * `held`: rows queued after this flush; `lost`: rows the hold let go, reported by the flush that wrote their
 * `plugin-log-rows-dropped` row. `error` comes once per failing streak, at its first failure; `screen`, the one line the
 * caller shows, once per streak too: when rows were dropped, or at the `PLUGIN_LOG_SCREEN_STREAK`th failure in a row.
 */
export type FlushResult = { held: number; lost: number; error?: string; screen?: string };

/** The level files a batch writes that stat over the cap; warnings.jsonl too once any other but debug.jsonl is, since that cap row goes there. A failed stat is a file not over it. */
async function overCap(io: PluginLogIo, dir: string, files: readonly string[]): Promise<string[]> {
  const over = async (file: string) => { try { return (await io.stat(`${dir}/${file}`)).size > PLUGIN_LOG_CAP_BYTES; } catch { /* Missing or unreadable: the shell has nothing to rotate. */ return false; } };
  const names = [...new Set(files)];
  const found: string[] = [];
  for (const file of names) if (await over(file)) found.push(file);
  if (found.some((file) => file !== 'warnings.jsonl' && file !== 'debug.jsonl') && !names.includes('warnings.jsonl') && await over('warnings.jsonl')) found.push('warnings.jsonl');
  return found;
}

/**
 * Whether the lock, the copy a writer breaking it kept in `.lock.done`, or the released lock (`.lock.released`) reads this
 * batch's token followed by `done`: the run was killed after its batch was written. `.lock` is read first, since the
 * copy is written before the break.
 * shortcut: `.lock.done` and `.lock.released` are one slot each; a second writer killed at done and broken, or any
 * writer's release, before this batch's JS reads its slot overwrites it, and the batch is queued again. Upgrade to
 * per-batch files if duplicate rows show up.
 */
async function batchDone(io: PluginLogIo, dir: string, batch: AppendBatch): Promise<boolean> {
  const done = new RegExp(`^[0-9]+ ${batch.epoch} ${batch.id} done\\n?$`);
  for (const path of [`${dir}/.lock`, `${dir}/.lock.done`, `${dir}/.lock.released`]) {
    let text: string;
    try { text = await io.read(path); } catch { /* Absent: this one says nothing of the batch. */ continue; }
    if (done.test(text)) return true;
  }
  return false;
}

/** Each cache adapter's final flush stays within the session's short wall-clock budget. */
export const END_FLUSH_MS = 500;

export async function endFlush(work: Promise<unknown>, sleep: (ms: number, signal: AbortSignal) => Promise<void>, signal?: AbortSignal): Promise<string | undefined> {
  const text = (error: unknown) => error instanceof Error ? error.message : String(error);
  const done = work.then(() => undefined, (error: unknown) => `final flush failed: ${text(error)}`);
  if (signal?.aborted) return undefined;
  const stop = new AbortController();
  const bound = sleep(END_FLUSH_MS, signal === undefined ? stop.signal : AbortSignal.any([signal, stop.signal]))
    .then(() => undefined, (error: unknown) => stop.signal.aborted || signal?.aborted ? undefined : `bound wait failed: ${text(error)}`);
  try { return await Promise.race([done, bound]); }
  finally { stop.abort(); }
}

/**
 * Serialized append batches. A batch that fails goes back to the front of the queue whole, unless its run was aborted
 * and the lock shows it written; past the hold the oldest rows go, and the next write that succeeds carries a
 * `plugin-log-rows-dropped` error row counting them. A success re-arms the streak. With no directory, logging is off:
 * rows go nowhere, said once.
 */
export class PluginLogQueue {
  private rows: string[] = [];
  private writing: Promise<unknown> = Promise.resolve();
  private failing = false;
  private streak = 0;
  private shown = false;
  private lost = 0;
  private readonly dir: string | undefined;
  private readonly plugin: string;
  private readonly version: string;
  constructor(dir: string | undefined, plugin: string, version: string) { this.dir = dir; this.plugin = plugin; this.version = version; }
  add(row: string): void { this.rows.push(row); }
  get enabled(): boolean { return this.dir !== undefined; }
  get held(): number { return this.rows.length; }
  flush(io: PluginLogIo): Promise<FlushResult> {
    const pending = this.writing.then(async (): Promise<FlushResult> => {
      const dir = this.dir;
      if (dir === undefined) {
        const any = this.rows.splice(0).length > 0;
        const report = any && !this.failing;
        if (any) this.failing = true;
        return { held: 0, lost: 0, ...(report ? { error: 'no PLUGIN_LOG_DIR and no HOME', screen: `${this.plugin}: plugin log off: no PLUGIN_LOG_DIR and no HOME` } : {}) };
      }
      const rows = this.rows.splice(0);
      if (rows.length === 0) return { held: 0, lost: 0 };
      const lost = this.lost;
      if (lost > 0) {
        this.lost = 0;
        rows.unshift(levelRow({ plugin: this.plugin, version: this.version, level: 'error', event: 'plugin-log-rows-dropped', msg: `${lost} unwritten ${lost === 1 ? 'row was' : 'rows were'} dropped past the ${PLUGIN_LOG_HOLD_ROWS}-row hold`, where: 'src/plugin-log.ts#PluginLogQueue', detail: { rows: lost } }, Date.parse(JSON.parse(rows[0]!).ts)));
      }
      let written = 0;
      let cause: string | undefined;
      let aborted = false;
      for (let at = 0; at < rows.length; at += APPEND_BATCH_ROWS) {
        const chunk = rows.slice(at, at + APPEND_BATCH_ROWS);
        let batch: AppendBatch | undefined;
        try {
          batch = { epoch: Math.floor(Date.now() / 1000), id: Math.random().toString(36).slice(2, 10) || '0', over: [] };
          batch.over = await overCap(io, dir, levelFiles(chunk));
          const out = await io.run(appendArgv(dir, this.plugin, this.version, batch, chunk), pluginLogCwd(dir));
          if (out.exitCode !== 0) cause = out.stderr.split('\n')[0]?.trim() || `exit ${out.exitCode}`;
        } catch (error) { cause = error instanceof Error ? error.message : String(error); }
        if (cause === undefined) { written += chunk.length; this.failing = false; this.streak = 0; this.shown = false; continue; }
        aborted = runAborted(cause);
        // Killed after its append: the lock or one of its slots reads `{token} done`, so the batch is on disk, not queued again,
        // and it re-arms the streak as a success does.
        if (aborted && batch !== undefined && await batchDone(io, dir, batch)) { written += chunk.length; this.failing = false; this.streak = 0; this.shown = false; }
        break;
      }
      if (cause === undefined) return { held: this.rows.length, lost };
      // Unwritten, the count goes back to the counter, never into the queue as a row the hold could drop.
      if (written === 0 && lost > 0) { rows.shift(); this.lost += lost; }
      const dropped = requeueRows(this.rows, rows.slice(written), PLUGIN_LOG_HOLD_ROWS);
      this.lost += dropped;
      const held = this.rows.length;
      const report = !aborted && !this.failing;
      if (!aborted) { this.failing = true; this.streak += 1; }
      const show = !this.shown && (dropped > 0 || this.streak >= PLUGIN_LOG_SCREEN_STREAK);
      if (show) this.shown = true;
      const screen = dropped > 0
        ? `${this.plugin}: plugin log ${dir} failed: ${cause}; ${dropped} unwritten ${dropped === 1 ? 'row was' : 'rows were'} dropped past the ${PLUGIN_LOG_HOLD_ROWS}-row hold, ${held} kept for the next write`
        : `${this.plugin}: plugin log ${dir} failed ${this.streak} times in a row: ${cause}; ${held} ${held === 1 ? 'row is' : 'rows are'} kept for the next write`;
      return { held, lost: written > 0 ? lost : 0, ...(report ? { error: cause } : {}), ...(show ? { screen } : {}) };
    });
    this.writing = pending;
    return pending;
  }
}
