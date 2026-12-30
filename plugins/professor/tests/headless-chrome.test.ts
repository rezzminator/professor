import { execFileSync, spawn, type ChildProcessWithoutNullStreams } from 'node:child_process';
import { createHash } from 'node:crypto';
import { chmodSync, cpSync, existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, realpathSync, rmSync, symlinkSync, writeFileSync } from 'node:fs';
import { createServer } from 'node:http';
import type { AddressInfo } from 'node:net';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { deflateRawSync } from 'node:zlib';
import { afterEach, describe as suite, expect, it } from 'vitest';

// The headless-chrome tool server run as a chat runs it, on a fake npm server and a fake browser: a copy of its files in
// a home of its own, so every process of a test names that home in its arguments.
const PLUGIN_ROOT = resolve(__dirname, '../plugins/professor');
const PLATFORM = ({ 'darwin-arm64': 'mac-arm64', 'darwin-x64': 'mac-x64', 'linux-x64': 'linux64', 'linux-arm64': 'linux-arm64' } as Record<string, string>)[`${process.platform}-${process.arch}`]!;
const VERSION = '9.9.9.9';
const TOOLS = '{"tools":[{"name":"zeta","description":"naïve ✓ \\"quoted\\""},{"name":"alpha"}]}';
const ANSWERS = [
  'server/discover\t"error":{"code":-32601,"message":"Method not found"}',
  'initialize\t"result":{"protocolVersion":"newest"}',
  'initialize 2025-06-18\t"result":{"protocolVersion":"2025-06-18"}',
  `tools/list\t"result":${TOOLS}`,
].map((line) => `${line}\n`).join('');

// `mode` in the home: stubborn (server and browser end for nothing but SIGKILL), crash, hang, refuse
const FAKE_SERVER = `
import { spawn } from 'node:child_process';
import { appendFileSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { createInterface } from 'node:readline';
const home = process.env.HOME, arg = (name) => process.argv[process.argv.indexOf(name) + 1];
const mode = (() => { try { return readFileSync(home + '/mode', 'utf8'); } catch { return ''; } })();
const profile = arg('--userDataDir');
mkdirSync(profile + '/deep', { recursive: true });
writeFileSync(profile + '/deep/state', 'x');
writeFileSync(process.env.TMPDIR + '/shot.png', 'x');
// as the browser is: in a group of its own, ending when its pipe to the server closes
const browser = spawn(arg('--executablePath'), ['--user-data-dir=' + profile, ...(mode === 'stubborn' ? ['--stubborn'] : [])], { stdio: ['pipe', 'ignore', 'ignore'], detached: true });
if (mode === 'stubborn') { process.on('SIGTERM', () => {}); setTimeout(() => {}, 120_000); }
appendFileSync(home + '/launches', JSON.stringify({ pid: process.pid, browser: browser.pid, argv: process.argv.slice(2), settings: Object.keys(process.env).filter((n) => n.startsWith('CHROME_DEVTOOLS_MCP_')).sort() }) + '\\n');
if (mode === 'crash') process.exit(3);
const say = (m) => process.stdout.write(JSON.stringify({ jsonrpc: '2.0', ...m }) + '\\n');
createInterface({ input: process.stdin }).on('line', (line) => {
  appendFileSync(home + '/heard.' + process.pid, line + '\\n');
  if (mode === 'hang') return;
  const { id, method, params } = JSON.parse(line);
  if (method === 'initialize' && mode === 'refuse') return say({ id, error: { code: 1, message: 'no' } });
  if (method === 'initialize') { say({ method: 'notifications/message', params: { data: 'early' } }); setTimeout(() => say({ id, result: {} }), 50); }
  if (method === 'tools/call' && params.name === 'exit') process.exit(params.arguments.code);
  if (method === 'tools/call') say({ id, result: { heard: line.length, content: 'x'.repeat(params.arguments?.size ?? 1) } });
});
`;
const FAKE_NPX = `#!/bin/sh
echo "$*" >> "$HOME/npx-runs"
[ -f "$HOME/npx-fails" ] && { echo "npm error offline" >&2; exit 1; }
echo "$HOME/fake-server.mjs"
`;
const FAKE_BROWSER = `#!/bin/sh
case "$*" in
  *--dump-dom*) [ -f "$HOME/browser-fails" ] && { cat "$HOME/browser-fails" >&2; exit 1; }; echo "<html></html>"; exit 0 ;;
  *--stubborn*) trap "" TERM HUP; n=0; while [ $n -lt 600 ]; do sleep 0.2; n=$((n + 1)); done ;;
  *) read -r x ;;
esac
`;

