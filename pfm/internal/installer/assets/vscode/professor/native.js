// pfm's themes in VS Code's own Color Theme picker (Preferences: Color Theme). `pfm install` renders
// one complete VS Code color theme per installed pfm theme (themesync.RenderVSCodeTheme) into this
// extension's themes/ directory, lists each in package.json's contributes.themes as
// "Professor · {name}", and writes themes/index.json — {themes: [{id, label, uiTheme, path, value}]},
// `value` the Claude Code theme value the contract names as its `palette` — the one map from a VS
// Code theme id to a pfm theme. Nothing here derives a colour.
//
// Both directions run only where pfm runs (choose.js pfmHere): a local window, or a remote window
// whose extension host is pfm's machine (a Linux host driven through Remote-SSH, where pfm,
// Claude Code, tmux and Herdr all live). Any other remote window's settings are another machine's
// story, and its colorTheme is left to that window's workspace.
//
// - Native → pfm: the user accepts a Professor theme in the picker (workbench.colorTheme changes to
//   one of the index's ids); the focused window runs `pfm theme use {value}`, which sets Claude
//   Code's theme in every account and syncs every surface — tmux, Herdr, this extension's terminal
//   and chrome — exactly as the command line does. A theme outside the index is the user's own and
//   is left alone; pfm still paints the terminal and chrome over it.
//   Before the run it writes {stateDir}/vscode-pick.json, {value, scope} (theme.js windowScope),
//   which pfm consumes into the contract it writes as `pick`: that generation is the picking
//   window's alone. Every other window keeps its own colorTheme, chrome and terminal colours, now
//   and at every later start, and only acknowledges it (theme.js pickedElsewhere); local windows
//   share one scope, `global`, as they share the Global layer.
//   A window whose integrated terminal runs a herdr client attached to a named Herdr session
//   (windowHerdrSession) runs `pfm theme use {value} --herdr-session {name}` instead: that session's
//   Herdr and chats take the theme, the accounts and every other session keep theirs, and the
//   contract's windows entry for this scope paints this window (theme.js windowContract).
// - pfm → native: the contract's palette changes from anywhere else (`pfm theme use` typed, Claude
//   Code's /theme followed by pfm's follower), naming no pick; local windows set Global
//   workbench.colorTheme; each remote workspace independently sets its Workspace layer. A palette
//   with no Professor theme (a built-in Claude Code theme) leaves colorTheme as it is.
//
// The loop guard records the last palette per setting scope in {stateDir}/vscode-native.json.
// A resync of the same palette never takes the user's own pick away. Each new scope records its
// first contract without switching; legacy {palette, id} history remains the baseline for every
// scope not yet migrated. Unknown history is preserved and visibly refused, never treated as a
// first install. Settings must succeed before their follow guard advances; failed picks restore
// only their own unchanged guard. The shared apply lock serializes record changes across windows.
// The configuration event a follow fires is passed over once, even if the contract moved meanwhile.
// A failed run removes its own vscode-pick.json; pfm drops a stale one at its next generation.
const vscode = require('vscode');
const fs = require('fs');
const path = require('path');
const childProcess = require('child_process');
const { settingsTarget, withLock, windowScope, pickedElsewhere, windowContract, writeJSONAtomic } = require('./theme');

const INDEX = path.join(__dirname, 'themes', 'index.json');
const RECORD = 'vscode-native.json';
const CONTRACT = 'current.json';
const PICK = 'vscode-pick.json';
const USE_TIMEOUT_MS = 30000;
const STATUS_MS = 5000;

function readJSON(file) {
  return JSON.parse(fs.readFileSync(file, 'utf8'));
}

// loadIndex returns the themes pfm rendered, [] when it rendered none; an unreadable index is
// reported and treated as none, so the rest of the extension still runs.
function loadIndex(file = INDEX) {
  try {
    const themes = readJSON(file)?.themes;
    if (!Array.isArray(themes)) throw new Error('holds no themes list');
    return themes.filter((theme) => theme && typeof theme.id === 'string' && typeof theme.value === 'string');
  } catch (err) {
    if (err.code !== 'ENOENT') console.error(`Professor: VS Code theme index ${file} unreadable, no Professor theme follows pfm: ${err?.message ?? err}`);
    return [];
  }
}

function readRecord(dir) {
  const file = path.join(dir, RECORD);
  const object = (value) => value && typeof value === 'object' && !Array.isArray(value);
  const entry = (value) => object(value) && typeof value.palette === 'string' &&
    (value.id === undefined || value.id === null || typeof value.id === 'string');
  try {
    const record = readJSON(file);
    if (object(record) && record.version === undefined && entry(record)) {
      return { version: 2, scopes: {}, legacy: record };
    }
    if (!object(record) || record.version !== 2 || !object(record.scopes) ||
        Object.entries(record.scopes).some(([scope, value]) =>
          (scope !== 'global' && !scope.startsWith('workspace:')) || !entry(value)) ||
        (record.legacy !== undefined && !entry(record.legacy))) {
      throw new Error('invalid native theme history');
    }
    return record;
  } catch (err) {
    if (err.code === 'ENOENT') return { version: 2, scopes: {} };
    throw new Error(`read native theme history ${file}: ${err?.message ?? err}`);
  }
}

