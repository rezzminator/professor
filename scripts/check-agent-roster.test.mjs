// Exercise the roster checker against mirrors and effective config from the same compiler.
import { cpSync, lstatSync, readdirSync, realpathSync } from "node:fs";
import { before, after, test, assert, execFileSync, spawnSync, copyFileSync, existsSync, mkdirSync, mkdtempSync,
  readFileSync, rmSync, symlinkSync, unlinkSync, writeFileSync, tmpdir, dirname, join, fileURLToPath } from "./node-test-helpers.mjs";

const ROOT = dirname(dirname(fileURLToPath(import.meta.url)));
const scratch = mkdtempSync(join(tmpdir(), "agent-roster-tests-"));
let binary = process.env.ENGINE_SYNC_BIN;
before(() => {
  if (binary) return;
  binary = join(scratch, "engine-sync");
  execFileSync("bash", ["-c", 'source "$1"; engine_sync_build "$2"', "_",
    join(ROOT, "infra/fence/engine-sync.sh"), binary], { stdio: "pipe" });
});
after(() => rmSync(scratch, { recursive: true, force: true }));

function fixture(t, codex = {}, project = { version: 1 }, machine = {}, files = {}, allowBuildFinding = false) {
  const root = mkdtempSync(join(scratch, "project-"));
  const home = join(root, "home");
  const put = (path, text) => {
    mkdirSync(dirname(join(root, path)), { recursive: true });
    writeFileSync(join(root, path), text);
  };
  put("CLAUDE.md", "# Fixture\n");
  put(".claude/agents/alpha.md", "---\nname: alpha\ndescription: Fixture role\nmodel: smart\n---\nRead the fixture.\n");
  put("demo-child/CLAUDE.md", "# Child\n");
  put("demo-child/.claude/agents/beta.md", "---\nname: beta\ndescription: Fixture role\nmodel: smart\n---\nRead the child.\n");
  for (const [path, text] of Object.entries(files)) put(path, text);
  if (project !== null) put(".claude/engine-sync.json", JSON.stringify(project));
  put("home/.claude/engine-sync.json", JSON.stringify({ version: 1, codex, ...machine }));
  mkdirSync(join(root, "scripts"));
  copyFileSync(process.env.ROSTER_CHECK_SUT || join(ROOT, "scripts/check-agent-roster.mjs"), join(root, "scripts/check-agent-roster.mjs"));
  if (existsSync(join(ROOT, "scripts/agent-source-inventory.py")))
    copyFileSync(join(ROOT, "scripts/agent-source-inventory.py"), join(root, "scripts/agent-source-inventory.py"));
  const env = { ...process.env, HOME: home, ENGINE_SYNC_BIN: binary };
  for (const key of ["CLAUDE_CONFIG_DIR", "CODEX_HOME", "ENGINE_SYNC_HOME", "ENGINE_SYNC_STATE", "ENGINE_SYNC_WORKBENCH_MARKER",
    "XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME"])
    delete env[key];
  const built = spawnSync(binary, ["build", "."], { cwd: root, env, encoding: "utf8" });
  if (!allowBuildFinding) assert.equal(built.status, 0, built.stdout + built.stderr);
  t.after(() => rmSync(root, { recursive: true, force: true }));
  return { root, env, put };
}

function check({ root, env }) {
  const result = spawnSync(process.execPath, [join(root, "scripts/check-agent-roster.mjs")], {
    cwd: root, env, encoding: "utf8",
  });
  return { status: result.status, out: result.stdout + result.stderr };
}

for (const [name, codex, project, codexCount, openCodeCount, machine, files] of [
  ["machine suffixMode none with no project override", { suffixMode: "none" }, { version: 1, codex: {} }, 2, 2],
  ["machine excludeProjects with no project override", { excludeProjects: ["demo-child"] }, { version: 1, codex: {} }, 1, 1],
  ["project with no codex key uses effective defaults", {}, { version: 1 }, 2, 2],
  ["absent project config uses effective defaults", {}, null, 2, 2],
  ["machine suffixPrefix strips the project prefix", { suffixMode: "strip-prefix", suffixPrefix: "demo-" }, { version: 1, codex: {} }, 2, 2],
  ["machine projects list of none builds the root alone", { projects: [] }, { version: 1, codex: {} }, 1, 1],
  ["compiler applies exclusions to an explicit project list", { projects: ["demo-child"], excludeProjects: ["demo-child"] }, { version: 1, codex: {} }, 1, 1],
  ["neverRegister names a root role neither runtime emits", { neverRegister: ["alpha"] }, { version: 1, codex: {} }, 1, 1],
  ["compiler shares neverRegister across both runtimes", { neverRegister: ["beta"] }, { version: 1, codex: {} }, 1, 1],
  ["machine workbenchMarker child builds as its own root", {}, { version: 1, codex: {} }, 1, 1,
    { workbenchMarker: ".bench/workbench.json" }, { "demo-child/.bench/workbench.json": "{}\n" }],
  ["compiler discovers a sibling role beside SKILL.md", {}, { version: 1 }, 3, 2, {},
    { ".claude/agents/skill/SKILL.md": "---\nname: skill\ndescription: Fixture skill\n---\nUse the skill.\n",
      ".claude/agents/skill/helper.md": "---\nname: helper\ndescription: Fixture role\n---\nHelp.\n" }],
  ["README is no role; Codex reads nested roles, OpenCode the top level", {}, { version: 1, codex: {} }, 3, 2, {},
    { ".claude/agents/README.md": "# Roles\n",
      ".claude/agents/team/gamma.md": "---\nname: gamma\ndescription: Fixture role\nmodel: smart\n---\nRead the team.\n" }],
]) {
  test(name, (t) => {
    const result = check(fixture(t, codex, project, machine, files));
    assert.equal(result.status, 0, result.out);
    assert.match(result.out, new RegExp(`agent-roster: clean — ${codexCount} Codex and ${openCodeCount} OpenCode agents match source`));
  });
}

