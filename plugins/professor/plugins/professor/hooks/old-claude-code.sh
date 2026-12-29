#!/bin/sh
# old-claude-code.sh PLUGIN MINIMUM — says once at a chat's start that this Claude Code is older than the plugin needs.
# A settings hook, so it runs where the plugin's own module does not load. The version is the one Claude Code names in
# AI_AGENT (claude-code_2-1-354_harness), else what `claude --version` prints; one that cannot be read is said on stderr.
# shortcut: the `claude` on PATH may be another install than the running one; only releases before 2.1.231 set no AI_AGENT.
plugin=$1 minimum=$2
have=$(printf '%s\n' "$AI_AGENT" | sed -n 's/^claude-code_\([0-9][0-9]*\)-\([0-9][0-9]*\)-\([0-9][0-9]*\)_.*/\1.\2.\3/p')
[ -n "$have" ] || have=$(claude --version 2>/dev/null </dev/null | sed -n 's/^\([0-9][0-9]*\.[0-9][0-9]*\.[0-9][0-9]*\).*/\1/p')
[ -n "$have" ] || { echo "$plugin: could not read this Claude Code's version; the plugin needs $minimum or later" >&2; exit 0; }
rank() ( IFS=.; set -- $1; echo $(($1 * 1000000 + $2 * 1000 + $3)) )
[ "$(rank "$have")" -ge "$(rank "$minimum")" ] || printf '{"systemMessage": "%s needs Claude Code %s or later, this is %s: run claude update, then start a new chat."}\n' "$plugin" "$minimum" "$have"