function writeRecord(dir, record) {
  const file = path.join(dir, RECORD);
  const temp = path.join(dir, `.${RECORD}.${process.pid}.tmp`);
  fs.writeFileSync(temp, JSON.stringify(record, null, 2) + '\n');
  fs.renameSync(temp, file);
}

function nativeScope() {
  const scope = windowScope();
  if (!scope) throw new Error('remote window has no workspace; native theme left unchanged');
  return scope;
}

function withRecord(dir, work) {
  // A native pick may precede pfm's first contract and state directory.
  fs.mkdirSync(dir, { recursive: true });
  return withLock(dir, () => work(readRecord(dir), nativeScope()));
}

function currentContract(dir) {
  try {
    const contract = readJSON(path.join(dir, CONTRACT));
    return contract && typeof contract === 'object' && !Array.isArray(contract) ? contract : null;
  } catch (err) {
    if (err.code !== 'ENOENT') console.error(`Professor: pfm theme contract in ${dir} unreadable: ${err?.message ?? err}`);
    return null;
  }
}

// herdrClientSession is the Herdr session a process attaches to when it is a herdr client: its
// --session, `herdr session attach {name}`'s name, else its HERDR_SESSION ('' the default session);
// null for any other process, a herdr subcommand (server, workspace, …) or an attach through
// --remote or --machine, whose server is another host's.
function herdrClientSession(pid, args) {
  const words = args.trim().split(/\s+/);
  if (path.basename(words[0] || '') !== 'herdr') return null;
  if (words[1] === 'session' && words[2] === 'attach' && words[3]) return words[3];
  let session = null;
  for (let i = 1; i < words.length; i++) {
    const word = words[i];
    if (word === '--session') session = words[++i] ?? '';
    else if (word.startsWith('--session=')) session = word.slice('--session='.length);
    else if (word !== '--handoff') return null;
  }
  if (session !== null) return session;
  try {
    const entry = fs.readFileSync(`/proc/${pid}/environ`, 'utf8').split('\0').find((e) => e.startsWith('HERDR_SESSION='));
    return entry ? entry.slice('HERDR_SESSION='.length) : '';
  } catch {
    return ''; // no /proc (macOS) or not readable: the flags said no session
  }
}

// windowHerdrSession is the named Herdr session a herdr client under one of this window's integrated
// terminals attaches to, the active terminal's first; '' for none or the default session, whose
// pick stays devbox-wide. A process table ps cannot give is said in the console and read as none.
async function windowHerdrSession() {
  const terminals = vscode.window.terminals || [];
  const ordered = [vscode.window.activeTerminal, ...terminals].filter(Boolean);
  const roots = (await Promise.all(ordered.map((terminal) => terminal.processId))).filter(Number.isInteger);
  if (!roots.length) return '';
  let table;
  try {
    table = await new Promise((resolve, reject) => childProcess.execFile(
      'ps', ['-A', '-ww', '-o', 'pid=,ppid=,args='], { encoding: 'utf8', maxBuffer: 16 * 1024 * 1024 },
      (err, stdout) => (err ? reject(err) : resolve(stdout))));
  } catch (err) {
    console.error(`Professor: ps for this window's Herdr session failed, the pick is devbox-wide: ${err?.message ?? err}`);
    return '';
  }
  const children = new Map();
  const argsOf = new Map();
  for (const line of table.split('\n')) {
    const match = /^\s*(\d+)\s+(\d+)\s(.*)$/.exec(line);
    if (!match) continue;
    const [pid, ppid] = [Number(match[1]), Number(match[2])];
    argsOf.set(pid, match[3]);
    children.set(ppid, [...(children.get(ppid) || []), pid]);
  }
  for (const root of roots) {
    const seen = new Set();
    for (const queue = [root]; queue.length;) {
      const pid = queue.shift();
      if (seen.has(pid)) continue;
      seen.add(pid);
      const session = argsOf.has(pid) ? herdrClientSession(pid, argsOf.get(pid)) : null;
      if (session !== null) return session;
      queue.push(...(children.get(pid) || []));
    }
  }
  return '';
}

