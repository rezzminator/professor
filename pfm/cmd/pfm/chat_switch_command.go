package main

import (
	"context"
	"io"

	pfmchat "github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/cli"
)

// runChatSwitch is `pfm chat switch <target>`: the target chat is shown to the
// person and the calling chat keeps running (chat.SwitchTo).
func runChatSwitch(ctx context.Context, args []string, stdout, stderr io.Writer, runtime commandRuntime) int {
	flags := cli.NewFlagSet("chat switch", "usage: pfm chat switch <target>", stderr)
	if code, ok := cli.ParseFlags(flags, args); !ok {
		return code
	}
	if flags.NArg() != 1 {
		flags.Usage()
		return 2
	}
	return pfmchat.SwitchTo(ctx, flags.Arg(0), stdout, stderr, &runtime)
}
