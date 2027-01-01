/// <reference lib="es2024.promise" />
/// <reference lib="es2025.promise" />

// The installed extension runs inside omp's Bun process, not the plugin's Node hooks worker.
declare const Bun: {
	stringWidth(text: string): number;
	hash(text: string): bigint;
	stripANSI(text: string): string;
	sleep(ms: number): Promise<void>;
	color(text: string, format: "ansi-16m" | "ansi-256"): string | null;
};

declare module "@oh-my-pi/pi-coding-agent/cli/flag-tables" {
	export function restartArgv(argv: string[], drop?: Readonly<Record<string, true>>): string[];
}
declare module "@oh-my-pi/pi-coding-agent/utils/program-resume" {
	export function buildResumeArgv(sessionFile: string | undefined, cwd: string, options?: { launchArgs?: string[] }): string[];
}
declare module "@oh-my-pi/pi-coding-agent/utils/clipboard" {
	export function copyToClipboard(text: string): Promise<void>;
}
declare module "@oh-my-pi/pi-utils/dirs" {
	export function profileOwningPath(path: string): string | undefined;
	export function setAgentDir(path: string): void;
}

// mouse.ts describes the combined surface and checks it against the active screen.
declare module "@oh-my-pi/pi-tui/term/transcript-pointer";
declare module "@oh-my-pi/pi-tui/term/transcript-cells";
declare module "@oh-my-pi/pi-tui/term/widgets";
declare module "@oh-my-pi/pi-tui/term/widgets/editor";
declare module "@oh-my-pi/pi-tui/term/painters/editor";
declare module "@oh-my-pi/pi-tui/reactive";
declare module "@oh-my-pi/pi-tui/text/width";
declare module "@oh-my-pi/pi-tui/text/latex";
declare module "@oh-my-pi/pi-tui/text/markdown/index";
declare module "@oh-my-pi/pi-tui/text/markdown/inline";
declare module "@oh-my-pi/pi-tui/text/markdown/lexer";
declare module "@oh-my-pi/pi-tui/jsx-runtime";
declare module "@oh-my-pi/pi-coding-agent/atoms";

// pfm creates the loader at install time. newchat.ts gets its API type from the plugin.
declare module "*professor-handoff-compaction.ts";