// startNativeThemes wires both directions for the state dir and the pfm runner choose.js uses;
// here() says whether this window is pfm's (choose.js pfmHere), whyNot() why not (choose.js notHere).
// follow(contract) is pfm → native, called by theme.js after every applied contract; the returned
// disposable ends the picker listener.
function startNativeThemes({ dir, runPfm, why, here, whyNot, index = loadIndex() }) {
  const byID = new Map(index.map((theme) => [theme.id, theme]));
  const byValue = new Map(index.map((theme) => [theme.value, theme]));
  let picking = Promise.resolve();
  // The id follow last set: the configuration event its own update fires is passed over once,
  // whatever the contract names by then, so a contract moved meanwhile is never undone.
  let echo = null;

  async function follow(contract) {
    if (!here() || !byID.size || !contract || !contract.enabled || typeof contract.palette !== 'string') return;
    if (pickedElsewhere(contract)) return;
    await withRecord(dir, async (record, scope) => {
      const prior = record.scopes[scope] || record.legacy;
      if (prior && prior.palette === contract.palette && record.scopes[scope]) return;
      const theme = byValue.get(contract.palette);
      if (prior && prior.palette !== contract.palette && theme) {
        const workbench = vscode.workspace.getConfiguration('workbench');
        if (workbench.get('colorTheme') !== theme.id) {
          echo = theme.id;
          try {
            await workbench.update('colorTheme', theme.id, settingsTarget());
          } catch (err) {
            echo = null;
            throw new Error(`could not switch VS Code to ${theme.label}: ${err?.message ?? err}`);
          }
        }
      }
      record.scopes[scope] = { palette: contract.palette, id: theme ? theme.id : null };
      writeRecord(dir, record);
    });
  }

  async function picked() {
    const id = vscode.workspace.getConfiguration('workbench').get('colorTheme');
    const followed = echo;
    echo = null;
    if (id === followed || !vscode.window.state.focused) return;
    const theme = byID.get(id);
    if (!theme) return;
    // A Professor theme picked where pfm does not run changes no Claude chat: said, never silent.
    if (!here()) {
      vscode.window.showWarningMessage(`Professor: ${theme.label} changes VS Code alone — ${whyNot()}.`);
      return;
    }
    const next = { palette: theme.value, id: theme.id };
    const saved = await withRecord(dir, (record, scope) => {
      const prior = record.scopes[scope];
      // Recorded before pfm runs, but only for this setting's scope: another remote workspace
      // must still see the new contract as a palette transition.
      record.scopes[scope] = next;
      writeRecord(dir, record);
      return { prior, scope };
    });
    const contract = windowContract(currentContract(dir));
    const session = await windowHerdrSession();
    // Already this window's: the contract names the palette and no other window's pick, and on a
    // named session it is that session's own entry (a shared palette leaves the session's own pick).
    const sessionsOwn = !session || contract?.windows?.[saved.scope]?.herdrSession === session;
    if (contract && contract.enabled && contract.palette === theme.value && !pickedElsewhere(contract) && sessionsOwn) return;
    const pickPath = path.join(dir, PICK);
    const pick = { value: theme.value, scope: saved.scope };
    writeJSONAtomic(pickPath, pick);
    const rollback = () => withRecord(dir, (record) => {
      try {
        if (JSON.stringify(JSON.parse(fs.readFileSync(pickPath, 'utf8'))) === JSON.stringify(pick)) fs.rmSync(pickPath);
      } catch (err) {
        if (err.code !== 'ENOENT') console.error(`Professor: could not drop ${pickPath}: ${err?.message ?? err}`);
      }
      if (JSON.stringify(record.scopes[saved.scope]) !== JSON.stringify(next)) return;
      if (saved.prior) record.scopes[saved.scope] = saved.prior;
      else delete record.scopes[saved.scope];
      writeRecord(dir, record);
    });
    let result;
    try {
      // Never hold the settings lock across pfm's run: every window's apply of the contract it
      // writes waits on that lock.
      const args = ['theme', 'use', theme.value];
      if (session) args.push('--herdr-session', session);
      result = await runPfm(args, USE_TIMEOUT_MS);
    } catch (err) {
      await rollback();
      throw new Error(`run pfm for ${theme.label}: ${err?.message ?? err}`);
    }
    if (result.ok) {
      const where = session ? `this window and Herdr session ${session}` : 'every surface';
      vscode.window.setStatusBarMessage(`Professor: ${theme.label} on ${where}`, STATUS_MS);
    } else {
      await rollback();
      vscode.window.showErrorMessage(`Professor: could not switch every surface to ${theme.label} — ${why(result, USE_TIMEOUT_MS)}`);
    }
  }

  const listener = vscode.workspace.onDidChangeConfiguration((event) => {
    if (!byID.size || !event.affectsConfiguration('workbench.colorTheme')) return;
    // One pick at a time; each re-reads the setting, so the last pick wins.
    picking = picking.then(picked).catch((err) => {
      console.error(`Professor: switching every surface to the picked VS Code theme failed: ${err?.stack ?? err}`);
      vscode.window.showErrorMessage(`Professor: could not switch every surface to the picked theme — ${err?.message ?? err}`);
    });
  });
  return { follow, disposable: listener, settled: () => picking };
}

module.exports = { startNativeThemes, loadIndex };