/** A zip archive, its files deflated; `!` before a name stores the file as it is. */
function zip(files: Record<string, string>): Buffer {
  const parts: Buffer[] = []; const directory: Buffer[] = [];
  let at = 0;
  for (const [key, text] of Object.entries(files)) {
    const stored = key.startsWith('!');
    const name = Buffer.from(stored ? key.slice(1) : key);
    const data = stored ? Buffer.from(text) : deflateRawSync(text);
    const local = Buffer.alloc(30);
    local.writeUInt32LE(0x04034b50); local.writeUInt16LE(stored ? 0 : 8, 8); local.writeUInt32LE(data.length, 18); local.writeUInt16LE(name.length, 26);
    const entry = Buffer.alloc(46);
    entry.writeUInt32LE(0x02014b50); entry.writeUInt16LE(stored ? 0 : 8, 10); entry.writeUInt32LE(data.length, 20); entry.writeUInt16LE(name.length, 28);
    entry.writeUInt32LE((name.toString().endsWith('chrome-headless-shell') ? 0o100755 : 0o100644) * 65536, 38); entry.writeUInt32LE(at, 42);
    parts.push(local, name, data); directory.push(entry, name);
    at += 30 + name.length + data.length;
  }
  const end = Buffer.alloc(22);
  const listing = Buffer.concat(directory);
  end.writeUInt32LE(0x06054b50); end.writeUInt16LE(Object.keys(files).length, 10); end.writeUInt32LE(listing.length, 12); end.writeUInt32LE(at, 16);
  return Buffer.concat([...parts, listing, end]);
}
const FOLDER = `chrome-headless-shell-${PLATFORM}`;
const BROWSER_ZIP = zip({ [`${FOLDER}/chrome-headless-shell`]: FAKE_BROWSER, [`!${FOLDER}/locales/en.pak`]: 'words' });
const sha256 = (data: Buffer | string) => createHash('sha256').update(data).digest('hex');

async function until<T>(what: string, look: () => T | undefined | false, ms = 60_000): Promise<T> {
  for (const end = Date.now() + ms; Date.now() < end; await new Promise((r) => setTimeout(r, 25))) { const got = look(); if (got) return got; }
  throw new Error(`timed out waiting for ${what}`);
}
const lines = (path: string): string[] => existsSync(path) ? readFileSync(path, 'utf8').split('\n').filter((line) => line !== '') : [];
const names = (dir: string): string[] => existsSync(dir) ? readdirSync(dir).sort() : [];

type Message = { id?: unknown; method?: string; result?: Record<string, unknown>; error?: { code: number; message: string } };
type Launch = { pid: number; browser: number; argv: string[]; settings: string[] };
const cleanups: (() => void | Promise<void>)[] = [];
afterEach(async () => { for (const cleanup of cleanups.splice(0).reverse()) await cleanup(); });

