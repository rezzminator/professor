#!/usr/bin/env bash
# The one test and check command. With no argument it takes every file that differs from where the branch
# left develop, plugins included, formats what it can in place, runs every test and check those files can
# break, proves the new Go tests on the old code, and answers in one screen. Typed again it joins the
# check that runs, or keeps the verdicts nothing has touched. With no path named and this machine overloaded
# (scripts/check/machine.py), it runs the tests on GitHub instead, over the checkout as it is on disk.
#   test.sh [--hold N]                            what the branch changed
#   test.sh [--hold N] <path>[::<selector>]...    the paths named
#   test.sh [--hold N] --full                     the full gate, to its end unless --hold is given
#   test.sh --here ...                            any of these on this machine, however loaded it is
# Exit 0 green or nothing changed, 1 red (--full: the gate's own code), 2 usage or what changed could not
# be told, 3 still running after the hold (110 s): type the same command again.
# The code is scripts/check/ (menu in check.py), the path-to-test map in plan.py's header; its suite is
# scripts/test-test.sh.
# BROKEN STATE: without python3 or scripts/check/ it exits non-zero naming the missing one.
set -euo pipefail
ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd -P)"
exec python3 -B "$ROOT/scripts/check/check.py" "$@"
