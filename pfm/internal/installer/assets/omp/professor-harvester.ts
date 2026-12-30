// Harvester for omp: the sources omp's own `read` cannot get. `harvest` reads them, `find_works` finds papers and books.
// omp's `read` and `web_search` cover ordinary pages, local files, scans and web search, so harvester's own tools for those stay out.
// Installed by `pfm install` as {omp home}/extensions/professor-harvester.ts; edit the
// source in the Professor clone (pfm/internal/installer/assets/omp/), never the copy.
//
// TEXT is every word this file puts before a model beside harvester's results. Harvester's errors name its Claude Code
// tools; `reason` leaves those sentences out.
//
// Without harvester on this machine the file registers nothing.

import { spawn } from "node:child_process";
import { existsSync } from "node:fs";
import { readFile } from "node:fs/promises";
import { homedir } from "node:os";
import { join } from "node:path";
import { createInterface } from "node:readline";

/** Characters of text one answer shows, shared by its sources. The rest is read from the file. */
const SHOWN = 24_000;
const MOST = 10;

export const TEXT = {
	harvest:
		"Get the full text of a source `read` cannot: a paper or book, where `read` finds only the abstract; a page that blocks `read` or whose comment thread `read` cuts short. It can take minutes, so take `read` first for an ordinary page, and for an arXiv paper `read` arxiv.org/pdf/{id}. Each text is saved to a file; you get its path and its start.",
	sources: "Each a DOI, PMID, PMCID, ISBN or URL. For a paper, its id gets more than its publisher's page.",
	find: "Find papers and books by title or topic. Gives the id `harvest` takes.",
	query: "A title, or words from it, an author, a topic.",
	more: (path: string, line: number, last: number) => `[Lines ${line}-${last} are not shown. Go on with read ${path}:${line}-:raw]`,
	gaps: "missing or uncertain: ",
	layout: (pages: number) => `${pages} PDF ${pages === 1 ? "page" : "pages"} may lack a few words or their layout`,
	failed: "failed: ",
	none: "Nothing found.",
	silent: (names: string) => `Did not answer, so works may be missing: ${names}`,
};

// The parts of omp's extension API this file uses. omp ships no types an installed file can import.
type Schema = { describe(text: string): Schema; min(n: number): Schema; max(n: number): Schema };
type Result = { content: { type: "text"; text: string }[]; isError?: boolean };
type Ran = { stdout: string; stderr: string; code: number };
type Api = {
	zod: { object(shape: Record<string, Schema>): unknown; array(item: Schema): Schema; string(): Schema };
	exec(command: string, args: string[], options: { signal?: AbortSignal; cwd: string }): Promise<Ran>;
	registerTool(tool: {
		name: string; label: string; description: string; parameters: unknown; loadMode: "essential"; approval: "read";
		execute(id: string, params: never, signal: AbortSignal | undefined, update: unknown, ctx: { cwd: string }): Promise<Result>;
	}): void;
};
type Sources = { urls: string[]; publications: string[] };
type Found = {
	candidates?: { handle: string; title: string; authors?: string; year?: number; type?: string; open_access?: boolean }[];
	sources?: { source: string; status: string; error?: string }[];
};

const say = (text: string, isError = false): Result => ({ content: [{ type: "text", text }], ...(isError && { isError }) });

/** A harvester error without the sentences that send the model to tools it does not have here. */
export function reason(error: string): string {
	const kept = error.split(/(?<=\.)\s+(?=[A-Z])/).filter(part => !/\bsearch_(web|literature)\b|\bread \((urls|files|publications)\)/.test(part));
	return kept.join(" ") || error;
}

/** What a text lacks. The converter reports each PDF page by itself; those become one count. */
export function gaps(all: readonly string[]): string {
	const pages = new Set<string>();
	const rest = all.filter(gap => {
		const page = /^PDF page (\d+): /.exec(gap)?.[1];
		if (page) pages.add(page);
		return !page;
	});
	if (pages.size) rest.push(TEXT.layout(pages.size));
	return rest.join("; ");
}

/** The start of a saved text, whole lines within `room`, past harvester's own header, and how to go on. */
export function start(saved: string, path: string, room: number): string {
	const lines = saved.trimEnd().split("\n");
	let from = 0;
	if (lines[0] === "---") from = lines.indexOf("---", 1) + 1;
	while (from < lines.length && (!lines[from]!.trim() || lines[from]!.startsWith("_Converter gap: "))) from++;
	let to = from;
	for (let used = 0; to < lines.length; to++) {
		used += lines[to]!.length + 1;
		if (used > room) break;
	}
	if (to === lines.length) return lines.slice(from).join("\n");
	// A first line longer than the room is shown cut, and read again whole from the file.
	const shown = to > from ? lines.slice(from, to).join("\n") : lines[from]!.slice(0, room);
	return `${shown}\n${TEXT.more(path, to + 1, lines.length)}`;
}

