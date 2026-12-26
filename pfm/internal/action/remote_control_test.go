package action

import (
	"slices"
	"strings"
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// Each adapter must deliver the interactive policy.
func TestRemoteControlInteractiveActionDoors(t *testing.T) {
	home := t.TempDir()
	machine := testMachineConfig(home)
	for _, door := range []string{"native birth", "detached birth", "query"} {
		t.Run(door, func(t *testing.T) {
			var command string
			var err error
			switch door {
			case "native birth":
				run, runErr := (ClaudeSpawn{Purpose: PurposeInteractive, Account: 1, Home: home, Machine: machine, Name: "desk"}).SeatRun(
					home,
				)
				if runErr != nil {
					t.Fatal(runErr)
				}
				at := slices.Index(run.Args, "--remote-control")
				if at < 0 || at+1 == len(run.Args) || run.Args[at+1] != "desk" {
					t.Fatalf("native birth omitted Remote Control: %q", run.Args)
				}
				return
			case "detached birth":
				plan, planErr := HeadlessRun(
					HeadlessRequest{
						Engine:         pfmengine.Claude,
						Name:           "desk",
						CWD:            home,
						Home:           home,
						PrimaryAccount: 1,
						Config:         machine,
					},
				)
				command, err = plan.Run, planErr
			case "query":
				command, err = (ClaudeSpawn{Purpose: PurposeQuery, Account: 1, Home: home, Machine: machine, Args: []string{"-p", "query"}}).ShellCommand()
			}
			if err != nil {
				t.Fatal(err)
			}
			if door != "query" && !strings.Contains(command, "'--remote-control' 'desk'") {
				t.Fatalf("interactive door lost known Remote Control name: %s", command)
			}
			if got, want := strings.Contains(command, "'--remote-control'"), door != "query"; got != want {
				t.Fatalf("%s Remote Control=%t, want %t: %s", door, got, want, command)
			}
		})
	}
}
