#!/usr/bin/env bash
# install-crosschat.sh {crosschat checkout}: puts a crosschat built from the checkout where pfm and the
# crosschat plugin's own launcher look: {crosschat home}/bin/{plugin version}/crosschat, behind the stable
# link {crosschat home}/bin/crosschat. {crosschat home} is $CROSSCHAT_HOME, else
# $HOME/.local/share/crosschat, as the launcher resolves it (plugins/crosschat/libexec/crosschat); its
# next start finds the build in its own slot and downloads nothing, so hooks and pfm run one binary.
#
# BROKEN STATE: a missing checkout, a relative CROSSCHAT_HOME, a failed build, a build that does not
# report its version, or a stable path that is not a link each exit 1 with a named line, the installed
# binary and the link left as they were.
set -euo pipefail

fail() { echo "install-crosschat: $*" >&2; exit 1; }

[ $# -eq 1 ] || { echo "usage: install-crosschat.sh {crosschat checkout}" >&2; exit 2; }
checkout=$1
manifest=$checkout/plugins/crosschat/.claude-plugin/plugin.json
[ -f "$checkout/go.mod" ] && [ -f "$manifest" ] ||
  fail "no crosschat checkout at $checkout — run git submodule update --init plugins/crosschat"
version=$(jq -er '.version | select(type == "string")' "$manifest") || fail "cannot read the version in $manifest"
[[ $version =~ ^[0-9]+\.[0-9]+\.[0-9]+([-+][0-9A-Za-z.-]+)?$ ]] || fail "invalid version '$version' in $manifest"
home=${CROSSCHAT_HOME:-${HOME:?HOME is unset}/.local/share/crosschat}
case "$home" in /*) ;; *) fail "CROSSCHAT_HOME must be absolute, not $home" ;; esac
link=$home/bin/crosschat
if [ -e "$link" ] && [ ! -L "$link" ]; then
  fail "$link is not a link (the user's own file?) — left as is, nothing built"
fi

if [ -L "$link" ] && [ -d "$link" ]; then
  fail "$link links to a directory — left as is, nothing built"
fi

slot=$home/bin/$version
[ ! -d "$slot/crosschat" ] || fail "$slot/crosschat is a directory — left as is, nothing built"
mkdir -p "$slot" && chmod 700 "$home" "$home/bin" "$slot" || fail "cannot prepare $slot"
build=$(mktemp "$slot/.build.XXXXXX") || fail "cannot stage a build in $slot"
next=$home/bin/.crosschat-link-$$
trap 'rm -f "$build" "$next"' EXIT
CGO_ENABLED=0 go -C "$checkout" build -ldflags "-X main.version=$version+host" -o "$build" ./cmd/crosschat ||
  fail "build FAILED — the installed crosschat is untouched"
reported=$("$build" version 2>&1) || fail "the build does not run ($reported) — the installed crosschat is untouched"
[ "$reported" = "crosschat $version+host" ] ||
  fail "the build reports '$reported', not crosschat $version+host — the installed crosschat is untouched"
# Renames on one filesystem: a running crosschat keeps its image, and a reader sees the old link or the new.
mv -f "$build" "$slot/crosschat" || fail "cannot move the build onto $slot/crosschat"
ln -s "$version/crosschat" "$next" && mv -f "$next" "$link" || fail "cannot move the stable link $link"
echo "installed: $slot/crosschat ($reported); $link -> $version/crosschat"
