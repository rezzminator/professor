#!/usr/bin/env bash
# Port allocator fixtures: host occupancy is read through lsof (ss absent from PATH), faked at that seam.
set -uo pipefail
SOURCE_ROOT="${SOURCE_ROOT:-$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)}"
SUT="${1:-$SOURCE_ROOT/templates/project/scripts/alloc-ports.sh}"
SHTEST_TAG=alloc-ports
source "$SOURCE_ROOT/scripts/shtest.sh"
shtest_isolate_host
# A PATH holding the tools the script needs and the fake lsof, but no ss, so the lsof branch runs.
mkdir -p "$T/bin"
for tool in git awk sed tr sort uniq mkdir touch dirname cut grep mv rmdir sleep cat bash; do
  ln -s "$(command -v "$tool")" "$T/bin/$tool" || exit 2
done
# The fake lsof: without -w it warns about an offline network mount and exits 1 (the warning is on stderr,
# merged into the script's capture); with -w it is silent, exit 1 (no listener), unless a listener or a fault is set.
cat > "$T/bin/lsof" <<'FAKE'
#!/usr/bin/env bash
if [[ "${LSOF_FAULT:-0}" == 1 ]]; then echo 'lsof: fixture fault' >&2; exit 2; fi
if [[ " $* " == *" -iTCP:${LSOF_LISTEN_PORT:-none} "* ]]; then echo 'node 1 u 3u IPv4 TCP *:LISTEN'; exit 0; fi
if [[ " $* " != *' -w '* ]]; then
  echo "lsof: WARNING: can't stat() nfs file system /Volumes/offline" >&2
  echo '      Output information may be incomplete.' >&2
fi
exit 1
FAKE
chmod +x "$T/bin/lsof"
seq=0
fixture() {
  seq=$((seq + 1)); repo="$T/repo $seq"
  mkdir -p "$repo/.claude/scripts"
  /usr/bin/git init -q -b main "$repo" || exit 2
  sed 's/^PROJECTS=($/PROJECTS=(app/' "$SUT" > "$repo/.claude/scripts/alloc-ports.sh" || exit 2
}
alloc() { (cd "$repo" && env PATH="$T/bin" "$@" bash .claude/scripts/alloc-ports.sh alloc wt1) > "$T/out" 2> "$T/err"; rc=$?; out="$(cat "$T/out")"; err="$(cat "$T/err")"; }
fixture
alloc
if [[ "$rc" -eq 0 && "$out" == 'APP_PORT=3001' && "$(cat "$repo/.worktrees/.ports")" == 'wt1 3001' && -z "$err" ]]; then
  ok "alloc: lsof's network-mount warning is not a failed inspection; the first free slot is allocated"
else bad "alloc: lsof's network-mount warning is not a failed inspection; the first free slot is allocated" "rc=$rc; out=$out; err=$err"; fi
fixture
alloc LSOF_LISTEN_PORT=3001
if [[ "$rc" -eq 0 && "$out" == 'APP_PORT=3002' && "$(cat "$repo/.worktrees/.ports")" == 'wt1 3002' ]]; then
  ok 'alloc: a port with a host listener is skipped for the next slot'
else bad 'alloc: a port with a host listener is skipped for the next slot' "rc=$rc; out=$out; err=$err"; fi
fixture
alloc LSOF_FAULT=1
if [[ "$rc" -eq 1 && -z "$out" && "$err" == 'Error: could not inspect TCP listener occupancy for port 3001 with lsof: lsof: fixture fault' ]]; then
  ok 'alloc: an lsof failure that is not an empty no-listener answer stops the allocation'
else bad 'alloc: an lsof failure that is not an empty no-listener answer stops the allocation' "rc=$rc; out=$out; err=$err"; fi
shtest_end
