//go:build e2e

package e2e

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// Both native manager names are intercepted before the host PATH. The Darwin
// fixture models loaded jobs in this private HOME, never launchd: a KeepAlive
// job runs, any other waits for its interval.
func stageSchedulerFixtures(t *testing.T, home string) {
	t.Helper()
	if err := writeSchedulerFixtures(home); err != nil {
		t.Fatal(err)
	}
}

func writeSchedulerFixtures(home string) error {
	scripts := map[string]string{
		"systemctl": `#!/bin/sh
[ "${PFM_E2E_HOME-}" = "$HOME" ] || exit 64
printf 'systemctl %s\n' "$*" >> "$HOME/scheduler-calls"
if [ "${1-}" = --version ]; then printf 'systemd 253\n'; exit 0; fi
case "$*" in
  *is-active*) exit 3 ;;
  *show-environment*) exit 1 ;;
esac
exit 1
`,
		"launchctl": `#!/bin/sh
[ "${PFM_E2E_HOME-}" = "$HOME" ] || exit 64
printf 'launchctl %s\n' "$*" >> "$HOME/scheduler-calls"
state="$HOME/fixture-launchd"
mkdir -p "$state"
case "${1-}" in
 bootstrap)
  case "${3-}" in "$HOME"/Library/LaunchAgents/com.professor.pfm.*.plist) ;; *) exit 64 ;; esac
  label="${3##*/}"; label="${label%.plist}"
  word='not running'
  if grep -q '<key>KeepAlive</key>' "$3"; then word=running; fi
  printf '%s\n' "$word" > "$state/$label"
  ;;
 print|bootout|kickstart)
  target="${2-}"
  if [ "$1" = kickstart ] && [ "$target" = -k ]; then target="${3-}"; fi
  label="${target##*/}"
  case "$label" in com.professor.pfm.name-sync|com.professor.pfm.mcp|com.professor.pfm.schedule|com.professor.pfm.statusline) ;; *) exit 64 ;; esac
  if [ "$1" = bootout ]; then rm -f "$state/$label"; exit 0; fi
  [ -f "$state/$label" ] || exit 113
  if [ "$1" = kickstart ]; then exit 0; fi
  printf 'state = %s\nlast exit code = 0\n' "$(cat "$state/$label")"
  ;;
 *) exit 64 ;;
esac
`,
	}
	for name, body := range scripts {
		if err := testjail.WriteExecutable(
			filepath.Join(home, ".local", "bin", name),
			[]byte(body),
			0o700,
		); err != nil {
			return fmt.Errorf("write scheduler fixture %s: %w", name, err)
		}
	}
	return nil
}