// Eligibility is read from source headers, never inferred from the emitted roster.
for (const [scope, directory] of [
  ['root', '.claude/agents'], ['child', 'demo-child/.claude/agents'],
  ['nested', '.claude/agents/team'],
]) {
  for (const [name, header, capabilities, codexExtra, openCodeExtra] of [
    ['Codex excluded', 'engines:\n  codex: false', [], 0, 1],
    ['OpenCode excluded', 'engines:\n  opencode: false', [], 1, 0],
    ['both excluded', 'engines:\n  codex: false\n  opencode: false', [], 0, 0],
    ['engine settings stay eligible', 'engines:\n  codex:\n    model: gpt-6-luna\n  opencode:\n    model: openai/gpt-6-luna', [], 1, 1],
    ['unmet requirement', 'requires: [gpt-agents]', [], 0, 0],
    ['all requirements needed', 'requires: [gpt-agents, another]', ['gpt-agents'], 0, 0],
    ['requirements met and trimmed', 'requires: [" gpt-agents ", another]', [' gpt-agents ', 'another'], 1, 1],
    ['numeric requirement met', 'requires: [123]', ['123'], 1, 1],
    ['numeric requirement unmet', 'requires: [123]', [], 0, 0],
    ['boolean requirement text', 'requires: [true]', ['true'], 1, 1],
    ['no requirements', 'requires: []', [], 1, 1],
    ['requirements met but engine excluded', 'requires: [gpt-agents]\nengines:\n  codex: false\n  opencode: false', ['gpt-agents'], 0, 0],
  ]) {
    test(`source eligibility ${scope}: ${name}`, (t) => {
      const f = fixture(t, {}, { version: 1 }, { targets: { capabilities } }, {
        [`${directory}/eligible.md`]: `---\nname: eligible\ndescription: Eligibility fixture\nmodel: smart\n${header}\n---\nRead.\n`,
      });
      const result = check(f);
      assert.equal(result.status, 0, result.out);
      assert.ok(result.out.includes(`${2 + codexExtra} Codex and ${2 + (scope === 'nested' ? 0 : openCodeExtra)} OpenCode agents match source`), result.out);
    });
  }
  for (const [runtime, extension, mirror] of [
    ['codex', '.toml', '.codex/agents'], ['opencode', '.md', '.opencode/agent'],
  ]) {
    if (scope === 'nested' && runtime === 'opencode') continue;
    test(`missing eligible ${runtime} ${scope} output fails despite clean compiler`, (t) => {
      const f = fixture(t, {}, { version: 1 }, { targets: { capabilities: ['gpt-agents'] } }, {
        [`${directory}/eligible.md`]: '---\nname: eligible\ndescription: Eligible role\nmodel: smart\nrequires: [gpt-agents]\nengines:\n  codex: {}\n  opencode: {}\n---\nRead.\n',
      });
      const name = `eligible${scope === 'child' ? '-demo-child' : ''}${extension}`;
      unlinkSync(join(f.root, mirror, name));
      cleanVerdictStub(f);
      const result = check(f);
      assert.equal(result.status, 1, result.out);
      assert.ok(result.out.includes(`${runtime}: source agent missing from generated roster: ${name}`), result.out);
      assert.doesNotMatch(result.out, /agent-roster: clean/);
    });
  }
}

for (const header of ['engines:\n  codex: false\n  opencode: false', 'requires: [gpt-agents]']) {
  test(`enumerated sources can all be intentionally ineligible: ${header.split(':')[0]}`, (t) => {
    const f = fixture(t, {}, { version: 1 }, {}, {
      '.claude/agents/alpha.md': `---\nname: alpha\nmodel: smart\n${header}\n---\nRead.\n`,
      'demo-child/.claude/agents/beta.md': `---\nname: beta\nmodel: smart\n${header}\n---\nRead.\n`,
    });
    mkdirSync(join(f.root, '.codex/agents'), { recursive: true });
    mkdirSync(join(f.root, '.opencode/agent'), { recursive: true });
    const result = check(f);
    assert.equal(result.status, 0, result.out);
    assert.match(result.out, /0 Codex and 0 OpenCode agents match source/);
  });
}

for (const [name, path, header, status, message] of [
  ["project from", ".claude/agents/local.md", "from: general-purpose", 5, /SOURCE REJECTED — python3 .*machine scope only/],
  ["project abstract", ".claude/agents/local.md", "abstract: true", 5, /SOURCE REJECTED — python3 .*machine scope only/],
  ["abstract retired", "templates/global/agents/layer.md", "abstract: true", 5, /SOURCE REJECTED — python3 .*abstract is retired/],
  ["quoted declaration key", "templates/global/agents/derived.md", '"from": general-purpose\nmodel: "smart"', 0, /agent-roster: clean/],
]) {
  test(`machine declaration headers: ${name}`, (t) => {
    const result = check(fixture(t, {}, {version: 1}, {}, {
      [path]: `---\nname: ${path.endsWith('layer.md') ? 'layer' : path.endsWith('derived.md') ? 'derived' : 'local'}\ndescription: Fixture role\n${header}\n---\nFixture body.\n`,
    }, true));
    assert.equal(result.status, status, result.out);
    assert.match(result.out, message);
  });
}

test("inventory and model failures retain their classification before mirror checks", async (t) => {
  for (const [name, header, missingMirrors, status, message] of [
    ["original inline comment", "model: fable # note", false, 1, /frontmatter model "fable # note" is not one bare alias/],
    ["declaration null", "from: general-purpose\nmodel: null", false, 1, /frontmatter model "null" is not one bare alias/],
    ["declaration number", "from: general-purpose\nmodel: 42", false, 1, /frontmatter model "42" is not one bare alias/],
    ["declaration list", "from: general-purpose\nmodel: [smart, fable]", false, 1, /frontmatter model "smart,fable" is not one bare alias/],
    ["model failure without mirrors", "model: fable # note", true, 3, /frontmatter model "fable # note" is not one bare alias/],
    ["no model lines without mirrors", "", true, 3, /agent model check read no model line .* the check did not run/],
  ]) {
    await t.test(name, (t) => {
      const f = fixture(t, {}, { version: 1 }, {}, {}, true);
      const declaration = header.startsWith("from:");
      const path = declaration ? "templates/global/agents/derived.md" : ".claude/agents/alpha.md";
      f.put(path, `---\nname: ${declaration ? 'derived' : 'alpha'}\ndescription: Fixture role\n${header}\n---\nRead.\n`);
      f.put("demo-child/.claude/agents/beta.md", "---\nname: beta\ndescription: Fixture role\n---\nRead.\n");
      cleanVerdictStub(f);
      if (missingMirrors) {
        rmSync(join(f.root, ".codex/agents"), { recursive: true });
        rmSync(join(f.root, ".opencode/agent"), { recursive: true });
      }
      const result = check(f);
      assert.equal(result.status, status, result.out);
      assert.match(result.out, message);
      if (missingMirrors) assert.match(result.out, /agent-roster: NOT GENERATED/);
    });
  }
  await t.test("inventory PyYAML gap", (t) => {
    const f = fixture(t);
    f.put("bin/python3", "#!/bin/sh\nprintf '%s\\n' 'GAP install (agent source inventory is missing: PyYAML)' >&2\nexit 3\n");
    execFileSync("chmod", ["+x", join(f.root, "bin/python3")]);
    f.env.PATH = `${join(f.root, "bin")}:${f.env.PATH}`;
    const result = check(f);
    assert.equal(result.status, 4, result.out);
    assert.match(result.out, /agent-roster: GAP install .*PyYAML/);
  });
});

// Every question a run asks of python (inventories, headers, name folding, artifact permissions) goes to
// one process; a gitter source reaches the artifact question too.
test("one checker run starts python once", (t) => {
  const f = fixture(t, {}, { version: 1 }, {}, { ".claude/agents/gitter.md": writerSource("gitter") });
  const python = execFileSync("python3", ["-I", "-c", "import sys; print(sys.executable)"], { encoding: "utf8" }).trim();
  const starts = join(f.root, "python-starts");
  f.put("bin/python3", `#!/bin/sh\necho start >> '${starts}'\nexec '${python}' "$@"\n`);
  execFileSync("chmod", ["+x", join(f.root, "bin/python3")]);
  f.env.PATH = `${join(f.root, "bin")}:${f.env.PATH}`;
  const result = check(f);
  assert.equal(result.status, 0, result.out);
  assert.equal(readFileSync(starts, "utf8"), "start\n", result.out);
});

