#!/bin/sh
# go test -exec of a unit-tier run: starts the test binary with Go's own record of every path it opens,
# written to $PFM_CHECK_TESTLOG, which scripts/check/gotest.py reads to say what the verdict stands on.
binary=$1
shift
exec "$binary" "-test.testlogfile=$PFM_CHECK_TESTLOG" "$@"
