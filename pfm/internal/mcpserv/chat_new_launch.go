package mcpserv

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/spawn"
	"github.com/rezzminator/professor/pfm/internal/workbench"
)

// newLaunchArgs builds the engine, cwd and account flags of `chat new`. An unset
// engine keeps the caller's unless the workbench disables it; an unset account
// keeps the caller's while the child runs on the caller's engine, since another
// engine's account numbering may not hold that seat, so pfm picks there.
func newLaunchArgs(input NewInput, caller callerIdentity, directory string) (args []string, benchNote string) {
	callerEngine := false // the child runs on the caller's engine
	if input.Engine != "" {
		args = append(args, "--engine", input.Engine)
		callerEngine = caller.valid && input.Engine == string(caller.row.Engine)
	} else if caller.valid && caller.row.Engine != "" {
		bench, found, err := workbench.Nearest(directory)
		if err != nil {
			benchNote = fmt.Sprintf(
				"workbench lookup failed, so the caller's engine %s was kept: %v",
				caller.row.Engine,
				err,
			)
		}
		if err != nil || !found || bench.Err != nil || bench.Enables(caller.row.Engine) {
			args = append(args, "--engine", string(caller.row.Engine))
			callerEngine = true
		}
	}
	if strings.TrimSpace(directory) != "" {
		args = append(args, "--cwd", directory)
	}
	if input.Account != 0 {
		args = append(args, "--account", fmt.Sprint(input.Account))
	} else if callerEngine && caller.row.Account != 0 {
		args = append(args, "--account", fmt.Sprint(caller.row.Account))
	}
	return args, benchNote
}

func (service *Service) chatOpenDetached(
	ctx context.Context,
	target string,
) (*mcp.CallToolResult, ActionOutput, error) {
	if strings.TrimSpace(target) == "" {
		return nil, ActionOutput{}, fmt.Errorf("target is required")
	}
	if service.backend.chat == nil {
		return nil, ActionOutput{}, fmt.Errorf("open: chat verb layer is not configured")
	}
	opened, err := service.backend.chat.Open(ctx, "mcp.open", target)
	// Absence and a crosschat that could not answer are different: a refusal (no such chat, several) is a
	// receipt, a lookup that could not run a tool error.
	if refusal, ok := asRefusal(err); ok {
		output := ActionOutput{Status: refusal.Status, Code: refusal.Code, Message: refusal.Message}
		// CodeLookupFailed shares its number with the ambiguous refusal; the status tells them apart.
		if refusal.Code == pfmcall.CodeLookupFailed && refusal.Status == statusError {
			return nil, output, fmt.Errorf("open: %w", err)
		}
		return nil, output, nil
	}
	if err != nil {
		output := ActionOutput{Status: statusError, Code: spawn.FailureCode(err), Message: err.Error()}
		return nil, output, fmt.Errorf("open: %w", err)
	}
	return nil, ActionOutput{Status: "ok", Code: 0, Message: openMessage(opened)}, nil
}

// openMessage is what open tells its caller: where the chat lives, how it
// was opened, and every warning about it — a caller with no terminal reads
// nothing else.
func openMessage(opened chatrouter.Opened) string {
	if opened.Agent {
		return opened.Name + " " + chatrouter.AgentWhere + "; a person opens it with pfm chat open " + opened.Name
	}
	state, socket := "live", opened.Seat.SocketPath
	if opened.Started {
		state = "opened"
	}
	if opened.Seat.Backend == spawn.BackendTmux {
		socket = filepath.Base(socket)
	}
	message := fmt.Sprintf("%s %s on socket %s", state, opened.Name, socket)
	if where := opened.HerdrLocation(); where != "" {
		message += " — " + where
	}
	for _, warning := range opened.Warnings {
		message += " — WARNING: " + warning
	}
	return message
}