test("unrunnable binary is a named config ERROR", (t) => {
  const f = fixture(t);
  f.env.ENGINE_SYNC_BIN = join(f.root, "missing-engine-sync");
  const result = check(f);
  assert.equal(result.status, 2, result.out);
  assert.match(result.out, /agent-roster: ERROR/);
  assert.ok(result.out.includes(`${f.env.ENGINE_SYNC_BIN} check --json .`), result.out);
  assert.match(result.out, /ENOENT/);
});

test("compiler failure is a named ERROR", (t) => {
  const f = fixture(t);
  f.put(".claude/engine-sync.json", JSON.stringify({ version: 1, codex: { suffixMode: "invalid" } }));
  const result = check(f);
  assert.equal(result.status, 2, result.out);
  assert.match(result.out, /agent-roster: ERROR/);
  assert.ok(result.out.includes(`${binary} check --json .`), result.out);
  assert.match(result.out, /suffixMode/);
});

test("malformed config JSON is a named config ERROR", (t) => {
  const f = fixture(t);
  f.put("invalid-json", '#!/bin/sh\nprintf "not-json\\n"\n');
  execFileSync("chmod", ["+x", join(f.root, "invalid-json")]);
  f.env.ENGINE_SYNC_BIN = join(f.root, "invalid-json");
  const result = check(f);
  assert.equal(result.status, 2, result.out);
  assert.match(result.out, /agent-roster: ERROR/);
  assert.ok(result.out.includes(`${f.env.ENGINE_SYNC_BIN} check --json .`), result.out);
  assert.match(result.out, /JSON/);
});

test("a check that crashes is a named ERROR, not a roster mismatch", (t) => {
  const f = fixture(t);
  rmSync(join(f.root, "demo-child/.claude/agents"), { recursive: true });
  f.put("demo-child/.claude/agents", "not a directory\n");
  const result = check(f);
  assert.equal(result.status, 1, result.out);
  assert.match(result.out, /compiler:.*(not a directory|ENOTDIR)/);
});

test("an inventory lookup failure is a named ERROR, not a rejected source", (t) => {
  const f = fixture(t);
  symlinkSync("vanished-source.md", join(f.root, ".claude/agents/dangling.md"));
  const result = check(f);
  assert.equal(result.status, 2, result.out);
  assert.match(result.out, /agent-roster: ERROR — python3 .*agent-source-inventory: ERROR/);
  assert.match(result.out, /dangling\.md/);
});

test("an inventory that crashes with a traceback is a named ERROR, not a rejected source", (t) => {
  const f = fixture(t);
  f.put("scripts/agent-source-inventory.py", "raise RuntimeError('invented inventory crash')\n");
  const result = check(f);
  assert.equal(result.status, 2, result.out);
  assert.match(result.out, /agent-roster: ERROR — python3 [^\n]*Traceback[\s\S]*invented inventory crash/);
});

for (const [name, stdout, exit, message] of [
  ["compiler ok true with a nonzero exit is a named ERROR",
    JSON.stringify({ ok: true, problems: [] }),
    1, /exit 1, signal none/],
  ["compiler reply without problem fields is a named ERROR",
    JSON.stringify({ ok: true }), 0, /compiler check has invalid ok or problems/],
]) {
  test(name, (t) => {
    const f = fixture(t);
    f.put("stub-engine-sync", `#!/bin/sh\nprintf '%s\\n' '${stdout}'\nexit ${exit}\n`);
    execFileSync("chmod", ["+x", join(f.root, "stub-engine-sync")]);
    f.env.ENGINE_SYNC_BIN = join(f.root, "stub-engine-sync");
    const result = check(f);
    assert.equal(result.status, 2, result.out);
    assert.ok(result.out.includes(`agent-roster: ERROR — ${f.env.ENGINE_SYNC_BIN} check --json .`), result.out);
    assert.match(result.out, message);
  });
}

test("a non-regular workbench marker is a named compiler error", (t) => {
  const f = fixture(t, {}, { version: 1 }, { workbenchMarker: ".bench/workbench.json" });
  mkdirSync(join(f.root, "demo-child/.bench/workbench.json"), { recursive: true });
  const result = check(f);
  assert.equal(result.status, 1, result.out);
  assert.match(result.out, /not a regular file/);
});

test("empty stripped suffix forwards the compiler's own finding", (t) => {
  const f = fixture(t, { suffixMode: "strip-prefix", suffixPrefix: "demo-child" }, { version: 1 }, {}, {}, true);
  mkdirSync(join(f.root, ".codex/agents"), { recursive: true });
  mkdirSync(join(f.root, ".opencode/agent"), { recursive: true });
  const result = check(f);
  assert.equal(result.status, 1, result.out);
  assert.match(result.out, /compiler:.*empty agent suffix/);
});

// The judge is never the thing being judged: a stub that reports its own check clean (as an
// engine-sync with a source-discovery defect would) while every other verb is the real binary.
function cleanVerdictStub(f) {
  f.put("clean-engine-sync", `#!/bin/sh\nif [ "$1" = check ]; then printf '%s\\n' '{"ok":true,"problems":[]}'; exit 0; fi\nexec "${binary}" "$@"\n`);
  execFileSync("chmod", ["+x", join(f.root, "clean-engine-sync")]);
  f.env.ENGINE_SYNC_BIN = join(f.root, "clean-engine-sync");
}

function writerSource(name, sandbox = 'inherit', git = 'allow', header = '', tools = 'Read, Write, Bash') {
  return `---\nname: ${name}\ndescription: Writer fixture\nmodel: smart\ntools: ${tools}\n${header}engines:\n  codex:\n    sandbox: ${sandbox}\n  opencode:\n    permission:\n      bash:\n        "git *": ${git}\n---\nPerform the assigned Git phase.\n`;
}

for (const runtime of ['codex', 'opencode']) {
  test(`registered child writer corruption fails despite clean compiler: ${runtime}`, (t) => {
    const f = fixture(t, {}, { version: 1 }, {}, {
      'demo-child/.claude/agents/gitter.md': writerSource('gitter'),
    });
    const name = 'gitter-demo-child';
    if (runtime === 'codex') {
      f.put(`.codex/agents/${name}.toml`, 'sandbox_mode = "workspace-write"\ndeveloper_instructions = "sandbox inherit"\n');
    } else {
      f.put(`.opencode/agent/${name}.md`, '---\npermission:\n  bash:\n    "git *": deny\n---\nThe body claims "git *": allow.\n');
    }
    cleanVerdictStub(f);
    const result = check(f);
    assert.equal(result.status, 1, result.out);
    assert.ok(result.out.includes(`${runtime}: ${name}`), result.out);
    assert.doesNotMatch(result.out, /agent-roster: clean/);
  });
}