async function newHome() {
  const home = realpathSync(mkdtempSync(join(tmpdir(), 'headless chrome+')));
  const plugin = join(home, 'plugin'); const bin = join(home, 'bin'); const cache = join(home, '.cache/professor/headless-chrome');
  const running = () => execFileSync('ps', ['-axww', '-o', 'pid=,args='], { encoding: 'utf8', maxBuffer: 1 << 26 }).split('\n').filter((line) => line.includes(home)).map((line) => line.trim());
  cleanups.push(async () => {
    let quiet = 0; // looks in a row that found nothing: one alone can fall between two of its processes
    await until('the end of what the test started', () => {
      const pids = running().map((line) => Number.parseInt(line, 10));
      for (const pid of pids) try { process.kill(pid, 'SIGKILL'); } catch { /* gone */ }
      quiet = pids.length === 0 ? quiet + 1 : 0;
      return quiet === 4;
    });
    rmSync(home, { recursive: true, force: true, maxRetries: 10, retryDelay: 100 });
  });
  for (const part of ['libexec', 'headless-chrome', 'src']) cpSync(join(PLUGIN_ROOT, part), join(plugin, part), { recursive: true });
  const pin = (version: string, sum: string | undefined = sha256(BROWSER_ZIP)) => writeFileSync(join(plugin, 'headless-chrome/pins.json'), JSON.stringify({ server: 'chrome-devtools-mcp@0.0.1', browser: { version, sha256: sum === '' ? {} : { [PLATFORM]: sum } } }));
  pin(VERSION);
  writeFileSync(join(plugin, 'headless-chrome/answers.txt'), ANSWERS);
  mkdirSync(bin);
  symlinkSync(process.execPath, join(bin, 'node'));
  writeFileSync(join(home, 'fake-server.mjs'), FAKE_SERVER);
  writeFileSync(join(bin, 'npx'), FAKE_NPX, { mode: 0o755 });

  const site = { status: 200, body: BROWSER_ZIP, asked: [] as string[], together: 1 };
  const server = createServer((request, response) => {
    site.asked.push(request.url!);
    void until('the other download', () => site.asked.length >= site.together).catch(() => { /* its test wanted none */ }).finally(() => { response.statusCode = site.status; response.end(site.body); });
  });
  await new Promise<void>((ok) => { server.listen(0, '127.0.0.1', ok); });
  cleanups.push(() => { server.closeAllConnections(); server.close(); });

  const rows = (level: string) => lines(join(home, '.local/state/professor/logs', `${level}.jsonl`)).map((line) => JSON.parse(line) as { event: string; msg: string; detail: Record<string, unknown> });
  const chat = (env: Record<string, string> = {}) => {
    const { XDG_CACHE_HOME: _cache, PLUGIN_LOG_DIR: _logs, ...own } = process.env;
    const process_: ChildProcessWithoutNullStreams = spawn(join(plugin, 'libexec/headless-chrome'), [], { stdio: 'pipe', env: { ...own, HOME: home, PATH: `${bin}:/usr/bin:/bin`, HEADLESS_CHROME_DOWNLOADS: `http://127.0.0.1:${(server.address() as AddressInfo).port}`, ...env } });
    const got: Message[] = []; let rest = ''; let stderr = '';
    process_.stdout.setEncoding('utf8').on('data', (data: string) => { const all = (rest + data).split('\n'); rest = all.pop()!; got.push(...all.map((line) => JSON.parse(line) as Message)); });
    process_.stderr.setEncoding('utf8').on('data', (data: string) => { stderr += data; });
    process_.stdin.on('error', () => { /* it ended first */ });
    const ended = new Promise<number | string | null>((ok) => { process_.on('exit', (code, signal) => ok(signal ?? code)); });
    const send = (...messages: (object | string)[]) => process_.stdin.write(messages.map((m) => `${typeof m === 'string' ? m : JSON.stringify({ jsonrpc: '2.0', ...m })}\n`).join(''));
    const reply = (id: unknown) => until(`a reply to ${JSON.stringify(id)}; stderr: ${stderr}`, () => got.find((m) => m.id === id && !m.method));
    const call = (id: unknown, name = 'open', args: object = {}) => { send({ id, method: 'tools/call', params: { name, arguments: args } }); return reply(id); };
    return { process: process_, got, ended, send, reply, call, stderr: () => stderr };
  };
  return {
    home, cache, bin, site, pin, chat, rows, running,
    runs: () => names(join(cache, 'runs')), versions: () => names(join(cache, 'browser')).filter((name) => !name.endsWith('.lock')),
    launches: () => lines(join(home, 'launches')).map((line) => JSON.parse(line) as Launch),
    npxRuns: () => lines(join(home, 'npx-runs')),
    heard: (pid: number) => lines(join(home, `heard.${pid}`)).map((line) => (JSON.parse(line) as Message).method),
    set: (name: string, text: string) => writeFileSync(join(home, name), text),
    unset: (name: string) => rmSync(join(home, name)),
  };
}
type Home = Awaited<ReturnType<typeof newHome>>;
const alive = (pid: number) => { try { process.kill(pid, 0); return true; } catch { return false; } };
const allGone = async (h: Home) => {
  await until(`no process left of ${h.running().length}`, () => h.running().length === 0);
  expect(h.runs()).toEqual([]);
};
const INIT = { id: 0, method: 'initialize', params: { protocolVersion: '2025-06-18', capabilities: {} } };

