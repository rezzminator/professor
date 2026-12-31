// crosschat's own OpenCode plugin, for every OpenCode chat, typed by hand or
// opened by pfm: loaded from the copy Claude Code runs, looked up at each
// start, so an updated crosschat is the one that runs. No installed copy is no
// plugin; a copy that does not load is OpenCode's to log.
import fs from "node:fs"
import path from "node:path"
import { pathToFileURL } from "node:url"

const INSTALLED_PLUGINS = "__INSTALLED_PLUGINS__"

const readJSON = (file) => JSON.parse(fs.readFileSync(file, "utf8"))

// A plugin of a directory marketplace runs in place from that directory: its
// installPath is a snapshot, renewed only when the version changes.
const inPlace = () => {
  const known = path.join(path.dirname(INSTALLED_PLUGINS), "known_marketplaces.json")
  const source = fs.existsSync(known) ? readJSON(known).professor?.source : undefined
  if (source?.source !== "directory") return undefined
  const { plugins } = readJSON(path.join(source.path, ".claude-plugin", "marketplace.json"))
  const listed = plugins.find((plugin) => plugin.name === "crosschat")?.source
  return typeof listed === "string" ? path.join(source.path, listed) : undefined
}

export const PfmCrosschat = async (input) => {
  if (!fs.existsSync(INSTALLED_PLUGINS)) return {}
  const copies = readJSON(INSTALLED_PLUGINS).plugins?.["crosschat@professor"] ?? []
  const copy = copies.find((entry) => entry.scope === "user") ?? copies[0]
  if (!copy) return {}
  const { CrosschatPlugin } = await import(pathToFileURL(path.join(inPlace() ?? copy.installPath, "opencode.js")).href)
  return CrosschatPlugin(input)
}
