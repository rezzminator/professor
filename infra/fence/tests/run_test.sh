#!/usr/bin/env bash
# run_test.sh — infra/fence/journey/run.sh against a docker that plays the machine: what the machine is
# booted with and the suite compiled with, whose pfm logs and counters travel with the results, and which run dirs of
# earlier runs a run leaves.
set -uo pipefail
SHTEST_TAG=journey-run-test
# shellcheck source=../../../scripts/shtest.sh
source "$(dirname -- "${BASH_SOURCE[0]}")/../../../scripts/shtest.sh"
REPO_ROOT="$(cd "$(dirname -- "${BASH_SOURCE[0]}")/../../.." && pwd -P)"
shtest_isolate_host

FXNAME="journeyfx-$$"
R="$T/$FXNAME" RUNS="/tmp/$FXNAME/journey"
shtest_clean_also "/tmp/$FXNAME"
mkdir -p "$R/infra" "$R/scripts" "$R/pfm" "$T/bin"
cp -R "$REPO_ROOT/infra/fence" "$R/infra/"
cp "$REPO_ROOT/scripts/platform.sh" "$R/scripts/"
printf 'module fixture\n\ngo 1.99.0\n' >"$R/pfm/go.mod"
git -C "$R" init -q

# The machine: its owner, and the host's user whose home the tree's mount path puts beside it.
for home in tester host; do
  mkdir -p "$T/machine/home/$home/.professor/tmp/logs/pfm" "$T/machine/home/$home/.local/state/pfm/log"
  echo "$home clone" >"$T/machine/home/$home/.professor/tmp/logs/pfm/pfm.jsonl"
  echo "$home state" >"$T/machine/home/$home/.local/state/pfm/log/pfm.jsonl"
done
mkdir -p "$T/machine/coverage" "$T/machine/home/tester/.local/state/crosschat/logs"
echo 'tester messages' >"$T/machine/home/tester/.local/state/crosschat/crosschat.db"
echo 'tester errors' >"$T/machine/home/tester/.local/state/crosschat/logs/errors.jsonl"
cat >"$T/bin/docker" <<'STUB'
#!/usr/bin/env bash
printf '%s\n' "$*" >>"$STUB_LOG"
case "$*" in
  "run -d "*) for a in "$@"; do case "$a" in *:/artifacts) printf '%s' "${a%:/artifacts}" >"$STUB_DIR/artifacts" ;; esac; done ;;
  "run --rm --network none --entrypoint rm -v $STUB_RUNS:/runs "*) /bin/rm -rf "$STUB_RUNS/${!###*/}" ;;
  "ps --format "*) cat "$STUB_DIR/up" 2>/dev/null; exit "${STUB_PS_RC:-0}" ;;
  *is-system-running*) echo "running active" ;;
  *" test -tags journey "*)
    printf 'path\tverdict\twall_s\town_s\nroot\tPASS\t10.000\t1.000\n' >"$(cat "$STUB_DIR/artifacts")/steps.tsv"
    printf 'elapsed_s\tpid\tcpu_s\tcommand\n' >"$(cat "$STUB_DIR/artifacts")/cpu.tsv"
    echo counters >"$STUB_DIR/coverage/covcounters.1"
    exit "${STUB_SUITE_RC:-0}" ;;
  "exec -u 0 "*" bash -c "*)
    shift 4
    args=("${@//\/artifacts/$(cat "$STUB_DIR/artifacts")}")
    args=("${args[@]/#\/coverage/$STUB_DIR/coverage}")
    exec "${args[@]//\/home\//$STUB_DIR/home/}" ;;
esac
exit 0
STUB
# rm refuses the path STUB_RM_REFUSES, as for a file the machine's root owns.
cat >"$T/bin/rm" <<'STUB'
#!/bin/sh
for a in "$@"; do [ "$a" != "${STUB_RM_REFUSES:-}" ] || exit 1; done
exec /bin/rm "$@"
STUB
# cp refuses the source STUB_CP_REFUSES, as for a log the machine's copy cannot read.
cat >"$T/bin/cp" <<'STUB'
#!/bin/sh
for a in "$@"; do [ "$a" != "${STUB_CP_REFUSES:-}" ] || exit 1; done
exec /bin/cp "$@"
STUB
chmod +x "$T/bin/docker" "$T/bin/rm" "$T/bin/cp"
export STUB_LOG="$T/docker.log" STUB_DIR="$T/machine" STUB_RUNS="$RUNS"

# journey: one run, its exit status in RC, its run id in ID.
journey() {
  : >"$STUB_LOG"
  RC=0
  PATH="$T/bin:$PATH" bash "$R/infra/fence/journey/run.sh" "$@" >"$T/out" 2>&1 || RC=$?
  ID="$(sed -n 's#^RUN DIR: .*/##p' "$T/out")"
}
# is <name> <got> <want>
is() { if [ "$2" = "$3" ]; then ok "$1"; else bad "$1" "want: $3" "got:  $2" "$(cat "$T/out")"; fi; }

