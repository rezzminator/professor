// Package claudelaunch owns the registry and rendering of managed Claude launches.
//
// Entry points: Render, Parse, Resolve, WriteResolved, RenderHeadless. Files, one line each:
//   - knobs.go is the launch registry: every flag, env value and --settings key a Claude chat starts with.
//   - defaults.go loads defaults.json: the plain settings every launch carries, the registry values install sets,
//     and the effective settings and env claude.settings lays over them; defaults_user_settings.go the
//     settings install also writes into each account's settings.json (UserSettingDefaults).
//   - render.go renders one managed launch (Render) and checks an account's config dir.
//   - env_text.go reads a settings env value as its text (EnvText, ScalarEnvText) and a --settings env block.
//   - owner_settings.go folds the project's and the account's claude.settings and the caller's --settings into the
//     launch's one.
//   - kind.go is the one rule for what a Claude command line starts: a chat, a headless session or a command.
//   - parse.go decodes a Claude command line; remote_control.go reapplies Remote Control to argv;
//     kept_choices.go reads a recorded one for the person's own choices, which a relaunch keeps;
//     permission_cap.go holds a restore to the permissions the chat had.
//   - resolve.go reports each registry row's value and winning source; resolve_extra.go the claude.settings
//     no row names, and writes both as `pfm config claude` shows them.
//   - headless.go renders per-run preferences of a headless launch.
//   - hooks.go is the hook templates a launch registers; mcpfile.go writes the MCP config file.
//   - configdir.go inspects an account's config dir and the login default's sentinel.
//   - cost.go arms the cost ledger's OpenTelemetry exporters.
//   - fullscreen.go, theme.go and shell.go decide the fullscreen, theme pin and launch shell; login_path.go
//     merges in the login shell's PATH entries a launch lacks; login_path_cache.go holds each shell's answer;
//     login_environment.go builds the clean login environment and home folder the probe runs with.
//   - session_env.go is a session's plugin values and shell; probe.go isolates the doctor's capture.
//   - skill_choices.go leaves a skill the user set in Claude Code's settings files out of the shipped
//     skillOverrides.
//   - plugin_log_env.go reads each account's PLUGIN_LOG_DIR (ReadPluginLogEnv) and the assignment a Codex or
//     OpenCode launch adds so its plugins log where the Claude chats do (PluginLogEnv).
package claudelaunch

// LaunchPassThroughEnv at "1" makes pfm's Claude launcher (`pfm internal launch`, behind the claude shim)
// exec the real binary in place instead of placing the chat: a launch in a terminal pfm does not own
// (crosschat's tmux) stays there rather than moving into a pfm seat.
const LaunchPassThroughEnv = "PFM_LAUNCH_PASSTHROUGH"
