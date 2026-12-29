#!/usr/bin/env bash
# Self-test for scripts/install-crosschat.sh: a build lands in the slot of the plugin's version, the stable
# link points at it, the plugin's own launcher then runs it without a download, and a refused install leaves
# the installed binary and link as they were. The fixture checkout is a throwaway Go module, built for real;
# the launcher is the plugin's own.
set -uo pipefail

ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
SUT="$ROOT/scripts/install-crosschat.sh"
SHTEST_TAG=pfm-install-crosschat-test
# shellcheck source=/dev/null
source "$ROOT/../scripts/shtest.sh"

GOENV=(GOCACHE="$(go env GOCACHE)" GOPATH="$(go env GOPATH)" GOTOOLCHAIN=local GOFLAGS=)
CHECKOUT="$T/checkout"
PLUGIN="$CHECKOUT/plugins/crosschat"
mkdir -p "$CHECKOUT/cmd/crosschat" "$PLUGIN/.claude-plugin" "$PLUGIN/libexec"
printf 'module example.invalid/crosschat\n\ngo 1.21\n' > "$CHECKOUT/go.mod"
cp "$ROOT/../plugins/crosschat/plugins/crosschat/libexec/crosschat" "$PLUGIN/libexec/crosschat"
setversion() { printf '{\n  "name": "crosschat",\n  "version": "%s"\n}\n' "$1" > "$PLUGIN/.claude-plugin/plugin.json"; }
setmain() {
  cat > "$CHECKOUT/cmd/crosschat/main.go" <<GO
package main

import "fmt"

var version = "dev"

func main() { fmt.Println("$1", version) }
GO
}
runsut() {
  local home=$1
  shift
  env -u CROSSCHAT_HOME "${GOENV[@]}" HOME="$home" "$@" bash "$SUT" "$CHECKOUT" > "$T/out" 2> "$T/err"
}
state() { readlink "$1/bin/crosschat"; "$1/bin/crosschat"; ls -A "$1/bin" "$1/bin"/*/; }

setversion 1.2.3
setmain crosschat
CH="$T/home/.local/share/crosschat"
if runsut "$T/home" && [ "$(state "$CH")" = "1.2.3/crosschat
crosschat 1.2.3+host
$CH/bin:
1.2.3
crosschat

$CH/bin/1.2.3/:
crosschat" ]; then
  ok 'the build is in its version slot behind the stable link, nothing else left'
else bad 'install' "$(cat "$T/out" "$T/err")" "$(state "$CH" 2>&1)"; fi

if [ "$(env -u CROSSCHAT_HOME -u CROSSCHAT_BIN HOME="$T/home" CROSSCHAT_RELEASE_BASE=file:///absent \
  sh "$PLUGIN/libexec/crosschat" version 2>&1)" = 'crosschat 1.2.3+host' ]; then
  ok "the plugin's launcher runs the installed build and downloads nothing"
else bad "plugin launcher"; fi

setversion 1.3.0-alpha
if runsut "$T/home" && [ "$(readlink "$CH/bin/crosschat")" = 1.3.0-alpha/crosschat ] &&
  [ "$("$CH/bin/crosschat")" = 'crosschat 1.3.0-alpha+host' ] && [ -x "$CH/bin/1.2.3/crosschat" ]; then
  ok 'a new version moves the link and keeps the slot before it'
else bad 'second version' "$(cat "$T/out" "$T/err")"; fi

if runsut "$T/other" CROSSCHAT_HOME="$T/moved" && [ "$("$T/moved/bin/crosschat")" = 'crosschat 1.3.0-alpha+host' ] &&
  [ ! -e "$T/other/.local" ]; then
  ok 'CROSSCHAT_HOME moves the install'
else bad 'CROSSCHAT_HOME' "$(cat "$T/out" "$T/err")"; fi

before=$(state "$CH")
refuse() {
  local label=$1 want=$2
  shift 2
  if ! runsut "$T/home" "$@" && [ "$(cat "$T/err")" = "install-crosschat: $want" ] && [ "$(state "$CH")" = "$before" ]; then
    ok "$label is refused, the install untouched"
  else bad "$label" "$(cat "$T/out" "$T/err")" "want: $want" "$(state "$CH" 2>&1)"; fi
}
refuse 'a relative CROSSCHAT_HOME' 'CROSSCHAT_HOME must be absolute, not here' CROSSCHAT_HOME=here
setmain imposter
refuse 'a build that is no crosschat' \
  "the build reports 'imposter 1.3.0-alpha+host', not crosschat 1.3.0-alpha+host — the installed crosschat is untouched"
setmain crosschat
setversion ../../escape
refuse 'a version that is no version' "invalid version '../../escape' in $PLUGIN/.claude-plugin/plugin.json"
setversion 1.3.0-alpha
printf 'package main\n\nfunc main() { broken }\n' > "$CHECKOUT/cmd/crosschat/main.go"
if ! runsut "$T/home" && grep -qx 'install-crosschat: build FAILED — the installed crosschat is untouched' "$T/err" &&
  [ "$(state "$CH")" = "$before" ]; then
  ok 'a failed build is refused, the install untouched'
else bad 'failed build' "$(cat "$T/out" "$T/err")"; fi
setmain crosschat

mkdir -p "$T/own/bin"
printf 'mine\n' > "$T/own/bin/crosschat"
if ! runsut "$T/home" CROSSCHAT_HOME="$T/own" && [ "$(cat "$T/own/bin/crosschat")" = mine ] &&
  [ "$(ls -A "$T/own/bin")" = crosschat ]; then
  ok "the user's own file at the stable path stays, nothing built"
else bad 'own file' "$(cat "$T/out" "$T/err")"; fi

mkdir -p "$T/dirslot/bin/1.3.0-alpha/crosschat"
if ! runsut "$T/home" CROSSCHAT_HOME="$T/dirslot" && [ "$(cat "$T/err")" = \
  "install-crosschat: $T/dirslot/bin/1.3.0-alpha/crosschat is a directory — left as is, nothing built" ] &&
  [ -z "$(ls -A "$T/dirslot/bin/1.3.0-alpha/crosschat")" ] && [ ! -e "$T/dirslot/bin/crosschat" ]; then
  ok 'a directory at the binary is refused, no link made'
else bad 'directory slot' "$(cat "$T/out" "$T/err")"; fi

mkdir -p "$T/dirlink/bin" "$T/target" && ln -s "$T/target" "$T/dirlink/bin/crosschat"
if ! runsut "$T/home" CROSSCHAT_HOME="$T/dirlink" && [ "$(cat "$T/err")" = \
  "install-crosschat: $T/dirlink/bin/crosschat links to a directory — left as is, nothing built" ] &&
  [ -z "$(ls -A "$T/target")" ] && [ ! -e "$T/dirlink/bin/1.3.0-alpha" ]; then
  ok 'a stable path linking to a directory is refused, nothing built'
else bad 'directory link' "$(cat "$T/out" "$T/err")"; fi

if ! bash "$SUT" "$T/absent" 2> "$T/err" && [ "$(cat "$T/err")" = \
  "install-crosschat: no crosschat checkout at $T/absent — run git submodule update --init plugins/crosschat" ]; then
  ok 'a missing checkout names the submodule step'
else bad 'missing checkout' "$(cat "$T/err")"; fi

shtest_end