/** Sorts sources into the inputs of harvester's `read`: a link to a DOI is the work, not a page. */
export function sort(sources: readonly string[]): Sources {
	const page = (source: string) => /^https?:/i.test(source) && !/^https?:\/\/(dx\.)?doi\.org\//i.test(source);
	return { urls: sources.filter(page), publications: sources.filter(source => !page(source)) };
}

/** One call of harvester's MCP server, as Claude Code makes it: its daemon works on all sources at once and keeps its converters warm. */
function call(binary: string, args: object, signal: AbortSignal | undefined, cwd: string): Promise<string> {
	return new Promise((done, fail) => {
		const server = spawn(binary, ["mcp"], { cwd, signal, stdio: ["pipe", "pipe", "ignore"] });
		const send = (message: object) => server.stdin.write(`${JSON.stringify({ jsonrpc: "2.0", ...message })}\n`);
		server.on("error", fail);
		server.stdin.on("error", fail);
		server.on("exit", code => fail(new Error(`harvester: exit ${code}`)));
		createInterface({ input: server.stdout }).on("line", line => {
			const { id, result, error } = JSON.parse(line) as {
				id?: number; result?: { content?: { text?: string }[] }; error?: { message: string };
			};
			if (error) fail(new Error(error.message));
			else if (id === 1) {
				send({ method: "notifications/initialized" });
				send({ id: 2, method: "tools/call", params: { name: "read", arguments: args } });
				return;
			} else if (id === 2) done((result?.content ?? []).map(block => block.text ?? "").join("\n\n"));
			else return;
			server.stdin.end();
			server.kill();
		});
		send({ id: 1, method: "initialize", params: { protocolVersion: "2025-06-18", capabilities: {}, clientInfo: { name: "omp", version: "1" } } });
	});
}

/** A block of harvester's answer: `=== [n/N] {source}`, then its file and what it lacks, or its error. */
export function parse(block: string): { head: string; path?: string; error?: string; lacks?: string } {
	const [head = "", ...lines] = block.split("\n");
	const after = (label: string) => lines.find(line => line.startsWith(label))?.slice(label.length);
	return {
		head: head.replace(/\[\d+\/\d+\] /, ""), path: lines.find(line => line.startsWith("/")),
		error: after("error: "), lacks: after("partial: "),
	};
}

export default function (pi: Api) {
	const binary = join(process.env.HARVESTER_HOME || join(homedir(), ".local/share/harvester"), "bin/harvester");
	if (!existsSync(binary)) return;

	pi.registerTool({
		name: "harvest", label: "Harvest", description: TEXT.harvest, loadMode: "essential", approval: "read",
		parameters: pi.zod.object({
			sources: pi.zod.array(pi.zod.string()).min(1).max(MOST).describe(TEXT.sources),
		}),
		async execute(_id, { sources }: { sources: string[] }, signal, _update, { cwd }) {
			const answer = await call(binary, { ...sort(sources), include_content: false }, signal, cwd);
			const items = answer.split(/\n\n(?==== \[\d+\/\d+\] )/).map(parse);
			const got = items.filter(item => item.path).length;
			const room = Math.floor(SHOWN / Math.max(got, 1));
			const blocks = await Promise.all(
				items.map(async ({ head, path, error, lacks }) => {
					if (error || !path) return `${head}\n${TEXT.failed}${reason(error ?? "no text")}`;
					const missing = lacks ? `${TEXT.gaps}${gaps(lacks.split("; "))}\n` : "";
					return `${head}\n${path}\n${missing}\n${start(await readFile(path, "utf8"), path, room)}`;
				}),
			);
			return say(blocks.join("\n\n"), !got);
		},
	});

	pi.registerTool({
		name: "find_works", label: "Find works", description: TEXT.find, loadMode: "essential", approval: "read",
		parameters: pi.zod.object({ query: pi.zod.string().describe(TEXT.query) }),
		async execute(_id, { query }: { query: string }, signal, _update, { cwd }) {
			// `--` keeps a query that starts with a dash from being read as a flag.
			const ran = await pi.exec(binary, ["search", "--json", "--", query], { signal, cwd });
			signal?.throwIfAborted();
			if (!ran.stdout.trim()) throw new Error(ran.stderr.trim().split("\n").at(-1) || `harvester: exit ${ran.code}`);
			const { candidates, sources } = JSON.parse(ran.stdout) as Found;
			// harvester stops waiting for side catalogues once the main ones answered; that is no failure.
			const silent = (sources ?? [])
				.filter(({ status, error }) => status !== "answered" && !error?.startsWith("not waited for"))
				.map(({ source }) => source);
			const lines = (candidates ?? []).map(work =>
				[work.handle, work.title, work.authors, work.year, work.type, work.open_access && "open access"].filter(Boolean).join(" · "),
			);
			if (!lines.length) lines.push(TEXT.none);
			if (silent.length) lines.push("", TEXT.silent(silent.join(", ")));
			return say(lines.join("\n"));
		},
	});
}
