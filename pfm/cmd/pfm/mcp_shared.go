package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	pfmchat "github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/link"
	"github.com/rezzminator/professor/pfm/internal/mcpserv"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// mcpRuntime is the one bridge from the command package into MCP: the typed
// verb layer and the roster rung over the command's runtime, and the argv
// dispatcher for the stateful verbs not yet on the verb layer. ambient is true
// only for the stdio server, which one chat launches and whose caller it may
// read from its environment; the shared HTTP daemon passes false.
func mcpRuntime(runtime commandRuntime, ambient bool) mcpserv.Runtime {
	// The typed verbs and the call ask crosschat when the chat router says so, else pfm's own code.
	own := pfmchat.Verbs{Runtime: &runtime, Warnings: os.Stderr}
	verbs := chatrouter.NewVerbs(own, runtime, commandRunner, os.Stderr)
	return mcpserv.Runtime{
		Paths:                runtime.Paths,
		Accounts:             runtime.Config.Accounts,
		ConfigPath:           runtime.Config.Path,
		ClaudeBinary:         runtime.Config.Claude.Binary,
		CodexBinary:          runtime.Config.Codex.Binary,
		OpenCodeBinary:       runtime.Config.OpenCode.Binary,
		DaemonAddress:        "127.0.0.1:" + strconv.Itoa(runtime.Config.MCP.HTTP.Port),
		Chat:                 verbs,
		CallRoute:            verbs.Call,
		Names:                pfmchat.NameResolver{Runtime: &runtime},
		AllowAmbientIdentity: ambient,
		Links:                runtime.Config.LinkConfig,
		SelfName:             mcpSelfName(runtime),
		RemoteChats: func(ctx context.Context, all bool, repoName string) ([]link.Chat, []error) {
			var rows []link.Chat
			var failures []error
			for _, outcome := range listAcrossLinks(ctx, clock.Real, runtime.Config.LinkConfig, all, repoName) {
				if outcome.Err != nil {
					failures = append(failures, outcome.Err)
					continue
				}
				rows = append(rows, outcome.Value.Chats...)
			}
			return rows, failures
		},
		Dispatch: func(ctx context.Context, args []string, stdout, stderr io.Writer) int {
			if len(args) == 0 || args[0] != config.MCPServerChat {
				fmt.Fprintln(stderr, "pfm: MCP dispatch requires chat argv")
				return 2
			}
			fresh, err := runtime.Reload()
			if err != nil {
				fmt.Fprintf(stderr, "pfm: config: %v\n", err)
				return 1
			}
			return runChatWithRuntime(args[1:], strings.NewReader(""), stdout, stderr, fresh, ctx)
		},
	}
}

// mcpSelfName is the name this machine's own rows carry in MCP ls; empty when it has none, so a
// row never claims a machine it could not name.
func mcpSelfName(runtime commandRuntime) string {
	self, err := link.SelfName(runtime.Config.LinkConfig, paths.OSEnv{})
	if err != nil {
		fmt.Fprintf(os.Stderr, "pfm: MCP ls machine name: %v\n", err)
		return ""
	}
	return self
}
