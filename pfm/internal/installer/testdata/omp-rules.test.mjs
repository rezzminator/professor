// Runs professor-rules.ts over rule folders made here.

import assert from "node:assert/strict";
import { cpSync, mkdirSync, mkdtempSync, readFileSync, writeFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { test } from "node:test";

// Types are stripped here, so a bare `node --test` runs it too.
const source = readFileSync(new URL("../assets/omp/professor-rules.ts", import.meta.url), "utf8");
const { found, withRules } = await import(`data:text/javascript,${encodeURIComponent(stripTypeScriptTypes(source))}`);
const GLOBAL_RULES = new URL("../../../../templates/global/rules/", import.meta.url);

const MAIN = { kind: "main", name: "main" };
const TASK = { kind: "sub", name: "task" };

/** A home with a project in it, holding the rules given as path → text. */
const project = (rules) => {
	const home = mkdtempSync(join(tmpdir(), "rules-"));
	const cwd = join(home, "app");
	mkdirSync(cwd);
	for (const [path, text] of Object.entries(rules)) {
		mkdirSync(dirname(join(cwd, path)), { recursive: true });
		writeFileSync(join(cwd, path), text);
	}
	return { home, cwd };
};
const sent = ({ home, cwd }, agent = MAIN, prompt = ["base"]) => withRules(prompt, found(cwd, home), agent, cwd).join("\n");

test("a rule for every file stands whole, one for some files is a line naming them", () => {
	const text = sent(
		project({
			".claude/rules/door.md": "# One door\n\n- Go through it.\n",
			".claude/rules/web/ui.md": "---\npaths:\n  - 'app/**'\n  - \"src/*.{ts,tsx}\"\n---\n\n# Use tokens\n\n- No raw colour.\n",
			".claude/rules/flow.md": "---\npaths: [\"a/**\", \"b/{c,d}/**\"]\n---\n- Bare first line.\n",
		}),
	);
	assert.match(text, /^base\n<rules>\n[\s\S]*# One door\n\n- Go through it\./);
	assert.match(text, /matching `app\/\*\*`, `src\/\*\.\{ts,tsx\}`, read `\.claude\/rules\/web\/ui\.md`: Use tokens/);
	assert.match(text, /matching `a\/\*\*`, `b\/\{c,d\}\/\*\*`, read `\.claude\/rules\/flow\.md`: Bare first line\./);
	assert.doesNotMatch(text, /No raw colour/);
});

test("visible-to decides who gets a rule", () => {
	const at = project({
		".claude/rules/chat.md": "---\nvisible-to:\n  include: [\"main\"]\n---\nCHAT\n",
		".claude/rules/others.md": "---\nvisible-to:\n  exclude: [\"ma*\"]\n---\nOTHERS\n",
		".claude/rules/flights.md": "---\nvisible-to:\n  include: [\"flights:foreman\", \"flights:lander\"]\n---\nFLIGHTS\n",
	});
	assert.match(sent(at), /CHAT/);
	assert.doesNotMatch(sent(at), /OTHERS|FLIGHTS/);
	assert.match(sent(at, TASK), /OTHERS/);
	assert.doesNotMatch(sent(at, TASK), /CHAT|FLIGHTS/);
});

test("a rule AGENTS.md already holds comes once, one the agent must not see is cut from it", () => {
	const at = project({
		".claude/rules/a.md": "KEPT\n",
		".claude/rules/f.md": "---\nvisible-to:\n  include: [\"flights:foreman\"]\n---\nFLIGHTS\n",
		".claude/rules/p.md": "---\npaths: [\"x/**\"]\n---\n# Scoped\n",
	});
	const file = (blocks) => `<file path="AGENTS.md">\nHead\n\n${blocks.join("\n\n")}\n</file>\nTail`;
	const [a, f, p] = [
		"<!-- rule: .claude/rules/a.md -->\nKEPT",
		"<!-- rule: .claude/rules/f.md -->\nFLIGHTS",
		"<!-- rule: .claude/rules/p.md (path-scoped) -->\nBefore x/**, read it.",
	];
	assert.equal(sent(at, MAIN, [file([a, f, p])]), file([a, p]));
	assert.equal(sent(at, MAIN, [file([a, p, f])]), file([a, p]));
});

test("in a worktree inside its checkout the nearer copy counts, and only the chosen global rules come", () => {
	const at = project({ ".claude/rules/r.md": "OLD\n", ".worktrees/w/.claude/rules/r.md": "NEW\n" });
	cpSync(GLOBAL_RULES, join(at.home, ".claude", "rules"), { recursive: true });
	const text = sent({ home: at.home, cwd: join(at.cwd, ".worktrees", "w") });
	assert.match(text, /NEW/);
	assert.doesNotMatch(text, /OLD/);
	assert.match(text, /r\.jina\.ai[\s\S]*rm -rf|rm -rf[\s\S]*r\.jina\.ai/);
	assert.deepEqual(found(at.home, at.home).length, 2);
});

test("a folder without rules leaves the prompt as it was", () => {
	assert.equal(sent(project({})), "base");
});
