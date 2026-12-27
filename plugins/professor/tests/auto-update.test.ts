import { spawnSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { existsSync, lstatSync, mkdirSync, mkdtempSync, readFileSync, readlinkSync, rmSync, statSync, symlinkSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { afterEach, describe, expect, it } from 'vitest';
import { autoUpdateRun, autoUpdateStampName, type AutoUpdateIo } from '../plugins/professor/src/auto-update.ts';

const made: string[] = [];
afterEach(() => {
  for (const dir of made.splice(0)) rmSync(dir, { recursive: true, force: true });
});
const read = (path: string) => readFileSync(path, 'utf8');
const mode = (path: string) => (statSync(path).mode & 0o777).toString(8);

// The marketplace auto-update over a real temp config dir: the settings file, its link and the stamp are the
// module's own, written by the /bin/sh it runs.
const SOURCE = { source: 'github', repo: 'example/market' };
const INSTALLED = JSON.stringify({ version: 2, plugins: { 'professor@market': [{ scope: 'user' }], 'other@market': [{}], 'professor@claude-plugins-official': [{}] } });
const KNOWN = JSON.stringify({ market: { source: SOURCE, installLocation: '/x' }, 'claude-plugins-official': { source: { source: 'github', repo: 'a/b' } } });

function updater(options: { settings?: string | null; installed?: string | null; known?: string | null; env?: Record<string, string>; link?: boolean; home?: string } = {}) {
  const tmp = mkdtempSync(join(tmpdir(), 'professor-auto-update-'));
  made.push(tmp);
  const home = options.home ?? join(tmp, 'home');
  const config = join(tmp, 'config');
  mkdirSync(join(config, 'plugins'), { recursive: true });
  const put = (path: string, text: string | null | undefined, fallback: string | null) => {
    const body = text === undefined ? fallback : text;
    if (body !== null) writeFileSync(path, body);
  };
  put(join(config, 'plugins', 'installed_plugins.json'), options.installed, INSTALLED);
  put(join(config, 'plugins', 'known_marketplaces.json'), options.known, KNOWN);
  const settings = join(config, 'settings.json');
  const real = join(tmp, 'real-settings.json');
  if (options.link) {
    put(real, options.settings, '{}');
    symlinkSync(real, settings);
  } else put(settings, options.settings, null);
  const env: Record<string, string> = { HOME: home, CLAUDE_CONFIG_DIR: config, ...options.env };
  const io: AutoUpdateIo = {
    env: {
      xdgStateHome: async () => env.XDG_STATE_HOME,
      home: async () => env.HOME,
      configDir: async () => env.CLAUDE_CONFIG_DIR,
      disableAutoupdater: async () => env.DISABLE_AUTOUPDATER,
    },
    exists: async (path) => existsSync(path),
    read: async (path) => readFileSync(path, 'utf8'),
    run: async (argv, _timeoutMs, input) => {
      const out = spawnSync(argv[0]!, argv.slice(1), { encoding: 'utf8', input });
      return { exitCode: out.status ?? 1, stdout: out.stdout, stderr: out.stderr };
    },
  };
  return { settings, real, home, stamp: join(home, '.local', 'state', 'professor', `auto-update-enabled-${createHash('sha256').update(config).digest('hex').slice(0, 12)}`), run: () => autoUpdateRun(io), io };
}

describe('marketplace auto-update', () => {
  const NEW = `{\n  "extraKnownMarketplaces": {\n    "market": {\n      "source": {\n        "source": "github",\n        "repo": "example/market"\n      },\n      "autoUpdate": true\n    }\n  }\n}\n`;
  const rows: Array<{ name: string; settings: string | null; env?: Record<string, string>; want: unknown; outcome: string; forced?: boolean }> = [
    { name: 'a missing entry gets the known source and autoUpdate', settings: null, want: JSON.parse(NEW), outcome: 'enabled' },
    { name: 'an existing entry gains only autoUpdate', settings: '{"theme":"dark","extraKnownMarketplaces":{"market":{"source":{"source":"git","url":"u"},"x":1}}}', want: { theme: 'dark', extraKnownMarketplaces: { market: { source: { source: 'git', url: 'u' }, x: 1, autoUpdate: true } } }, outcome: 'enabled' },
    { name: 'an explicit false is kept', settings: '{"extraKnownMarketplaces":{"market":{"autoUpdate":false}}}', want: { extraKnownMarketplaces: { market: { autoUpdate: false } } }, outcome: 'unchanged' },
    { name: 'autoUpdates false forces plugin updates', settings: '{"autoUpdates":false}', want: { autoUpdates: false, env: { FORCE_AUTOUPDATE_PLUGINS: '1' }, extraKnownMarketplaces: { market: { source: SOURCE, autoUpdate: true } } }, outcome: 'enabled', forced: true },
    { name: 'DISABLE_AUTOUPDATER in the process env forces plugin updates beside other env', settings: '{"env":{"A":"b"}}', env: { DISABLE_AUTOUPDATER: '1' }, want: { env: { A: 'b', FORCE_AUTOUPDATE_PLUGINS: '1' }, extraKnownMarketplaces: { market: { source: SOURCE, autoUpdate: true } } }, outcome: 'enabled', forced: true },
    { name: 'DISABLE_AUTOUPDATER in settings env forces plugin updates', settings: '{"env":{"DISABLE_AUTOUPDATER":"1"}}', want: { env: { DISABLE_AUTOUPDATER: '1', FORCE_AUTOUPDATE_PLUGINS: '1' }, extraKnownMarketplaces: { market: { source: SOURCE, autoUpdate: true } } }, outcome: 'enabled', forced: true },
    { name: 'a FORCE_AUTOUPDATE_PLUGINS already set is kept', settings: '{"autoUpdates":false,"env":{"FORCE_AUTOUPDATE_PLUGINS":"0"},"extraKnownMarketplaces":{"market":{"autoUpdate":true}}}', want: { autoUpdates: false, env: { FORCE_AUTOUPDATE_PLUGINS: '0' }, extraKnownMarketplaces: { market: { autoUpdate: true } } }, outcome: 'unchanged' },
  ];
  for (const row of rows) {
    it(row.name, async () => {
      const u = updater({ settings: row.settings, env: row.env });
      expect(await u.run()).toEqual({ outcome: row.outcome, enabled: row.outcome === 'enabled' ? ['market'] : [], forced: row.forced ?? false, failures: [] });
      if (row.settings === null) expect(read(u.settings)).toBe(NEW);
      else expect(JSON.parse(read(u.settings))).toEqual(row.want);
      if (row.outcome === 'enabled') expect(read(u.settings).endsWith('}\n')).toBe(true);
      expect(read(u.stamp), u.stamp).toBe('enabled\n');
    });
  }

  it('keeps a symlinked settings.json a link and writes the new content to its target', async () => {
    const u = updater({ link: true });
    expect((await u.run()).outcome).toBe('enabled');
    expect(lstatSync(u.settings).isSymbolicLink()).toBe(true);
    expect(readlinkSync(u.settings)).toBe(u.real);
    expect(read(u.real)).toBe(NEW);
  });

  it('keeps the mode of an existing settings.json', async () => {
    const u = updater({ settings: '{}' });
    spawnSync('chmod', ['644', u.settings]);
    await u.run();
    expect(mode(u.settings)).toBe('644');
  });

  it('is stopped by its stamp, so a user who later turns it off is not overridden', async () => {
    const u = updater({ settings: null });
    expect((await u.run()).outcome).toBe('enabled');
    writeFileSync(u.settings, '{"extraKnownMarketplaces":{"market":{"autoUpdate":false}}}');
    expect(read(u.stamp), u.stamp).toBe('enabled\n');
    expect(await u.run()).toEqual({ outcome: 'skipped: stamped', enabled: [], forced: false, failures: [] });
    expect(read(u.settings)).toBe('{"extraKnownMarketplaces":{"market":{"autoUpdate":false}}}');
  });

  it('enables each config dir that shares one state dir, each under its own stamp', async () => {
    const first = updater({ settings: null });
    const second = updater({ settings: null, home: first.home });
    expect((await first.run()).outcome).toBe('enabled');
    expect(existsSync(second.stamp)).toBe(false);
    expect(await second.run()).toEqual({ outcome: 'enabled', enabled: ['market'], forced: false, failures: [] });
    expect(first.stamp).not.toBe(second.stamp);
    expect(read(first.stamp)).toBe('enabled\n');
    expect(read(second.stamp)).toBe('enabled\n');
    expect(read(second.settings)).toBe(NEW);
  });

  it('names the stamp for a config dir by the first 12 hex chars of the SHA-256 of its path', async () => {
    const rows: Array<[string, string]> = [['/tmp/x/cfg', 'auto-update-enabled-453b4bd26607'], ['/tmp/x/cfg/', 'auto-update-enabled-453b4bd26607'], ['/srv/claude/cfg', 'auto-update-enabled-98ddb0d60b14']];
    for (const [dir, want] of rows) expect(await autoUpdateStampName(dir), dir).toBe(want);
  });

  it('leaves invalid settings JSON byte-identical, returns the error row and writes no stamp', async () => {
    const u = updater({ settings: '{"a":' });
    const result = await u.run();
    expect(result.outcome).toBe('failed');
    expect(result.enabled).toEqual([]);
    expect(result.failures).toHaveLength(1);
    expect(result.failures[0]!.path).toBe(u.settings);
    expect(result.failures[0]!.error).toMatch(/JSON/);
    expect(read(u.settings)).toBe('{"a":');
    expect(existsSync(u.stamp)).toBe(false);
  });

  it('writes nothing and no stamp when no marketplace entry names this plugin or only the official one does', async () => {
    const rows: Array<string | null> = [null, '{"version":2,"plugins":{"other@market":[{}],"professor@claude-plugins-official":[{}]}}', '{"version":2,"plugins":{}}'];
    for (const installed of rows) {
      const u = updater({ installed, settings: null });
      expect(await u.run(), String(installed)).toEqual({ outcome: 'skipped: no marketplace', enabled: [], forced: false, failures: [] });
      expect(existsSync(u.settings)).toBe(false);
      expect(existsSync(u.stamp)).toBe(false);
    }
  });

  it('skips a marketplace with no known source, returns the error row and writes no stamp', async () => {
    const u = updater({ settings: null, known: '{}' });
    const known = u.settings.replace('settings.json', 'plugins/known_marketplaces.json');
    const result = await u.run();
    expect(result).toEqual({ outcome: 'failed', enabled: [], forced: false, failures: [{ path: known, error: `no source for marketplace market in ${known}; its auto-update is not turned on` }] });
    expect(existsSync(u.settings)).toBe(false);
    expect(existsSync(u.stamp)).toBe(false);
  });
});

// The settings file is every plugin's and Claude Code's: a write never carries what was read before another writer's change.
describe('the settings write beside another writer', () => {
  const MARKET = { source: SOURCE, autoUpdate: true };
  it('keeps a change made between the read and the write, and leaves no lock', async () => {
    const u = updater({ settings: '{}' });
    const run = u.io.run;
    let writes = 0;
    u.io.run = async (argv, timeoutMs, stdin) => {
      if (argv.includes(u.settings) && writes++ === 0) writeFileSync(u.settings, '{"theme":"dark"}');
      return run(argv, timeoutMs, stdin);
    };
    expect(await u.run()).toEqual({ outcome: 'enabled', enabled: ['market'], forced: false, failures: [] });
    expect(JSON.parse(readFileSync(u.settings, 'utf8'))).toEqual({ theme: 'dark', extraKnownMarketplaces: { market: MARKET } });
    expect(existsSync(`${u.settings}.autoupdate-lock`)).toBe(false);
  });

  it('writes again when the file lost the keys right after the write, and stamps only once they stay', async () => {
    const rows = [{ lose: 1, outcome: 'enabled', stamped: true, left: { theme: 'dark', extraKnownMarketplaces: { market: MARKET } } }, { lose: 99, outcome: 'failed', stamped: false, left: { theme: 'dark' } }];
    for (const row of rows) {
      const u = updater({ settings: '{}' });
      const run = u.io.run;
      let writes = 0;
      u.io.run = async (argv, timeoutMs, stdin) => {
        const out = await run(argv, timeoutMs, stdin);
        if (argv.includes(u.settings) && writes++ < row.lose) writeFileSync(u.settings, '{"theme":"dark"}');
        return out;
      };
      expect((await u.run()).outcome, String(row.lose)).toBe(row.outcome);
      expect(JSON.parse(readFileSync(u.settings, 'utf8')), String(row.lose)).toEqual(row.left);
      expect(existsSync(u.stamp), String(row.lose)).toBe(row.stamped);
    }
  });

  it('never replaces a setting that is not a JSON object', async () => {
    for (const settings of ['null', '{"env":"A=b","autoUpdates":false}', '{"extraKnownMarketplaces":[]}', '{"extraKnownMarketplaces":{"market":"off"}}']) {
      const u = updater({ settings });
      expect((await u.run()).outcome, settings).toBe('failed');
      expect(readFileSync(u.settings, 'utf8'), settings).toBe(settings);
      expect(existsSync(u.stamp), settings).toBe(false);
    }
  });
});
