#!/usr/bin/env node
// The node half of the headless-chrome tool server; libexec/headless-chrome is the half a chat holds and says how the
// two work together. Each step is one short process:
//   serve {run folder} {pins}             become the pinned chrome-devtools-mcp on the pinned chrome-headless-shell,
//                                         downloading what is missing; a failure is one {"failure"} line
//   log {level} {event} {msg} {detail}    one row in the plugin's log
//   answers                               ask the pinned server what the front answers for it; a maintainer writes
//                                         answers.txt with it after changing pins.json or SERVER_FLAGS:
//                                         node steps.ts answers > answers.new && mv answers.new answers.txt
// The browser is only ever the pinned build: no installed browser, no --no-sandbox, no setting from outside.

import { execFile, spawn, spawnSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { createWriteStream, existsSync, mkdirSync, readFileSync, realpathSync, renameSync, rmSync, statSync, writeFileSync } from 'node:fs';
import { readFile, stat } from 'node:fs/promises';
import { dirname, join, sep } from 'node:path';
import { createInterface } from 'node:readline';
import { Readable, Transform } from 'node:stream';
import { pipeline } from 'node:stream/promises';
import { inflateRawSync } from 'node:zlib';
import { levelRow, PluginLogQueue, pluginLogDir, type PluginLogIo, type PluginLogLevel } from '../src/plugin-log.ts';
import { VERSION } from '../src/version.ts';

type Pins = { server: string; browser: { version: string; sha256: Record<string, string> } };

const PLUGIN = 'professor';
const BROWSER = 'chrome-headless-shell';
const DOWNLOADS = process.env.HEADLESS_CHROME_DOWNLOADS || 'https://storage.googleapis.com/chrome-for-testing-public';
const SERVER_BIN = 'chrome-devtools-mcp';
// --enable-gpu: the shell has no WebGL without it
const SERVER_FLAGS = ['--headless', '--no-usage-statistics', '--no-performance-crux', '--chromeArg=--enable-gpu'];
const PLATFORMS: Record<string, string> = { 'darwin-arm64': 'mac-arm64', 'darwin-x64': 'mac-x64', 'linux-x64': 'linux64', 'linux-arm64': 'linux-arm64' };
const PROBE_MS = 60_000;

/** A failure with the words the chat gets and the code its log row carries. */
class Failure extends Error {
  readonly cause: string;
  constructor(cause: string, message: string) { super(message); this.cause = cause; }
}
const words = (error: unknown): string => error instanceof Error ? `${error.message}${error.cause instanceof Error ? `: ${error.cause.message}` : ''}` : String(error);
const tail = (text: string): string => text.trim().split('\n').slice(-5).join('\n');

/** One row in the plugin's log; a log that cannot be written says so on stderr and fails nothing. */
async function row(level: PluginLogLevel, event: string, msg: string, detail: Record<string, unknown>): Promise<void> {
  const io: PluginLogIo = {
    run: (argv, cwd) => new Promise((done) => {
      execFile(argv[0]!, argv.slice(1), { cwd, encoding: 'utf8', timeout: 15_000 }, (error, stdout, stderr) => done({ exitCode: error ? 1 : 0, stdout, stderr: stderr || (error ? error.message : '') }));
    }),
    read: (path) => readFile(path, 'utf8'),
    stat: (path) => stat(path),
  };
  const queue = new PluginLogQueue(pluginLogDir(process.env.PLUGIN_LOG_DIR, process.env.HOME, PLUGIN), PLUGIN, VERSION);
  queue.add(levelRow({ plugin: PLUGIN, version: VERSION, level, event, msg, where: 'headless-chrome/steps.ts', session: process.env.CLAUDE_CODE_SESSION_ID, detail }, Date.now()));
  const { error } = await queue.flush(io);
  if (error !== undefined) console.error(`headless-chrome: a log row was not written: ${error}`);
}

/** The settings this server runs with: its own only, so no config file or variable turns it to another browser. A pinned
 * version has no use for the update check, a process of its own that would outlive the chat. */
function serverEnv(extra: Record<string, string> = {}): NodeJS.ProcessEnv {
  const kept = Object.entries(process.env).filter(([name]) => !name.startsWith('CHROME_DEVTOOLS_MCP_'));
  return { ...Object.fromEntries(kept), CHROME_DEVTOOLS_MCP_NO_UPDATE_CHECKS: '1', CHROME_DEVTOOLS_MCP_NO_CONFIG_DISCOVERY: '1', ...extra };
}

/** The pinned server's entry file, installed by npx when missing. */
async function serverEntry(spec: string): Promise<string> {
  const entry = await new Promise<string>((ok, bad) => {
    execFile('npx', ['-y', '-p', spec, '-c', `command -v ${SERVER_BIN}`], { encoding: 'utf8', cwd: '/' }, (error, stdout, stderr) => {
      if (!error) return ok(stdout.trim().split('\n').at(-1) ?? '');
      bad(error.code === 'ENOENT' ? new Failure('no-npx', 'cannot start npx, which installs the browser tool server: not on PATH')
        : new Failure('server-install-failed', `npx could not install ${spec}: ${tail(stderr) || error.message}`));
    }).stdin?.end();
  });
  try { return realpathSync(entry); } catch { throw new Failure('server-install-failed', `npx named no ${spec}: ${entry || 'no path'}`); }
}

/** Unpack a zip of stored and deflated files, each with its own execute bit, under `into`. */
function unzip(zip: Buffer, into: string): void {
  const end = zip.lastIndexOf('PK\x05\x06', undefined, 'latin1');
  if (end < 0) throw new Failure('download-bad', 'the downloaded browser is no zip archive');
  let at = zip.readUInt32LE(end + 16);
  for (let left = zip.readUInt16LE(end + 10); left > 0; left -= 1) {
    const [method, packed, nameSize] = [zip.readUInt16LE(at + 10), zip.readUInt32LE(at + 20), zip.readUInt16LE(at + 28)];
    const name = zip.toString('utf8', at + 46, at + 46 + nameSize);
    const mode = zip.readUInt32LE(at + 38) >>> 16;
    const local = zip.readUInt32LE(at + 42);
    at += 46 + nameSize + zip.readUInt16LE(at + 30) + zip.readUInt16LE(at + 32);
    const path = join(into, name);
    if (!path.startsWith(into + sep)) throw new Failure('download-bad', `the downloaded browser names a file outside its folder: ${name}`);
    if (name.endsWith('/')) continue;
    if (method !== 0 && method !== 8) throw new Failure('download-bad', `the downloaded browser packs ${name} in an unknown way (${method})`);
    const from = local + 30 + zip.readUInt16LE(local + 26) + zip.readUInt16LE(local + 28);
    const data = zip.subarray(from, from + packed);
    mkdirSync(dirname(path), { recursive: true });
    writeFileSync(path, method === 8 ? inflateRawSync(data) : data, { mode: mode & 0o111 ? 0o755 : 0o644 });
  }
}

/** The pinned browser's program, downloaded into the run's folder and moved into place whole when missing. */
async function browserProgram(run: string, { version, sha256 }: Pins['browser']): Promise<string> {
  const host = `${process.platform}-${process.arch}`;
  const platform = PLATFORMS[host];
  const sum = platform && sha256[platform];
  if (!sum) throw new Failure('no-build', `${BROWSER} ${version} has no build for ${host}; it has one for ${Object.keys(PLATFORMS).join(', ')}`);
  const home = join(run, '..', '..', 'browser', version);
  const program = join(home, BROWSER);
  if (existsSync(program)) return program;
  const began = Date.now();
  const url = `${DOWNLOADS}/${version}/${platform}/${BROWSER}-${platform}.zip`;
  const archive = join(run, 'browser.zip');
  const hash = createHash('sha256');
  try {
    const answer = await fetch(url);
    if (!answer.ok || !answer.body) throw new Error(`HTTP ${answer.status}`);
    await pipeline(Readable.fromWeb(answer.body as import('node:stream/web').ReadableStream), new Transform({ transform(chunk, _, done) { hash.update(chunk); done(null, chunk); } }), createWriteStream(archive));
  } catch (error) { throw new Failure('download-failed', `could not download ${BROWSER} ${version} from ${url}: ${words(error)}`); }
  const got = hash.digest('hex');
  if (got !== sum) throw new Failure('download-bad', `${url} is not the pinned ${BROWSER} ${version}: sha256 ${got}, not ${sum}`);
  const bytes = statSync(archive).size;
  unzip(readFileSync(archive), run);
  rmSync(archive);
  try { renameSync(join(run, `${BROWSER}-${platform}`), home); }
  catch (error) { if (!existsSync(program)) throw new Failure('install-failed', `could not put ${BROWSER} ${version} at ${home}: ${words(error)}`); } // else another chat was first
  await row('info', 'headless-chrome-installed', `${BROWSER} ${version} installed`, { outcome: 'done', cause: 'not-installed', version, platform, bytes, ms: Date.now() - began });
  return program;
}

/** Linux: start the browser once and say in words what it lacks; the server would only report a closed target. */
function checkBrowser(run: string, program: string): void {
  if (process.platform !== 'linux') return;
  const { status, stdout, stderr, error } = spawnSync(program, ['--dump-dom', `--user-data-dir=${join(run, 'check')}`, 'about:blank'], { encoding: 'utf8', timeout: PROBE_MS, env: { ...process.env, TMPDIR: join(run, 'tmp') } });
  if (status === 0 && stdout.includes('<html')) return;
  const libraries = [...new Set([...(spawnSync('ldd', [program], { encoding: 'utf8' }).stdout ?? '').matchAll(/^\s*(\S+) => not found/gm)].map((found) => found[1]!))];
  if (libraries.length > 0) throw new Failure('libraries-missing', `${BROWSER} cannot start: this system lacks ${libraries.join(', ')}. Install the packages holding them; ${join(dirname(program), 'deb.deps')} lists them for Debian and Ubuntu`);
  if (process.getuid?.() === 0) throw new Failure('run-as-root', `${BROWSER} does not start as root, where its sandbox cannot work: run the chat as an ordinary user`);
  if (/No usable sandbox|sandbox_host_linux|namespace/i.test(stderr ?? '')) {
    throw new Failure('no-sandbox', `${BROWSER} cannot make its sandbox: this system refuses unprivileged user namespaces. On Ubuntu 23.10 and later allow this browser alone, as root: `
      + `write /etc/apparmor.d/professor-headless-chrome with the lines "abi <abi/4.0>,", "include <tunables/global>" and "profile professor-headless-chrome ${join(dirname(dirname(program)), '*', BROWSER)} flags=(unconfined) { userns, }", then run apparmor_parser -r on it. `
      + `In a container, allow user namespaces (Docker: a seccomp profile that permits clone and unshare)`);
  }
  throw new Failure('browser-broken', `${BROWSER} does not start: ${error?.message ?? (tail(stderr ?? '') || `exit ${status}`)}`);
}

/** Replace this process with the pinned server, its stdin untouched; returns only by throwing. */
async function serve(run: string, pins: Pins): Promise<void> {
  if (!process.execve) throw new Failure('node-too-old', `Node ${process.version} cannot replace its process (process.execve): update Node to 22.18 or later`);
  const began = Date.now();
  const program = await browserProgram(run, pins.browser);
  checkBrowser(run, program);
  const entry = await serverEntry(pins.server);
  await row('info', 'headless-chrome-started', "a chat's browser tool server starts", { outcome: 'done', cause: 'browser-call', run: run.split(sep).at(-1), browser: pins.browser.version, server: pins.server, ms: Date.now() - began });
  // Everything it writes on its own goes into the run's folder, which goes with the chat.
  process.execve(process.execPath, ['node', entry, ...SERVER_FLAGS, '--executablePath', program, '--userDataDir', join(run, 'profile')], serverEnv({ TMPDIR: join(run, 'tmp') }));
}

/** The pinned server's own replies to what a chat asks before any browser call, one `{method}\t{reply member}` a line. */
async function answers(pins: Pins): Promise<void> {
  const child = spawn(process.execPath, [await serverEntry(pins.server), ...SERVER_FLAGS], { stdio: ['pipe', 'pipe', 'inherit'], env: serverEnv() });
  const waiting = new Map<number, (reply: { result?: unknown; error?: unknown }) => void>();
  createInterface({ input: child.stdout }).on('line', (line) => { const reply = JSON.parse(line); waiting.get(reply.id)?.(reply); });
  child.on('exit', (code) => { if (code) process.exit(1); });
  let id = 0;
  const ask = async (method: string, params: object = {}): Promise<string> => {
    const reply = await new Promise<{ result?: unknown; error?: unknown }>((ok) => { waiting.set(++id, ok); child.stdin.write(`${JSON.stringify({ jsonrpc: '2.0', id, method, params })}\n`); });
    return reply.error ? `"error":${JSON.stringify(reply.error)}` : `"result":${JSON.stringify(reply.result)}`;
  };
  const initialize = (protocolVersion: string) => ask('initialize', { protocolVersion, capabilities: {}, clientInfo: { name: 'headless-chrome', version: VERSION } });
  const lines = [['server/discover', await ask('server/discover')], ['initialize', await initialize('unknown')]];
  for (const version of ['2024-10-07', '2024-11-05', '2025-03-26', '2025-06-18', '2025-11-25', '2026-07-28']) {
    const reply = await initialize(version);
    if (reply !== lines[1]![1]) lines.push([`initialize ${version}`, reply]);
  }
  child.stdin.write(`${JSON.stringify({ jsonrpc: '2.0', method: 'notifications/initialized' })}\n`);
  lines.push(['tools/list', await ask('tools/list')]);
  process.stdout.write(lines.map((line) => `${line.join('\t')}\n`).join(''));
  child.stdin.end();
}

const [step, ...args] = process.argv.slice(2);
if (step === 'log') await row(args[0] as PluginLogLevel, args[1]!, args[2]!, JSON.parse(args[3]!));
else if (step === 'answers') await answers(JSON.parse(readFileSync(join(import.meta.dirname, 'pins.json'), 'utf8')));
else if (step === 'serve') {
  const run = args[0]!;
  try { await serve(run, JSON.parse(args[1]!)); }
  catch (error) {
    const why = words(error);
    await row('error', 'headless-chrome-start-failed', why, { outcome: 'failed', cause: error instanceof Failure ? error.cause : 'step-threw', run: run.split(sep).at(-1) });
    console.log(JSON.stringify({ failure: why }));
    process.exitCode = 1;
  }
} else { console.error(`headless-chrome: no step ${step}`); process.exitCode = 2; }
