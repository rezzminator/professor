// crosschat's own OpenCode plugin, for every OpenCode chat, typed by hand or
// opened by pfm: loaded from the copy Claude Code installed, looked up at each
// start, so an updated crosschat is the one that runs. No installed copy is no
// plugin; a copy that does not load is OpenCode's to log.
import fs from "node:fs"
import path from "node:path"
import { pathToFileURL } from "node:url"

const INSTALLED_PLUGINS = "__INSTALLED_PLUGINS__"

export const PfmCrosschat = async (input) => {
  if (!fs.existsSync(INSTALLED_PLUGINS)) return {}
  const copies = JSON.parse(fs.readFileSync(INSTALLED_PLUGINS, "utf8")).plugins?.["crosschat@professor"] ?? []
  const copy = copies.find((entry) => entry.scope === "user") ?? copies[0]
  if (!copy) return {}
  const { CrosschatPlugin } = await import(pathToFileURL(path.join(copy.installPath, "opencode.js")).href)
  return CrosschatPlugin(input)
}