for (const writer of ['gitter']) {
  for (const [label, policy, project, directory, suffix, openCode] of [
    ['default suffix', {}, 'demo-child', '', '-demo-child', true],
    ['no suffix', { suffixMode: 'none' }, 'demo-child', '', '', true],
    ['stripped suffix', { suffixMode: 'strip-prefix', suffixPrefix: 'demo-' }, 'demo-child', '', '-child', true],
    ['nested source', {}, 'demo-child', '/team', '-demo-child', false],
  ]) {
    test(`${writer} child uses its own structured protocol: ${label}`, (t) => {
      // A root writer is deliberately different: looking up the child's base at the root is wrong.
      // Unsuffixed, the child takes the root writer's name, so the root carries none.
      const f = fixture(t, policy, { version: 1 }, {}, {
        ...(suffix ? { [`.claude/agents/${writer}.md`]: writerSource(writer) } : {}),
        [`${project}/CLAUDE.md`]: '# Child\n',
        [`${project}/.claude/agents${directory}/${writer}.md`]: writerSource(writer, 'workspace-write', 'ask'),
      });
      const name = `${writer}${suffix}`;
      let result = check(f);
      assert.equal(result.status, 0, result.out);
      cleanVerdictStub(f);
      f.put(`.codex/agents/${name}.toml`, 'sandbox_mode = "read-only"\n');
      result = check(f);
      assert.equal(result.status, 1, result.out);
      assert.ok(result.out.includes(`codex: ${name}.toml sandbox override differs from its source protocol (expected workspace-write)`), result.out);
      if (openCode) {
        // Restore Codex so the second red proves OpenCode independently.
        f.put(`.codex/agents/${name}.toml`, 'sandbox_mode = "workspace-write"\n');
        f.put(`.opencode/agent/${name}.md`, '---\npermission:\n  bash:\n    "git *": allow\n---\nWrite.\n');
        result = check(f);
        assert.equal(result.status, 1, result.out);
        assert.ok(result.out.includes(`opencode: ${name}.md lacks its source per-agent git write permission`), result.out);
        assert.doesNotMatch(result.out, /codex: .*sandbox override/);
      }
    });
  }
}

for (const [label, policy, header, machine, sandbox, git] of [
  ['disabled runtimes', {}, 'engines:\n  codex: false\n  opencode: false\n', {}, 'inherit', 'allow'],
  ['unmet requirement', {}, 'requires: [writers]\n', {}, 'inherit', 'allow'],
  ['met requirement', {}, 'requires: [writers]\n', { targets: { capabilities: ['writers'] } }, 'read-only', 'deny'],
  ['base never registered', { neverRegister: ['gitter'] }, '', {}, 'inherit', 'allow'],
  ['final name never registered', { neverRegister: ['gitter-demo-child'] }, '', {}, 'inherit', 'allow'],
  ['excluded project', { excludeProjects: ['demo-child'] }, '', {}, 'inherit', 'allow'],
]) {
  test(`child writer registration respects ${label}`, (t) => {
    const source = label === 'disabled runtimes'
      ? `---\nname: gitter\nmodel: smart\n${header}---\nRead.\n`
      : writerSource('gitter', sandbox, git, header);
    const f = fixture(t, policy, { version: 1 }, machine, {
      'demo-child/.claude/agents/gitter.md': source,
    });
    cleanVerdictStub(f);
    const result = check(f);
    assert.equal(result.status, 0, result.out);
    assert.match(result.out, /agent-roster: clean/);
  });
}

for (const [label, tools, sandbox, expected] of [
  ['read tools default', 'tools: Read, Bash\n', '', 'read-only'],
  ['write tools default', 'tools: Read, Write, Bash\n', '', null],
  ['list tools default', 'tools: [Read, Edit, Bash]\n', '', null],
  ['absent tools default', '', '', null],
  ['explicit inherit overrides read tools', 'tools: Read, Bash\n', 'engines:\n  codex:\n    sandbox: inherit\n', null],
]) {
  test(`child writer sandbox follows its source: ${label}`, (t) => {
    const f = fixture(t, {}, { version: 1 }, {}, {
      'demo-child/.claude/agents/gitter.md': `---\nname: gitter\ndescription: Writer fixture\nmodel: smart\n${tools}${sandbox}---\nWrite.\n`,
    });
    let result = check(f);
    assert.equal(result.status, 0, result.out);
    cleanVerdictStub(f);
    f.put('.codex/agents/gitter-demo-child.toml', `sandbox_mode = "${expected === 'read-only' ? 'workspace-write' : 'read-only'}"\n`);
    result = check(f);
    assert.equal(result.status, 1, result.out);
    assert.ok(result.out.includes(`expected ${expected ?? 'inherit'}`), result.out);
  });
}

for (const runtime of ['codex', 'opencode']) {
  test(`child writer disabled only for ${runtime} validates the other runtime`, (t) => {
    const source = writerSource('gitter').replace(runtime === 'codex'
      ? '  codex:\n    sandbox: inherit' : '  opencode:\n    permission:\n      bash:\n        "git *": allow', `  ${runtime}: false`);
    const f = fixture(t, {}, { version: 1 }, {}, {
      'demo-child/.claude/agents/gitter.md': source,
    });
    cleanVerdictStub(f);
    let result = check(f);
    assert.equal(result.status, 0, result.out);
    const active = runtime === 'codex' ? 'opencode' : 'codex';
    f.put(active === 'codex' ? '.codex/agents/gitter-demo-child.toml' : '.opencode/agent/gitter-demo-child.md',
      active === 'codex' ? 'sandbox_mode = "read-only"\n' : '---\npermission: deny\n---\nRead.\n');
    result = check(f);
    assert.equal(result.status, 1, result.out);
    assert.ok(result.out.includes(`${active}: gitter-demo-child`), result.out);
    assert.ok(!result.out.includes(`${runtime}: gitter-demo-child`), result.out);
  });
}

for (const directory of ['.claude/agents', '.claude/agents/team', 'demo-child/.claude/agents']) {
  test(`writer registration uses declared name and own source: ${directory}`, (t) => {
    const f = fixture(t, {}, { version: 1 }, {}, {
      [`${directory}/writer.md`]: writerSource('gitter', 'read-only', 'ask'),
    });
    const name = `gitter${directory.startsWith('demo-child') ? '-demo-child' : ''}`;
    let result = check(f);
    assert.equal(result.status, 0, result.out);
    cleanVerdictStub(f);
    f.put(`.codex/agents/${name}.toml`, 'sandbox_mode = "workspace-write"\n');
    result = check(f);
    assert.equal(result.status, 1, result.out);
    assert.ok(result.out.includes(`codex: ${name}.toml`), result.out);
    assert.ok(result.out.includes(`${directory}/writer.md`), result.out);
  });
}

