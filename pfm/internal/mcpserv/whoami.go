package mcpserv

import (
	"context"
	"errors"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/naming"
	"github.com/rezzminator/professor/pfm/internal/resolve"
)

// chatWhoami answers with the requesting chat's identity. Codex sends its
// thread id in reserved protocol metadata. Only the per-chat stdio transport
// may use environment/ancestry; a shared daemon has no ambient caller identity.
func (service *Service) chatWhoami(
	ctx context.Context,
	request *mcp.CallToolRequest,
	_ WhoamiInput,
) (*mcp.CallToolResult, WhoamiOutput, error) {
	caller, err := service.backend.callerForRequest(ctx, requestMeta(request))
	if err != nil {
		return nil, whoamiFailure(resolve.Identity{}, err, err.Error()), nil
	}
	if caller.present {
		if !caller.valid {
			return nil, whoamiFailure(caller.identity, caller.err, caller.detail), nil
		}
		identity := caller.identity
		if naming.ReservedLabel(identity.Session) && service.backend.chat != nil {
			// An unnamed Herdr chat goes by the name ls shows; one crosschat does not know keeps its seat id.
			shown, _, err := service.backend.chat.Whoami(ctx, identity.ID)
			switch {
			case err != nil:
				fmt.Fprintf(service.backend.warnings, "pfm mcp whoami: read the name of %s: %v\n", identity.ID, err)
			case shown.Session != "":
				identity.Session = shown.Session
			}
		}
		return nil, whoamiAnswer(identity), nil
	}
	if !service.backend.allowAmbientIdentity {
		return nil, WhoamiOutput{Status: statusNotFound, Message: noAmbientCallerRemedy}, nil
	}
	if service.backend.chat == nil {
		return nil, WhoamiOutput{}, fmt.Errorf("whoami verb is not configured")
	}
	identity, _, err := service.backend.chat.Whoami(ctx, "")
	if err != nil {
		return nil, whoamiFailure(identity, err, err.Error()), nil
	}
	return nil, whoamiAnswer(identity), nil
}

// whoamiAnswer is an identity as the whoami tool answers it.
func whoamiAnswer(identity resolve.Identity) WhoamiOutput {
	return WhoamiOutput{
		Status:     "ok",
		Session:    identity.Session,
		SocketPath: identity.SocketPath,
		SocketName: identity.SocketName,
		Pane:       identity.Pane,
		Engine:     identity.Engine,
		ID:         identity.ID,
		Source:     identity.Source,
		Recovered:  identity.Recovered,
	}
}

func identityFailureStatus(err error) string {
	switch {
	case errors.Is(err, resolve.ErrNotRegistered):
		return statusNotRegistered
	case errors.Is(err, resolve.ErrAmbiguous):
		return chat.StatusAmbiguous
	case err == nil || errors.Is(err, resolve.ErrNotInChat):
		return statusNotFound
	default:
		return statusError
	}
}

func whoamiFailure(identity resolve.Identity, err error, message string) WhoamiOutput {
	return WhoamiOutput{
		Status:     identityFailureStatus(err),
		SocketPath: identity.SocketPath,
		SocketName: identity.SocketName,
		Pane:       identity.Pane,
		Engine:     identity.Engine,
		ID:         identity.ID,
		Source:     identity.Source,
		Message:    message,
	}
}
