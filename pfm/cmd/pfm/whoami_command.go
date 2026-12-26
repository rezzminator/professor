package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"

	"github.com/rezzminator/professor/pfm/internal/cli"
)

// runWhoami prints THIS chat's own tmux session name — its identity, and the
// address another chat calls to. The stdout contract is chat.sh's whoami
// (chat.sh:482-484): one bare session name and nothing else, so an existing
// caller can switch to this binary without reading differently. --json adds
// the engine identity for callers that want more than the handle.
func runWhoami(args []string, stdout, stderr io.Writer, runtimes ...commandRuntime) int {
	flags := cli.NewFlagSet(whoamiCommand, "usage: pfm whoami [--json | --label]", stderr)
	asJSON := flags.Bool(jsonFormat, false, "print the full identity as JSON")
	asLabel := flags.Bool("label", false, "print the chat label, falling back to its session")
	if code, ok := cli.ParseFlags(flags, args); !ok {
		return code
	}
	if flags.NArg() != 0 || (*asJSON && *asLabel) {
		flags.Usage()
		return 2
	}
	identity, name, err := chatVerbs(firstRuntime(runtimes)).Whoami(context.Background(), "")
	if err != nil {
		fmt.Fprintf(stderr, "%v\n", err)
		return 1
	}
	if *asJSON {
		encoded, err := json.Marshal(identity)
		if err != nil {
			fmt.Fprintf(stderr, "pfm whoami: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "%s\n", encoded)
		return 0
	}
	if *asLabel && name != "" {
		fmt.Fprintln(stdout, name)
		return 0
	}
	fmt.Fprintf(stdout, "%s\n", identity.Session)
	return 0
}