journey
is 'a green run passes' "$RC" 0
is 'a green run leaves no run dir' "$(ls "$RUNS")" ''
is 'the machine: bounded memory, no network, a module cache it cannot write' \
  "$(grep '^run -d ' "$STUB_LOG" | sed "s#$ID#ID#g")" \
  "run -d --name pfm-journey-ID --hostname journey --network none --cgroupns=private --security-opt writable-cgroups=true --tmpfs /run --tmpfs /run/lock -e container=docker --memory 4g --memory-swap 4g --tmpfs /coverage:uid=1000,gid=1000,mode=0777 -v $R:$R:ro -v pfm-dev-gomod:/home/tester/go/pkg/mod:ro -v pfm-journey-gocache:/home/tester/.cache/go-build -v $RUNS/ID/artifacts:/artifacts $(sed -n 's/^journey: image \(.*\) [0-9]*s$/\1/p' "$T/out")"
want="GOFLAGS=-trimpath '-gcflags=github.com/rezzminator/professor/pfm/...=-dwarf=false -l' -e XDG"
is 'prepare and the suite compile with the same flags' \
  "$(grep -F "$want" "$STUB_LOG" | grep -c -e ' test -tags journey ' -e '/prepare.sh ')" 2
is "the profile holds the owner's logs alone, both roots, and his crosschat's database and logs" \
  "$(cd "$R/tmp/journey/$ID/logs" && find . -type f | LC_ALL=C sort | xargs grep -H .)" \
  $'./tester/clone/pfm.jsonl:tester clone\n./tester/crosschat/crosschat.db:tester messages\n./tester/crosschat/logs/errors.jsonl:tester errors\n./tester/state/pfm.jsonl:tester state'
is 'the profile holds the raw coverage counters' "$(cat "$R/tmp/journey/$ID/covdata/covcounters.1")" counters
is 'the suite writes its counters where cleanup reads them' \
  "$(grep -F ' test -tags journey ' "$STUB_LOG" | grep -c -F -e '-e GOCOVERDIR=/coverage ')" 1

# The clone the install recorded is the clone root, and --keep keeps a green run's dir.
mkdir -p "$T/machine/home/tester/.local/share/pfm/install" "$T/machine/home/tester/recorded/tmp/logs/pfm"
printf '%s' "$T/machine/home/tester/recorded" >"$T/machine/home/tester/.local/share/pfm/install/source-repo"
echo 'tester recorded' >"$T/machine/home/tester/recorded/tmp/logs/pfm/pfm.jsonl"
journey --keep
is "the recorded clone's logs travel" "$(cat "$R/tmp/journey/$ID/logs/tester/clone/pfm.jsonl")" 'tester recorded'
is '--keep keeps a green run dir' "$(ls "$RUNS")" "$ID"
/bin/rm -rf "${RUNS:?}/$ID" "$T/machine/home/tester/.local/share/pfm/install/source-repo"

STUB_CP_REFUSES="$T/machine/home/tester/.professor/tmp/logs/pfm/." journey
is "a log root that cannot be copied leaves crosschat's state still saved, and says so" \
  "$(cat "$R/tmp/journey/$ID/logs/tester/crosschat/crosschat.db"; grep -c 'cannot copy the machine' "$T/out")" \
  $'tester messages\n1'

# Run dirs: the newest five stay. No process has the pid 99999999; this shell's own runs.
old() { printf '2025010%sT000000Z-%s' "$1" "${2:-99999999}"; }
mkdir -p "$RUNS/$(old 1 $$)" "$RUNS/$(old 2)" "$RUNS/$(old 3)" "$RUNS/$(old 4)" "$RUNS/$(old 5)"
STUB_SUITE_RC=3 journey
first=$ID
is "a red run keeps the suite's status" "$RC" 3
is 'six run dirs, the oldest one still going: all stay' "$(ls "$RUNS")" \
  "$(printf '%s\n' "$(old 1 $$)" "$(old 2)" "$(old 3)" "$(old 4)" "$(old 5)" "$first")"
STUB_SUITE_RC=3 STUB_RM_REFUSES="$RUNS/$(old 2)" journey
is "a seventh: the oldest finished one goes, through the machine image where rm may not" "$(ls "$RUNS")" \
  "$(printf '%s\n' "$(old 1 $$)" "$(old 3)" "$(old 4)" "$(old 5)" "$(printf '%s\n' "$first" "$ID" | LC_ALL=C sort)")"
is 'nothing is warned about' "$(grep -c warning "$T/out")" 0
second=$ID
# A run.sh that was killed has no process left, and its machine is still up over its run dir.
printf 'pfm-journey-%s\n' "$(old 3)" >"$T/machine/up"
STUB_SUITE_RC=3 journey
third=$ID
is 'a finished pid whose machine is still up keeps its run dir' "$(ls "$RUNS")" \
  "$(printf '%s\n' "$(old 1 $$)" "$(old 3)" "$(old 4)" "$(old 5)" "$(printf '%s\n' "$first" "$second" "$third" | LC_ALL=C sort)")"
/bin/rm -f "$T/machine/up"
STUB_PS_RC=1 STUB_SUITE_RC=3 journey
is 'docker unable to list the machines: no run dir goes' "$(ls "$RUNS" | grep -c .)" 8
is 'and it is warned about' "$(grep -c 'warning: cleanup: cannot tell which runs still go' "$T/out")" 1
shtest_end
