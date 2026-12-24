// The folder this host's Claude accounts log their plugins under, for every
// OpenCode chat, typed by hand or opened by pfm: OpenCode hands its own
// environment to each MCP server it starts, after its plugins loaded, and the
// plugins in this process read the same one. A value the chat started with
// wins, as does one set in an MCP server's own `environment`.
const PLUGIN_LOG_DIR = "__PLUGIN_LOG_DIR__"

export const PfmPluginLogDir = async () => {
  if (!process.env.PLUGIN_LOG_DIR) process.env.PLUGIN_LOG_DIR = PLUGIN_LOG_DIR
  return {}
}
