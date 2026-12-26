package main

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/cli"
)

// runChatSpace is `pfm chat space [name]`: the calling chat moves into the
// named space, or with no name back to its folder's place (chatrouter.Verbs.Space).
func runChatSpace(ctx context.Context, args []string, stdout, stderr io.Writer, runtime commandRuntime) int {
	flags := cli.NewFlagSet("chat space", chatrouter.SpaceUsage, stderr)
	if code, ok := cli.ParseFlags(flags, args); !ok {
		return code
	}
	if flags.NArg() > 1 || flags.NArg() == 1 && strings.TrimSpace(flags.Arg(0)) == "" {
		flags.Usage()
		return 2
	}
	line, err := chatVerbs(&runtime).Space(ctx, flags.Arg(0))
	if err != nil {
		fmt.Fprintf(stderr, "pfm chat space: %v\n", err)
		return 1
	}
	fmt.Fprintln(stdout, line)
	return 0
}
