package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"

	"github.com/rezzminator/professor/pfm/internal/chatrouter"
)

// runChatReload is `pfm chat reload`, typed in a shell or as /reload in the chat it restarts.
func runChatReload(
	ctx context.Context,
	args []string,
	stdout, stderr io.Writer,
	runtime commandRuntime,
) int {
	if len(args) == 1 && (args[0] == helpFlag || args[0] == "-h") {
		fmt.Fprintln(stdout, chatrouter.ReloadUsage)
		fmt.Fprintln(stdout, "--pane ID selects a pane on --sock; --typed marks an in-chat invocation.")
		return 0
	}
	request, err := chatrouter.ParseReload(args)
	if err != nil {
		fmt.Fprintf(stderr, "pfm chat reload: %v\n", err)
		return 2
	}
	if request.Pane != "" && request.Socket == "" {
		fmt.Fprintln(stderr, "pfm chat reload: --pane requires --sock; omit both to reload the calling chat")
		return 2
	}
	if request.Socket != "" && !filepath.IsAbs(request.Socket) {
		request.Socket = filepath.Join(runtime.Paths.TmuxDir, request.Socket)
	}
	receipt, err := chatVerbs(&runtime).Reload(ctx, request)
	if err != nil {
		fmt.Fprintf(stderr, "pfm chat reload: %v\n", err)
		if errors.As(err, new(chatrouter.UsageError)) {
			return 2
		}
		return 1
	}
	fmt.Fprintf(stdout, "pfm chat reload: %s\n", receipt)
	return 0
}
