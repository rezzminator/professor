// Node takes no import without its file's extension; omp's loader does, and the plugin's files are written for it.
// Both the --import that registers the hook and, in its own thread, the hook. The pinned Node has no registerHooks yet.
import { register } from "node:module";
import { isMainThread } from "node:worker_threads";

if (isMainThread) register(import.meta.url);

export async function resolve(specifier, context, next) {
	try {
		return await next(specifier, context);
	} catch (error) {
		if (error.code !== "ERR_MODULE_NOT_FOUND" || !specifier.startsWith(".")) throw error;
		return next(`${specifier}.ts`, context);
	}
}