for (const permission of ['allow', 'bash: allow', 'bash:\n  "git *": allow\n  "git push *": ask']) {
  test(`child writer preserves structured OpenCode permission: ${permission}`, (t) => {
    const f = fixture(t, {}, { version: 1 }, {}, {
      'demo-child/.claude/agents/gitter.md': `---\nname: gitter\ndescription: Writer fixture\nmodel: smart\nengines:\n  opencode:\n    permission:\n      ${permission.replaceAll('\n', '\n      ')}\n---\nWrite.\n`,
    });
    let result = check(f);
    assert.equal(result.status, 0, result.out);
    cleanVerdictStub(f);
    f.put('.opencode/agent/gitter-demo-child.md', '---\npermission:\n  bash:\n    "git *": allow\n    "git push *": deny\n---\nWrite.\n');
    result = check(f);
    assert.equal(result.status, 1, result.out);
    assert.match(result.out, /opencode: gitter-demo-child\.md lacks its source per-agent git write permission/);
  });
}

const orderedWriterRules = { '*': 'deny', 'git *': 'allow', 'git push *': 'ask' };
for (const writer of ['gitter']) {
  for (const [label, permission, expected] of [
    ['null', null, null],
    ['empty object', {}, null],
    ...['allow', 'ask', 'deny'].map((action) => [`action ${action}`, action, action]),
    ['wildcard late', { read: 'allow', bash: orderedWriterRules, edit: 'ask', '*': 'deny' },
      { '*': 'deny', read: 'allow', bash: orderedWriterRules, edit: 'ask' }],
    ['wildcard middle', { read: 'allow', '*': 'deny', bash: orderedWriterRules, edit: 'ask' },
      { '*': 'deny', read: 'allow', bash: orderedWriterRules, edit: 'ask' }],
  ]) {
    test(`${writer} OpenCode permission projection: ${label}`, (t) => {
      const f = fixture(t, {}, { version: 1 }, {}, {
        // A different root writer catches accidental fallback from the suffixed writer's own source.
        [`.claude/agents/${writer}.md`]: writerSource(writer, 'inherit', 'ask'),
        [`demo-child/.claude/agents/${writer}.md`]: `---\nname: ${writer}\ndescription: Writer fixture\nmodel: smart\nengines:\n  opencode: ${permission === null ? '{}' : `\n    permission: ${JSON.stringify(permission)}`}\n---\nWrite.\n`,
      });
      const path = `.opencode/agent/${writer}-demo-child.md`;
      const emitted = parseFrontmatter(path, readFileSync(join(f.root, path), 'utf8')).permission ?? null;
      assert.equal(JSON.stringify(emitted), JSON.stringify(expected), 'compiler canonical permission');
      let result = check(f);
      assert.equal(result.status, 0, result.out);
      assert.match(result.out, /agent-roster: clean/);
      cleanVerdictStub(f);
      const mutations = expected && typeof expected === 'object' ? [
        { ...expected, '*': 'allow' },
        { ...expected, bash: { ...orderedWriterRules, 'git *': 'deny' } },
        { ...expected, bash: { 'git *': 'allow', '*': 'deny', 'git push *': 'ask' } },
        { '*': 'deny', edit: 'ask', bash: orderedWriterRules, read: 'allow' },
      ] : [expected === 'deny' ? 'allow' : 'deny'];
      for (const mutated of mutations) {
        f.put(path, `---\npermission: ${JSON.stringify(mutated)}\n---\nWrite.\n`);
        result = check(f);
        assert.equal(result.status, 1, `${JSON.stringify(mutated)}: ${result.out}`);
        assert.ok(result.out.includes(`opencode: ${writer}-demo-child.md lacks its source per-agent git write permission`), result.out);
        assert.doesNotMatch(result.out, /agent-roster: clean/);
      }
    });
  }
}

test('child writer reordered Git permission rules fail despite clean compiler', (t) => {
  const source = writerSource('gitter').replace('"git *": allow', '"*": deny\n        "git *": allow');
  const f = fixture(t, {}, { version: 1 }, {}, {
    'demo-child/.claude/agents/gitter.md': source,
  });
  assert.equal(check(f).status, 0);
  cleanVerdictStub(f);
  // OpenCode's last matching rule wins: the same values in reverse order deny Git.
  f.put('.opencode/agent/gitter-demo-child.md', '---\npermission:\n  bash:\n    "git *": allow\n    "*": deny\n---\nWrite.\n');
  const result = check(f);
  assert.equal(result.status, 1, result.out);
  assert.match(result.out, /opencode: gitter-demo-child\.md lacks its source per-agent git write permission/);
});

