// Brings a project's `.claude/rules/` to omp, which reads none of them.
// Installed by `pfm install` as {omp home}/extensions/professor-rules.ts; edit the
// source in the Professor clone (pfm/internal/installer/assets/omp/), never the copy.
//
// A rule without `paths:` stands whole in the system prompt; one with `paths:` is a line saying when to read it.
// `visible-to:` picks the agents a rule reaches. A generated AGENTS.md may already hold some rules, each under
// `<!-- rule: {path} -->`: those are not added twice, and one this agent must not see is cut.
// The section is made once per folder: a rule edited while a chat runs would otherwise throw its whole cache away.

import { existsSync, readdirSync, readFileSync } from "node:fs";
import { homedir } from "node:os";
import { basename, dirname, join, relative } from "node:path";

/** The only rules of `~/.claude/rules` that omp gets: the owner chose them one by one. */
const GLOBAL = ["rm-rf-absolute-path.md", "web-requests.md"];

export type Rule = { path: string; paths: string[]; include: string[]; exclude: string[]; body: string };
type Agent = { kind: "main" | "sub"; name: string };

/** The strings of a frontmatter list, inline or one a line. */
const list = (head: string, key: string): string[] => {
	const value = new RegExp(`^[ \\t]*${key}:(.*(?:\\n[ \\t]*-.*)*)`, "m").exec(head)?.[1].trim() ?? "";
	const items = value.startsWith("[") ? value.replace(/^\[|\]$/g, "").split(/,(?![^{]*\})/) : value.split(/^[ \t]*-/m);
	return items.map((item) => item.trim().replace(/^(["'])(.*)\1$/, "$2")).filter(Boolean);
};

export const parse = (path: string, text: string): Rule => {
	const head = /^---\r?\n([\s\S]*?)\r?\n---(?:\r?\n|$)/.exec(text);
	const [paths, include, exclude] = ["paths", "include", "exclude"].map((key) => list(head?.[1] ?? "", key));
	return { path, paths, include, exclude, body: text.slice(head?.[0].length ?? 0).trim() };
};

const reaches = (rule: Rule, agent: Agent): boolean => {
	const name = agent.kind === "main" ? "main" : agent.name;
	const named = (patterns: string[]) =>
		patterns.some((pattern) => new RegExp(`^${pattern.split("*").map((part) => part.replace(/[^\w:-]/g, "\\$&")).join(".*")}$`, "i").test(name));
	return (rule.include.length === 0 || named(rule.include)) && !named(rule.exclude);
};

/** The project's rules from `cwd` up to the home folder; of two with one name the nearer counts, as in a worktree inside its checkout. */
export const found = (cwd: string, home = homedir()): Rule[] => {
	const rules = new Map<string, Rule>();
	const add = (folder: string, names: string[]) => {
		for (const name of names) if (!rules.has(name)) rules.set(name, parse(join(folder, name), readFileSync(join(folder, name), "utf8")));
	};
	for (let at = cwd; at !== home && at !== dirname(at); at = dirname(at)) {
		const folder = join(at, ".claude", "rules");
		if (existsSync(folder)) add(folder, (readdirSync(folder, { recursive: true }) as string[]).filter((name) => name.endsWith(".md")).sort());
	}
	const folder = join(home, ".claude", "rules");
	add(folder, GLOBAL.filter((name) => existsSync(join(folder, name))));
	return [...rules.values()];
};

const MARK = "<!-- rule: ";
const marked = (block: string, rule: Rule): boolean => basename(block.slice(0, block.search(/ \(path-scoped\)| -->/))) === basename(rule.path);

/** The system prompt with the rules this agent gets. */
export const withRules = (prompt: string[], rules: Rule[], agent: Agent, cwd: string): string[] => {
	const hidden = rules.filter((rule) => !reaches(rule, agent));
	const there = new Set<Rule>();
	const kept = prompt.map((part) => {
		const [before, ...blocks] = part.split(MARK);
		return blocks.reduce((text, block) => {
			for (const rule of rules) if (marked(block, rule)) there.add(rule);
			if (!hidden.some((rule) => marked(block, rule))) return text + MARK + block;
			const end = block.indexOf("\n</file>"); // the last block of a file is followed by the rest of the prompt
			return end === -1 ? text : text.trimEnd() + block.slice(end);
		}, before);
	});
	const added = rules
		.filter((rule) => !hidden.includes(rule) && !there.has(rule))
		.map((rule) => {
			if (rule.paths.length === 0) return rule.body;
			const file = relative(cwd, rule.path);
			const title = rule.body.split("\n", 1)[0].replace(/^(#+|-) /, "");
			return `- Before working on a file matching ${rule.paths.map((path) => `\`${path}\``).join(", ")}, read \`${file.startsWith("..") ? rule.path : file}\`: ${title}`;
		});
	return added.length === 0 ? kept : [...kept, `<rules>\nThe owner's rules for this project; they bind like its context files.\n\n${added.join("\n\n")}\n</rules>`];
};

type Api = {
	on(
		event: "before_agent_start",
		handler: (event: { systemPrompt: string[] }, ctx: { cwd: string; agent: Agent }) => { systemPrompt: string[] },
	): void;
};

export default function (pi: Api): void {
	const read = new Map<string, Rule[]>();
	pi.on("before_agent_start", ({ systemPrompt }, { cwd, agent }) => {
		const rules = read.get(cwd) ?? found(cwd);
		read.set(cwd, rules);
		return { systemPrompt: withRules(systemPrompt, rules, agent, cwd) };
	});
}
