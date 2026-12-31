// A command named inside a message works as one typed at its start: omp expands a command file only where the message
// begins with its name.
// Installed by `pfm install` as {omp home}/extensions/professor-commands.ts; edit the
// source in the Professor clone (pfm/internal/installer/assets/omp/), never the copy.
//
// It adds no word of its own: the message, whole, becomes what follows the command's name.

/** The commands meant for the middle of a sentence. One that ends or removes something is never here: a mention would run it. */
const ANYWHERE = ["iterative-improvement"];
const NAMED = new RegExp(`\\s/(${ANYWHERE.join("|")})(?![\\w/:-]|\\.\\w)`);

/** The message as omp takes a command, or undefined where it names none or already begins with one. */
export const invoked = (text: string): string | undefined => {
	const words = text.trim();
	const name = /^[/!$]/.test(words) ? undefined : NAMED.exec(words)?.[1];
	return name && `/${name} ${words}`;
};

type Api = { on(event: "input", handler: (event: { text: string }, ctx: { agent: { kind: "main" | "sub" } }) => { text: string } | undefined): void };

export default function (pi: Api): void {
	pi.on("input", ({ text }, ctx) => {
		const command = ctx.agent.kind === "main" ? invoked(text) : undefined;
		return command === undefined ? undefined : { text: command };
	});
}