suite('libexec/headless-chrome', () => {
  it('answers a chat that never browses by itself: no download, no second process, no folder', async () => {
    const h = await newHome();
    const chat = h.chat();
    chat.send({ id: 'probe', method: 'server/discover' }, INIT, { method: 'notifications/initialized' }, '', 'no json', { id: 7, result: {} }, { id: 1, method: 'ping' }, { id: '2', method: 'tools/list' });
    await chat.reply('2');
    expect(chat.got).toEqual([
      { jsonrpc: '2.0', id: 'probe', error: { code: -32601, message: 'Method not found' } },
      { jsonrpc: '2.0', id: 0, result: { protocolVersion: '2025-06-18' } },
      { jsonrpc: '2.0', id: 1, result: {} },
      { jsonrpc: '2.0', id: '2', result: JSON.parse(TOOLS) },
    ]);
    chat.send({ ...INIT, id: 3, params: { protocolVersion: '1999-01-01' } });
    expect((await chat.reply(3)).result).toEqual({ protocolVersion: 'newest' });
    expect(chat.stderr()).toBe('headless-chrome: dropped a line that is no JSON-RPC message\n');
    expect(h.running()).toHaveLength(1);
    expect(h.running()[0]).toContain('perl');
    chat.process.stdin.end();
    expect(await chat.ended).toBe(0);
    expect([h.site.asked, h.npxRuns(), h.launches(), existsSync(h.cache)]).toEqual([[], [], [], false]);
  });

  it('ships the answers of the server version it pins', async () => {
    const h = await newHome();
    for (const file of ['pins.json', 'answers.txt']) cpSync(join(PLUGIN_ROOT, 'headless-chrome', file), join(h.home, 'plugin/headless-chrome', file));
    const { server } = JSON.parse(readFileSync(join(PLUGIN_ROOT, 'headless-chrome/pins.json'), 'utf8')) as { server: string };
    const chat = h.chat();
    chat.send(INIT, { id: 1, method: 'tools/list' });
    const { result } = await chat.reply(0);
    expect(result!.protocolVersion).toBe('2025-06-18');
    expect(`chrome-devtools-mcp@${(result!.serverInfo as { version: string }).version}`).toBe(server);
    const tools = ((await chat.reply(1)).result!.tools as { name: string }[]).map((tool) => tool.name);
    for (const name of ['new_page', 'take_snapshot', 'take_screenshot', 'evaluate_script', 'click']) expect(tools).toContain(name);
  });

  it('starts the pinned server on the pinned browser at the first call and passes everything on in order', async () => {
    const h = await newHome();
    const chat = h.chat({ CHROME_DEVTOOLS_MCP_BROWSER_URL: 'http://127.0.0.1:9222' });
    chat.send(INIT, { method: 'notifications/initialized' }, { id: 1, method: 'tools/call', params: { name: 'open' } }, { id: 2, method: 'tools/list' }, { method: 'notifications/cancelled' });
    expect((await chat.reply(1)).result).toEqual({ heard: 71, content: 'x' });
    // a message past every buffer on the way, both ways
    const large = await chat.call(3, 'large', { size: 300_000, text: 'é'.repeat(100_000) });
    expect([(large.result!.content as string).length, large.result!.heard]).toEqual([300_000, 100_110]);
    expect(chat.got.filter((m) => m.id === 0)).toHaveLength(1);
    expect(chat.got.filter((m) => m.method)).toHaveLength(1);
    const [launch] = h.launches();
    expect(h.heard(launch!.pid)).toEqual(['initialize', 'notifications/initialized', 'tools/call', 'tools/list', 'notifications/cancelled', 'tools/call']);
    const run = h.runs().find((name) => !name.endsWith('.lock'))!;
    expect(launch!.argv).toEqual(['--headless', '--no-usage-statistics', '--no-performance-crux', '--chromeArg=--enable-gpu',
      '--executablePath', `${h.cache}/browser/9.9.9.9/chrome-headless-shell`, '--userDataDir', `${h.cache}/runs/${run}/profile`]);
    expect(launch!.settings).toEqual(['CHROME_DEVTOOLS_MCP_NO_CONFIG_DISCOVERY', 'CHROME_DEVTOOLS_MCP_NO_UPDATE_CHECKS']);
    expect(h.npxRuns()).toEqual(['-y -p chrome-devtools-mcp@0.0.1 -c command -v chrome-devtools-mcp']);
    expect(readFileSync(join(h.cache, 'browser/9.9.9.9/locales/en.pak'), 'utf8')).toBe('words');
    // the next chat finds the browser there
    const next = h.chat();
    next.send(INIT);
    await next.call(1);
    expect(h.site.asked).toEqual([`/9.9.9.9/${PLATFORM}/chrome-headless-shell-${PLATFORM}.zip`]);
    expect(h.rows('info').map(({ event, detail }) => [event, detail.outcome, detail.cause])).toEqual([
      ['headless-chrome-installed', 'done', 'not-installed'], ['headless-chrome-started', 'done', 'browser-call'], ['headless-chrome-started', 'done', 'browser-call']]);
  });

  const ends: { how: string; mode?: string; end: (chat: ReturnType<Home['chat']>, launch: Launch) => void; exit: number | string; cause?: string; killed?: number }[] = [
    { how: 'stdin closed', end: (chat) => { chat.process.stdin.end(); }, exit: 0 },
    { how: 'SIGTERM', end: (chat) => { chat.process.kill('SIGTERM'); }, exit: 'SIGTERM' },
    { how: 'SIGHUP', end: (chat) => { chat.process.kill('SIGHUP'); }, exit: 'SIGHUP' },
    { how: 'SIGKILL', end: (chat) => { chat.process.kill('SIGKILL'); }, exit: 'SIGKILL' },
    { how: 'SIGKILL, with a deaf server', mode: 'stubborn', end: (chat) => { chat.process.kill('SIGKILL'); }, exit: 'SIGKILL', killed: 1 },
    { how: 'the browser crashed, then stdin closed', end: (chat, launch) => { process.kill(launch.browser, 'SIGKILL'); chat.process.stdin.end(); }, exit: 0 },
    { how: 'the server ended itself', end: (chat) => { chat.send({ id: 9, method: 'tools/call', params: { name: 'exit', arguments: { code: 7 } } }); }, exit: 7, cause: 'browser-server-ended' },
    { how: 'the server was killed', end: (_, launch) => { process.kill(launch.pid, 'SIGKILL'); }, exit: 1, cause: 'browser-server-ended' },
  ];
  it.each(ends)('leaves no process and no folder: $how', async ({ mode, end, exit, cause, killed }) => {
    const h = await newHome();
    if (mode) h.set('mode', mode);
    const chat = h.chat();
    chat.send(INIT);
    await chat.call(1);
    const [launch] = h.launches();
    const run = h.runs().find((name) => !name.endsWith('.lock'))!;
    expect([alive(launch!.pid), alive(launch!.browser), existsSync(join(h.cache, 'runs', run, 'profile/deep/state')), existsSync(join(h.cache, 'runs', run, 'tmp/shot.png'))]).toEqual([true, true, true, true]);
    end(chat, launch!);
    expect(await chat.ended).toBe(exit);
    await allGone(h);
    // the guard becomes the process that logs, which no longer counts as one of the run's
    await until('the row of the end', () => h.rows('info').at(-1)?.event === 'headless-chrome-ended');
    const row = h.rows('info').at(-1)!;
    expect([row.event, row.detail.outcome, row.detail.cause, row.detail.run]).toEqual(['headless-chrome-ended', 'done', cause ?? 'chat-ended', run]);
    if (killed !== undefined) expect(row.detail.killed).toBeGreaterThanOrEqual(killed);
    expect(h.versions()).toEqual(['9.9.9.9']);
  });

  it('leaves nothing of a start its chat did not live to see', async () => {
    const h = await newHome();
    h.site.together = 2; // the download waits for one that never comes
    const chat = h.chat();
    chat.send(INIT, { id: 1, method: 'tools/call', params: { name: 'open' } });
    await until('the download', () => h.site.asked.length === 1);
    expect(h.runs()).toHaveLength(2);
    chat.process.kill('SIGKILL');
    await allGone(h);
    expect([h.launches(), h.versions()]).toEqual([[], []]);
  });

  it('sweeps at the next start what a killed guard left, and no live chat\'s', async () => {
    const h = await newHome();
    const living = h.chat();
    living.send(INIT);
    await living.call(1);
    const kept = h.runs();
    h.set('mode', 'stubborn');
    const dead = h.chat();
    dead.send(INIT);
    await dead.call(1);
    const launch = h.launches()[1]!;
    const left = h.runs().filter((name) => !kept.includes(name));
    const guard = execFileSync('ps', ['-axww', '-o', 'pid=,ppid=,args='], { encoding: 'utf8' }).split('\n').map((line) => line.trim().split(/\s+/)).filter(([, parent, ...command]) => parent === String(dead.process.pid) && command.join(' ').includes('perl'));
    expect(guard).toHaveLength(1);
    process.kill(Number(guard[0]![0]), 'SIGKILL');
    dead.process.kill('SIGKILL');
    await dead.ended;
    expect([alive(launch.pid), alive(launch.browser), h.runs().length]).toEqual([true, true, 4]);
    const next = h.chat();
    await until('the sweep', () => h.rows('info').some((row) => row.event === 'headless-chrome-swept'));
    expect([alive(launch.pid), alive(launch.browser), h.runs()]).toEqual([false, false, kept]);
    expect(left).toHaveLength(2);
    expect(h.rows('info').at(-1)!.detail).toEqual({ outcome: 'done', cause: 'dead-leftovers', runs: 1, versions: 0, failed: 0 });
    expect((await living.call(2)).result).toMatchObject({ content: 'x' });
    next.send({ id: 1, method: 'ping' });
    await next.reply(1);
  });

  it('keeps a run it cannot look for processes in, for a later sweep', async () => {
    const h = await newHome();
    h.set('bin/ps', '#!/bin/sh\n[ -f "$HOME/ps-fails" ] && exit 1\nexec /bin/ps "$@"\n');
    chmodSync(join(h.bin, 'ps'), 0o755);
    const chat = h.chat();
    chat.send(INIT);
    await chat.call(1);
    const run = h.runs();
    h.set('ps-fails', '');
    chat.process.stdin.end();
    await chat.ended;
    const failed = () => h.rows('warnings').filter((row) => row.event === 'headless-chrome-clean-failed');
    await until('the failed clean-up', () => failed().length === 1);
    expect(h.runs()).toEqual(run);
    h.chat(); // its sweep cannot look either
    await until('the failed sweep', () => failed().length === 2);
    expect([h.runs(), failed()[1]!.detail.failed]).toEqual([run, 1]);
    h.unset('ps-fails');
    h.chat();
    await until('the sweep', () => h.rows('info').some((row) => row.event === 'headless-chrome-swept'));
    expect(h.runs()).toEqual([]);
  });

  it('removes an older browser version once no chat runs on it, never one in use or a newer one', async () => {
    const h = await newHome();
    const old = h.chat();
    old.send(INIT);
    await old.call(1);
    h.pin('9.9.10.1');
    const updated = h.chat();
    updated.send(INIT);
    await updated.call(1);
    updated.process.stdin.end();
    await updated.ended;
    await until('the ended row', () => h.rows('info').some((row) => row.event === 'headless-chrome-ended'));
    expect(h.versions()).toEqual(['9.9.10.1', '9.9.9.9']); // the old chat is on the one
    old.process.stdin.end();
    await old.ended;
    await allGone(h);
    expect(h.versions()).toEqual(['9.9.10.1', '9.9.9.9']); // the old chat's own guard takes neither its version nor a newer one
    h.chat();
    await until('the sweep', () => h.rows('info').some((row) => row.event === 'headless-chrome-swept'));
    expect(names(join(h.cache, 'browser'))).toEqual(['9.9.10.1', '9.9.10.1.lock']);
    expect(h.rows('info').at(-1)!.detail).toMatchObject({ versions: 1, runs: 0, failed: 0 });
  });

  it('gives two chats that download at once one whole browser', async () => {
    const h = await newHome();
    h.site.together = 2;
    const chats = [h.chat(), h.chat()];
    for (const chat of chats) chat.send(INIT);
    for (const reply of await Promise.all(chats.map((chat) => chat.call(1)))) expect(reply.result).toMatchObject({ content: 'x' });
    expect([h.site.asked.length, h.versions(), names(join(h.cache, 'browser/9.9.9.9'))]).toEqual([2, ['9.9.9.9'], ['chrome-headless-shell', 'locales']]);
  });

  const URL_ = `/9.9.9.9/${PLATFORM}/chrome-headless-shell-${PLATFORM}.zip`;
  const escape = zip({ '../../outside': 'x' });
  const failures: { what: string; break: (h: Home) => void; mend: (h: Home) => void; env?: Record<string, string>; says: RegExp; cause?: string }[] = [
    { what: 'npx fails', break: (h) => h.set('npx-fails', ''), mend: (h) => h.unset('npx-fails'), says: /^headless-chrome: npx could not install chrome-devtools-mcp@0\.0\.1: npm error offline$/, cause: 'server-install-failed' },
    { what: 'the download is refused', break: (h) => { h.site.status = 404; }, mend: (h) => { h.site.status = 200; }, says: new RegExp(`^headless-chrome: could not download chrome-headless-shell 9\\.9\\.9\\.9 from http://127\\.0\\.0\\.1:\\d+${URL_}: HTTP 404$`), cause: 'download-failed' },
    { what: 'the download is another file', break: (h) => { h.site.body = Buffer.from('other'); }, mend: (h) => { h.site.body = BROWSER_ZIP; }, says: new RegExp(`is not the pinned chrome-headless-shell 9\\.9\\.9\\.9: sha256 ${sha256('other')}, not ${sha256(BROWSER_ZIP)}$`), cause: 'download-bad' },
    { what: 'the pinned file is no archive', break: (h) => { h.site.body = Buffer.from('other'); h.pin(VERSION, sha256('other')); }, mend: (h) => { h.site.body = BROWSER_ZIP; h.pin(VERSION); }, says: /^headless-chrome: the downloaded browser is no zip archive$/, cause: 'download-bad' },
    { what: 'the archive names a file outside its folder', break: (h) => { h.site.body = escape; h.pin(VERSION, sha256(escape)); }, mend: (h) => { h.site.body = BROWSER_ZIP; h.pin(VERSION); }, says: /^headless-chrome: the downloaded browser names a file outside its folder: \.\.\/\.\.\/outside$/, cause: 'download-bad' },
    { what: 'this system has no build', break: (h) => h.pin(VERSION, ''), mend: (h) => h.pin(VERSION), says: new RegExp(`^headless-chrome: chrome-headless-shell 9\\.9\\.9\\.9 has no build for ${process.platform}-${process.arch}`), cause: 'no-build' },
    { what: 'the server crashes', break: (h) => h.set('mode', 'crash'), mend: (h) => h.unset('mode'), says: /^headless-chrome: the browser tool server ended before it answered/, cause: 'server-ended' },
    { what: 'the server refuses the chat', break: (h) => h.set('mode', 'refuse'), mend: (h) => h.unset('mode'), says: /^headless-chrome: the browser tool server refused to start: .*"no"/, cause: 'server-refused' },
    { what: 'the server never answers', break: (h) => h.set('mode', 'hang'), mend: (h) => h.unset('mode'), env: { HEADLESS_CHROME_START_S: '3' }, says: /^headless-chrome: the browser tool server did not answer within 3 s$/, cause: 'server-timeout' },
    { what: 'there is no node', break: (h) => rmSync(join(h.bin, 'node')), mend: (h) => symlinkSync(process.execPath, join(h.bin, 'node')), env: { PATH: '' }, says: /^headless-chrome: cannot start node, which this tool server needs on PATH: No such file or directory$/ },
  ];
  it.each(failures)('says why to every waiting call and tries again at the next: $what', async ({ break: breakIt, mend, env, says, cause }) => {
    const h = await newHome();
    breakIt(h);
    if (env?.PATH === '') { symlinkSync(existsSync('/bin/ps') ? '/bin/ps' : '/usr/bin/ps', join(h.bin, 'ps')); env = { PATH: h.bin }; }
    const chat = h.chat(env);
    chat.send(INIT, { id: 1, method: 'tools/call', params: { name: 'open' } }, { id: 2, method: 'ping' }, { id: 3, method: 'tools/call', params: { name: 'open' } });
    for (const id of [1, 3]) {
      const { error } = await chat.reply(id);
      expect(error!.code).toBe(-32000);
      expect(error!.message.trim()).toMatch(says);
    }
    expect((await chat.reply(2)).result).toEqual({});
    await until('the failed run\'s end', () => h.runs().length === 0);
    if (cause) {
      const row = await until('the error row', () => h.rows('errors').find((r) => r.event === 'headless-chrome-start-failed'));
      expect([row.detail.outcome, row.detail.cause]).toEqual(['failed', cause]);
    }
    mend(h);
    // a chat keeps the pins and the time limit it started with, so mending those is for the next one
    const next = ['no-build', 'download-bad', 'server-timeout'].includes(cause ?? '') ? h.chat() : chat;
    if (next !== chat) next.send(INIT);
    if (!cause) { rmSync(join(h.bin, 'npx')); writeFileSync(join(h.bin, 'npx'), FAKE_NPX.replace('#!/bin/sh', '#!/bin/sh\nPATH=/usr/bin:/bin'), { mode: 0o755 }); }
    expect((await next.call(4)).result).toMatchObject({ content: 'x' });
    expect(existsSync(join(h.cache, 'outside'))).toBe(false);
    next.process.stdin.end();
    chat.process.stdin.end();
    await allGone(h);
  });

  // Linux alone starts the browser once before the server does; as root the answer is another one.
  it.skipIf(process.platform !== 'linux' || process.getuid?.() === 0).each([
    { stderr: 'FATAL: No usable sandbox!', says: /cannot make its sandbox: .*apparmor_parser/, cause: 'no-sandbox' },
    { stderr: 'something else', says: /does not start: something else$/, cause: 'browser-broken' },
  ])('says what keeps the browser from starting on Linux: $cause', async ({ stderr, says, cause }) => {
    const h = await newHome();
    h.set('browser-fails', stderr);
    const chat = h.chat();
    chat.send(INIT);
    expect((await chat.call(1)).error!.message).toMatch(says);
    expect((await until('the error row', () => h.rows('errors')[0])).detail.cause).toBe(cause);
    expect(h.launches()).toEqual([]);
  });
});