for (const [label, second, header, policy, collision] of [
  ['same name', 'gitter', '', {}, true],
  ['case-folded name', 'GITTER', '', {}, true],
  ['disabled source still reserves its name', 'gitter', 'engines:\n  codex: false\n  opencode: false\n', {}, true],
  ['unmet requirement still reserves its name', 'gitter', 'requires: [writers]\n', {}, true],
  ['never registered source reserves no name', 'gitter', '', { neverRegister: ['gitter'] }, false],
]) {
  test(`writer collision follows shared registration law: ${label}`, (t) => {
    const f = fixture(t, { suffixMode: 'none', ...policy }, { version: 1 }, {}, {
      '.claude/agents/gitter.md': writerSource('gitter'),
    });
    // Keep real generated artifacts, then introduce the source conflict that
    // judge 1 is pretending not to see (a conflicting build writes no mirrors).
    f.put(`demo-child/.claude/agents/${second}.md`, `---\nname: ${second}\ndescription: Writer fixture\nmodel: smart\n${header}---\nRead.\n`);
    cleanVerdictStub(f);
    const result = check(f);
    assert.equal(result.status, collision ? 1 : 0, result.out);
    if (collision) {
      assert.match(result.out, /role name .* from .*\.claude\/agents\/gitter\.md and .*demo-child\/\.claude\/agents\//);
      assert.doesNotMatch(result.out, /agent-roster: clean/);
    }
  });
}

for (const [runtime, corrupt] of [
  ['opencode', '---\nname: gitter\npermission:\n  bash:\n    "git *": deny\n---\nThe body says "git *": allow, but the permission denies it.\n'],
  ...['read-only', 'workspace-write', 'unknown'].map((mode) => ['codex', `name = "gitter"\nsandbox_mode = "${mode}"\n`]),
]) {
  test(`structured writer permission corruption fails despite clean compiler: ${runtime} ${corrupt}`, (t) => {
    const source = '---\nname: gitter\ndescription: Writer fixture\nmodel: smart\nengines:\n  codex:\n    sandbox: inherit\n  opencode:\n    permission:\n      bash:\n        "git *": allow\n---\nWrite git.\n';
    const f = fixture(t, {}, { version: 1 }, {}, { '.claude/agents/gitter.md': source });
    f.put(runtime === 'codex' ? '.codex/agents/gitter.toml' : '.opencode/agent/gitter.md', corrupt);
    cleanVerdictStub(f);
    const result = check(f);
    assert.equal(result.status, 1, result.out);
    assert.match(result.out, new RegExp(`${runtime}: gitter`));
  });
}

test("a role with no generated Codex twin fails although engine-sync's check reports clean", (t) => {
  const f = fixture(t);
  unlinkSync(join(f.root, ".codex/agents/alpha.toml"));
  cleanVerdictStub(f);
  const result = check(f);
  assert.equal(result.status, 1, result.out);
  assert.match(result.out, /agent-roster: codex: source agent missing from generated roster: alpha\.toml/);
  assert.doesNotMatch(result.out, /agent-roster: clean/);
});

test("a role with no generated OpenCode twin fails although engine-sync's check reports clean", (t) => {
  const f = fixture(t);
  unlinkSync(join(f.root, ".opencode/agent/beta-demo-child.md"));
  cleanVerdictStub(f);
  const result = check(f);
  assert.equal(result.status, 1, result.out);
  assert.match(result.out, /agent-roster: opencode: source agent missing from generated roster: beta-demo-child\.md/);
});

test("a generated role with no source fails although engine-sync's check reports clean", (t) => {
  const f = fixture(t);
  f.put(".opencode/agent/ghost.md", "ghost\n");
  f.put(".codex/agents/ghost.toml", "ghost\n");
  cleanVerdictStub(f);
  const result = check(f);
  assert.equal(result.status, 1, result.out);
  assert.match(result.out, /agent-roster: codex: generated agent has no source: ghost\.toml/);
  assert.match(result.out, /agent-roster: opencode: generated agent has no source: ghost\.md/);
});

test("sources that define no agent name what the comparison could not do", (t) => {
  const f = fixture(t);
  rmSync(join(f.root, ".claude/agents"), { recursive: true });
  rmSync(join(f.root, "demo-child/.claude/agents"), { recursive: true });
  mkdirSync(join(f.root, ".claude/agents"), { recursive: true });
  mkdirSync(join(f.root, "demo-child/.claude/agents"), { recursive: true });
  rmSync(join(f.root, ".codex/agents"), { recursive: true });
  rmSync(join(f.root, ".opencode/agent"), { recursive: true });
  mkdirSync(join(f.root, ".codex/agents"), { recursive: true });
  mkdirSync(join(f.root, ".opencode/agent"), { recursive: true });
  cleanVerdictStub(f);
  const result = check(f);
  assert.equal(result.status, 1, result.out);
  assert.match(result.out, /codex: the sources under \.claude\/agents \(root and child projects\) define no registered agent/);
  assert.match(result.out, /opencode: the sources under \.claude\/agents \(root and child projects\) define no registered agent/);
});

for (const writer of ['gitter']) {
  const source = `---\nname: ${writer}\ndescription: Fixture Git writer\nmodel: smart\ntools: Read, Write, Bash\nengines:\n  codex:\n    sandbox: inherit\n  opencode:\n    permission:\n      bash:\n        "git *": allow\n---\nPerform the assigned Git phase.\n`;
  test(`${writer} emitted permissions satisfy the local roster check`, (t) => {
    const f = fixture(t, {}, { version: 1 }, {}, { [`.claude/agents/${writer}.md`]: source });
    const result = check(f);
    assert.equal(result.status, 0, result.out);
    assert.match(result.out, /agent-roster: clean/);
  });
  test(`${writer} read-only Codex artifact fails despite a clean compiler verdict`, (t) => {
    const f = fixture(t, {}, { version: 1 }, {}, { [`.claude/agents/${writer}.md`]: source });
    f.put(`.codex/agents/${writer}.toml`, 'sandbox_mode = "read-only"\n');
    cleanVerdictStub(f);
    const result = check(f);
    assert.equal(result.status, 1, result.out);
    assert.ok(result.out.includes(`codex: ${writer}.toml sandbox override differs from its source protocol (expected inherit)`), result.out);
    assert.doesNotMatch(result.out, /agent-roster: clean/);
  });
  test(`${writer} missing OpenCode Git permission fails despite a clean compiler verdict`, (t) => {
    const f = fixture(t, {}, { version: 1 }, {}, { [`.claude/agents/${writer}.md`]: source });
    f.put(`.opencode/agent/${writer}.md`, '---\npermission:\n  bash:\n    "git *": deny\n---\nRead only.\n');
    cleanVerdictStub(f);
    const result = check(f);
    assert.equal(result.status, 1, result.out);
    assert.ok(result.out.includes(`opencode: ${writer}.md lacks its source per-agent git write permission`), result.out);
    assert.doesNotMatch(result.out, /agent-roster: clean/);
  });
}

// Only ENOENT and ENOTDIR mean a path is absent. Any other lookup error (neither is a permission error
// root would bypass: a symlink loop and an over-long name fail for every user) is a named failure.
test("a child whose CLAUDE.md lookup fails is a named failure, not an absent project", (t) => {
  const f = fixture(t);
  unlinkSync(join(f.root, "demo-child/CLAUDE.md"));
  symlinkSync("CLAUDE.md", join(f.root, "demo-child/CLAUDE.md"));
  cleanVerdictStub(f);
  const result = check(f);
  assert.equal(result.status, 1, result.out);
  assert.match(result.out, /agent-roster: cannot stat .*demo-child\/CLAUDE\.md: ELOOP/);
  assert.doesNotMatch(result.out, /agent-roster: clean/);
});

test("a workbench marker lookup that fails is a named failure, not an absent marker", (t) => {
  const f = fixture(t);
  mkdirSync(join(f.root, "demo-child/.bench"));
  f.put("home/.claude/engine-sync.json", JSON.stringify({ version: 1, workbenchMarker: `.bench/${"x".repeat(300)}` }));
  cleanVerdictStub(f);
  const result = check(f);
  assert.equal(result.status, 1, result.out);
  assert.match(result.out, /agent-roster: cannot stat .*demo-child\/\.bench\/x+: ENAMETOOLONG/);
  assert.doesNotMatch(result.out, /agent-roster: clean/);
});

test("a missing CLAUDE.md or workbench marker is plain absence, not a failure", (t) => {
  const f = fixture(t, {}, { version: 1 }, { workbenchMarker: ".bench/workbench.json" });
  const result = check(f);
  assert.equal(result.status, 0, result.out);
  assert.doesNotMatch(result.out, /cannot stat/);
});

// The compiler follows directory symlinks; the independent reader must agree
// from filesystem evidence, not from the compiler's reported source roster.
test("a symlinked source directory is independently enumerated", (t) => {
  const f = fixture(t, {}, { version: 1 }, {}, {
    "shared/gamma.md": "---\nname: gamma\ndescription: Fixture role\nmodel: smart\n---\nRead the shared role.\n",
  });
  symlinkSync("../../shared", join(f.root, ".claude/agents/shared"));
  const built = spawnSync(binary, ["build", "."], { cwd: f.root, env: f.env, encoding: "utf8" });
  assert.equal(built.status, 0, built.stdout + built.stderr);
  const result = check(f);
  assert.equal(result.status, 0, result.out);
  assert.match(result.out, /3 Codex and 2 OpenCode agents match source/);
});

for (const sourceDir of [".claude/agents", "demo-child/.claude/agents"]) {
  test(`a cyclic agent source directory fails both compiler and roster (${sourceDir})`, (t) => {
    const f = fixture(t);
    symlinkSync(".", join(f.root, sourceDir, "cycle"));
    const built = spawnSync(binary, ["build", "."], { cwd: f.root, env: f.env, encoding: "utf8" });
    // Codex skips the cycle with a warning, but OpenCode promotes the same warning to a problem.
    assert.equal(built.status, 1, built.stdout + built.stderr);
    assert.match(built.stdout + built.stderr, /command source symlink cycle: skip cyclic command directory .*\/cycle/);
    const result = check(f);
    assert.equal(result.status, 1, result.out);
    assert.match(result.out, /agent-roster: compiler: .*command source symlink cycle: skip cyclic command directory .*\/cycle/);
    assert.match(result.out, /agent-roster: cyclic agent source directory .*\/cycle/);
  });
}

const CAPABILITY = 'gpt-agents';
const otherVariants = ['rr-pro', 'rr-pro-max'];
const renderErrors = /SECTION-DRIFT|SECTION-MISSING|RENAME-UNUSED|UNSET-MISSING|FRONTMATTER-INVALID/;

// `engine-sync global` over the shipped declaration, into a jail home and Codex home: the real machine
// policy, the real sources, nothing of the host's. Rendered once per capability set.
const rendered = new Map();
function renderShipped(capabilities) {
  const key = capabilities.join(',');
  if (rendered.has(key)) return rendered.get(key);
  const home = mkdtempSync(join(scratch, 'shipped-'));
  const sourceRoot = join(home, 'source');
  mkdirSync(sourceRoot);
  cpSync(join(ROOT, 'templates'), join(sourceRoot, 'templates'), { recursive: true });
  mkdirSync(join(home, '.claude'), { recursive: true });
  mkdirSync(join(home, '.codex'), { recursive: true });
  copyFileSync(join(sourceRoot, 'templates/global/engine-sync.json'), join(home, '.claude/engine-sync.json'));
  const env = { ...process.env, HOME: home };
  for (const name of ['XDG_CONFIG_HOME', 'XDG_DATA_HOME', 'XDG_STATE_HOME', 'ENGINE_SYNC_HOME', 'ENGINE_SYNC_STATE', 'CODEX_HOME',
    'CLAUDE_CONFIG_DIR']) delete env[name];
  const flags = capabilities.flatMap((name) => ['--capability', name]);
  const run = (args) => {
    const result = spawnSync(binary, args, { env, encoding: 'utf8', timeout: 120000 });
    return { status: result.status, out: result.stdout + result.stderr };
  };
  const global = run(['global', '--home', home, '--source-repo', sourceRoot, '--claude-config-dir', join(home, '.claude'),
    '--codex-home', join(home, '.codex'), ...flags]);
  const doctor = run(['doctor', '--machine', '--home', home, '--source-repo', sourceRoot, '--claude-config-dir', join(home, '.claude'),
    '--codex-home', join(home, '.codex'), ...flags]);
  const render = { home, global, doctor };
  rendered.set(key, render);
  return render;
}
const renderedPath = (render, name) => join(render.home, '.claude/agents', `${name}.md`);
// The linked file's text, or null when engine-sync linked nothing at that name.
function renderedText(render, name) {
  const path = renderedPath(render, name);
  try { lstatSync(path); } catch (error) { if (error.code === 'ENOENT') return null; throw error; }
  return readFileSync(path, 'utf8');
}
// One python process parses every text not parsed yet; a loop over many files hands them all first. A batch
// that fails records nothing, so parseFrontmatter reports the failure under its own file's name.
const parsedFrontmatter = new Map();
function parseAll(texts) {
  const unseen = [...new Set(texts)].filter((text) => !parsedFrontmatter.has(text));
  if (!unseen.length) return { status: 0 };
  const parsed = spawnSync('python3', ['-I', '-c',
    'import json,sys,yaml\nfor text in json.load(sys.stdin): print(json.dumps(yaml.safe_load(text.split("---", 2)[1])))'],
  { input: JSON.stringify(unseen), encoding: 'utf8' });
  if (parsed.status === 0)
    parsed.stdout.trimEnd().split('\n').forEach((line, index) => parsedFrontmatter.set(unseen[index], line));
  return parsed;
}
function parseFrontmatter(name, text) {
  const parsed = parsedFrontmatter.has(text) ? undefined : parseAll([text]);
  assert.ok(parsedFrontmatter.has(text), `${name}: frontmatter parser failed: ${parsed?.error ?? parsed?.stderr}`);
  return JSON.parse(parsedFrontmatter.get(text));
}
const bodyOf = (text) => text.split('---\n').slice(2).join('---\n').replace(/^\n+/, '');
const filesNamed = (dir, name) => {
  if (!existsSync(dir)) return [];
  return readdirSync(dir, { withFileTypes: true, recursive: true })
    .filter((entry) => entry.isFile() && [`${name}.md`, `${name}.toml`].includes(entry.name))
    .map((entry) => join(entry.parentPath ?? entry.path, entry.name));
};

test('the shipped variants render with zero errors with and without the gpt-agents capability', () => {
  for (const capabilities of [[CAPABILITY], []]) {
    const render = renderShipped(capabilities);
    const label = capabilities.length ? `--capability ${CAPABILITY}` : 'no capability';
    assert.equal(render.global.status, 0, `engine-sync global (${label}): ${render.global.out}`);
    assert.doesNotMatch(render.global.out, renderErrors, `engine-sync global (${label})`);
    assert.doesNotMatch(render.doctor.out, /SECTION-DRIFT/, `engine-sync doctor --machine (${label})`);
    for (const name of otherVariants) {
      assert.ok(renderedText(render, name), `${label}: ${name} was not rendered`);
      assert.equal(realpathSync(renderedPath(render, name)),
        join(render.home, 'source/templates/generated/agents', `${name}.md`),
        `${label}: ${name} must be rendered into the copied source tree`);
    }
  }
});

// No OpenCode role writes git, gitter included: Git writes are Claude's alone.
test('no OpenCode mirror, gitter included, holds a Git write permission', () => {
  const render = renderShipped([CAPABILITY]);
  const dir = join(render.home, '.config/opencode/agents');
  const files = readdirSync(dir).filter(file => file.endsWith('.md'));
  assert.ok(files.includes('gitter.md'), `gitter was not rendered into ${dir}`);
  const allowed = [];
  parseAll(files.map((file) => readFileSync(join(dir, file), 'utf8')));
  for (const file of files) {
    const fm = parseFrontmatter(file, readFileSync(join(dir, file), 'utf8'));
    if (fm.permission?.bash?.['git *'] === 'allow') allowed.push(file.slice(0, -3));
  }
  assert.deepEqual(allowed.sort(), [], `roles allowing git writes in ${dir}`);
  for (const name of ['gitter']) {
    const codex = readFileSync(join(render.home, '.codex/agents', `${name}.toml`), 'utf8');
    assert.doesNotMatch(codex, /^sandbox_mode\s*=/m, `${name}: sandbox inherit must emit no sandbox_mode`);
  }
});

// thinking-harder steers an agent whose frontmatter carries `effortControl`, and only a steered agent may press
// its buttons: exactly these Claude roles hold both; every other rendered agent and pcm neither.
const effortButtons = ['effort_up', 'effort_down', 'effort_auto'].map((tool) => `mcp__thinking-harder__${tool}`);
const effortAsk = 'mcp__thinking-harder__effort_ask';
const effortSteered = new Map([['documenter', true]]);
function assertEffortPermission(name, text) {
  const fm = parseFrontmatter(name, text);
  const tools = (fm.tools ?? '').split(',').map((tool) => tool.trim());
  const inheritsAll = fm.tools === undefined || tools.includes('*');
  const denied = new Set(fm.disallowedTools ?? []);
  const held = effortButtons.filter((button) => (inheritsAll || tools.includes(button)) && !denied.has(button));
  const want = effortSteered.get(name);
  if (want === undefined) {
    assert.equal(fm.effortControl, undefined, `${name}: steered by effortControl but not an approved role`);
    assert.deepEqual(held, [], `${name}: holds effort buttons`);
    return false;
  }
  assert.deepEqual(fm.effortControl, want, `${name}: effortControl`);
  assert.deepEqual(held, effortButtons, `${name}: must hold every effort button`);
  for (const button of inheritsAll ? [] : effortButtons)
    assert.equal(tools.filter((tool) => tool === button).length, 1, `${name}: must hold ${button} once; tools ${fm.tools}`);
  return true;
}

test('effort permission gate rejects an unapproved role inheriting every tool', () => {
  assert.throws(() => assertEffortPermission('unapproved', '---\nname: unapproved\n---\nRead.\n'), /holds effort buttons/);
  assert.throws(() => assertEffortPermission('unapproved', '---\nname: unapproved\ntools: "*"\n---\nRead.\n'), /holds effort buttons/);
  assert.equal(assertEffortPermission('unapproved', '---\nname: unapproved\ntools: Read, Bash\n---\nRead.\n'), false);
});

test('effort permission gate evaluates native exclusions without reducing inherited capabilities', () => {
  const exclusions = `disallowedTools: ${JSON.stringify(effortButtons)}\n`;
  for (const tools of ['', 'tools: "*"\n', `tools: Read, Bash, ${effortButtons.join(', ')}\n`]) {
    assert.equal(assertEffortPermission('unapproved', `---\nname: unapproved\n${tools}${exclusions}---\nRead.\n`), false);
  }
  for (const surviving of effortButtons) {
    const denied = effortButtons.filter((button) => button !== surviving);
    assert.throws(() => assertEffortPermission('unapproved', `---\nname: unapproved\ndisallowedTools: ${JSON.stringify(denied)}\n---\nRead.\n`));
  }
  assert.throws(() => assertEffortPermission('documenter', `---\nname: documenter\neffortControl: true\ndisallowedTools: [${effortButtons[0]}]\n---\nDocument.\n`));
});

// Every agent may ask for more effort: a fixed tools list names the ask once, no list inherits it.
function assertEffortAsk(name, text) {
  const fm = parseFrontmatter(name, text);
  assert.ok(!(fm.disallowedTools ?? []).includes(effortAsk), `${name}: denies ${effortAsk}`);
  if (fm.tools === undefined) return;
  const tools = fm.tools.split(',').map((tool) => tool.trim());
  if (tools.includes('*')) return;
  assert.equal(tools.filter((tool) => tool === effortAsk).length, 1, `${name}: must list ${effortAsk} once; tools ${fm.tools}`);
}

test('effort ask gate takes one listed ask or an inherited one, nothing else', () => {
  assertEffortAsk('a', `---\nname: a\ntools: Read, ${effortAsk}\n---\nRead.\n`);
  assertEffortAsk('a', '---\nname: a\n---\nRead.\n');
  assert.throws(() => assertEffortAsk('a', '---\nname: a\ntools: Read\n---\nRead.\n'), /must list/);
  assert.throws(() => assertEffortAsk('a', `---\nname: a\ntools: ${effortAsk}, ${effortAsk}\n---\nRead.\n`), /must list/);
  assert.throws(() => assertEffortAsk('a', `---\nname: a\ndisallowedTools: [${effortAsk}]\n---\nRead.\n`), /denies/);
});

test('every rendered Claude agent holds the effort ask', () => {
  const render = renderShipped([CAPABILITY]);
  const dir = join(render.home, '.claude/agents');
  const files = readdirSync(dir).filter((file) => file.endsWith('.md'));
  assert.ok(files.length > 0, `no agent rendered into ${dir}`);
  parseAll(files.map((file) => readFileSync(join(dir, file), 'utf8')));
  for (const file of files) assertEffortAsk(file.slice(0, -3), readFileSync(join(dir, file), 'utf8'));
});

test('effort buttons ride exactly the steered Claude roles, never another rendered agent or pcm', () => {
  const render = renderShipped([CAPABILITY]);
  const dir = join(render.home, '.claude/agents');
  const agents = [
    ...readdirSync(dir).filter((file) => file.endsWith('.md')).map((file) => [file.slice(0, -3), readFileSync(join(dir, file), 'utf8')]),
    ...['.claude/agents/pcm.md']
      .map((path) => [path, readFileSync(join(ROOT, path), 'utf8')]),
  ];
  const steered = [];
  parseAll(agents.map(([, text]) => text));
  for (const [name, text] of agents) {
    if (assertEffortPermission(name, text)) steered.push(name);
  }
  assert.deepEqual(steered.sort(), [...effortSteered.keys()].sort(), 'an approved steered role was not rendered');
});

// handoff-compaction registers two tools: a fixed tools list naming the plugin names both.
test('every shipped agent naming handoff-compaction holds handoff_compaction and look_back', () => {
  const dirs = ['templates/global/agents', 'templates/generated/agents', 'templates/project/agents', '.claude/agents'];
  let handing = 0;
  for (const dir of dirs.filter((relative) => existsSync(join(ROOT, relative)))) {
    for (const file of readdirSync(join(ROOT, dir)).filter((entry) => entry.endsWith('.md'))) {
      const tools = readFileSync(join(ROOT, dir, file), 'utf8').match(/^tools:(.*)$/m)?.[1] ?? '';
      if (!tools.includes('mcp__handoff-compaction__')) continue;
      handing++;
      for (const tool of ['mcp__handoff-compaction__handoff_compaction', 'mcp__handoff-compaction__look_back'])
        assert.ok(tools.includes(tool), `${dir}/${file}: names handoff-compaction but not ${tool}`);
    }
  }
  assert.ok(handing > 0, 'no shipped agent names a handoff-compaction tool: the scan read nothing');
});

test('canonical investigation and trace visibility stays separate from GPT helpers', () => {
  const render = renderShipped([CAPABILITY]);
  for (const [child, callers] of [
    ['transcript-reader', ['agent-investigator']],
  ]) {
    const text = renderedText(render, child);
    assert.ok(text, `${child}: no rendered helper`);
    assert.deepEqual(parseFrontmatter(child, text).visibility['visible-to'].include, callers);
  }
});
