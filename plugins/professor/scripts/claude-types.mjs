// claude-types.mjs [ROOT] — writes ROOT/types/claude-code.d.ts, the `claude-code`
// module's declarations the type-check compiles against (ignored, never tracked).
//
// Claude Code carries them and writes them out with its bundled plugin-authoring
// skill, before it needs a login: `claude -p /plugin-authoring` with a throwaway
// config dir and the API pointed at a closed port exits non-zero and leaves the
// file under its temp dir. The version is the manifest's engines floor, the one CI
// installs; another `claude` on PATH gets the floor installed into ROOT/.claude-code.
import { spawnSync } from 'node:child_process';
import { copyFileSync, existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = resolve(process.argv[2] ?? join(dirname(fileURLToPath(import.meta.url)), '..'));
const output = join(root, 'types', 'claude-code.d.ts');
const DEAD = 'http://127.0.0.1:9';

function generate(scratch) {
  // A file left by an earlier run must never stand in for this one.
  rmSync(output, { force: true });

  const manifest = JSON.parse(readFileSync(join(root, 'plugins/professor/.claude-plugin/plugin.json'), 'utf8'));
  const range = manifest.engines?.['claude-code'];
  const version = /^>=(\d+\.\d+\.\d+)$/.exec(range ?? '')?.[1];
  if (!version) throw new Error(`plugin.json engines.claude-code is '${range}', not >=X.Y.Z`);

  const env = Object.fromEntries(Object.entries(process.env).filter(([name]) => !/^(ANTHROPIC|CLAUDE)/.test(name)));
  Object.assign(env, {
    CLAUDE_CONFIG_DIR: join(scratch, 'config'),
    CLAUDE_CODE_TMPDIR: join(scratch, 'tmp'),
    CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC: '1',
    ANTHROPIC_BASE_URL: DEAD,
    HTTP_PROXY: DEAD,
    HTTPS_PROXY: DEAD,
    NO_PROXY: '',
  });
  const run = (command, args) => spawnSync(command, args, { cwd: scratch, env, encoding: 'utf8', input: '', timeout: 120_000 });
  const versionOf = (command) => {
    const got = run(command, ['--version']);
    if (got.error?.code === 'ENOENT') return undefined;
    if (got.status !== 0) throw new Error(`${command} --version failed: ${got.error?.message ?? got.stderr}`);
    return got.stdout.split(' ')[0].trim();
  };

  const fix = `npm install -g @anthropic-ai/claude-code@${version}`;
  let claude = 'claude';
  const found = versionOf(claude);
  if (found === undefined) throw new Error(`no claude on PATH; fix: ${fix}`);
  if (found !== version) {
    const prefix = join(root, '.claude-code');
    claude = join(prefix, 'node_modules', '.bin', 'claude');
    if (versionOf(claude) !== version) {
      console.log(`claude on PATH is ${found}; installing ${version} into ${prefix}`);
      const install = spawnSync('npm', ['install', '--prefix', prefix, '--no-save', '--no-audit', '--no-fund', `@anthropic-ai/claude-code@${version}`], { stdio: 'inherit' });
      if (install.status !== 0) throw new Error(`could not install claude ${version} (claude on PATH is ${found}); fix: ${fix}`);
    }
  }

  const got = run(claude, ['-p', '/plugin-authoring']);
  const temp = join(scratch, 'tmp');
  const written = existsSync(temp)
    ? readdirSync(temp, { recursive: true }).find((path) => path.endsWith(join('plugin-authoring', 'types', 'claude-code.d.ts')))
    : undefined;
  const text = written === undefined ? '' : readFileSync(join(temp, written), 'utf8');
  if (!text.startsWith(`// Written by Claude Code ${version}.`) || !text.includes("declare module 'claude-code' {")) {
    throw new Error(`claude ${version} wrote no claude-code declarations (exit ${got.status}): ${got.error?.message ?? `${got.stdout}${got.stderr}`.trim()}`);
  }
  mkdirSync(dirname(output), { recursive: true });
  copyFileSync(join(temp, written), output);
}

const scratch = mkdtempSync(join(tmpdir(), 'claude-types-'));
try {
  generate(scratch);
} catch (error) {
  console.error(`claude-types: ${error.message}`);
  process.exitCode = 1;
} finally {
  rmSync(scratch, { recursive: true, force: true });
}
