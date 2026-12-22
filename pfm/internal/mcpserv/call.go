package mcpserv

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/rezzminator/professor/pfm/internal/chat"
)

func (service *Service) chatCall(
	ctx context.Context,
	request *mcp.CallToolRequest,
	input CallInput,
) (*mcp.CallToolResult, CallOutput, error) {
	targets := []string{}
	for _, name := range append([]string{input.Target}, input.Targets...) {
		if name = strings.TrimSpace(name); name != "" && !slices.Contains(targets, name) {
			targets = append(targets, name)
		}
	}
	if len(targets) == 0 {
		return nil, CallOutput{}, errors.New("call needs a target or targets")
	}
	callEngine, caller, err := service.callEngineForRequest(ctx, request)
	if err != nil {
		return nil, CallOutput{}, err
	}
	if len(targets) == 1 {
		delivery, err := service.callOne(ctx, callEngine, caller, targets[0], input)
		return nil, CallOutput{CallDelivery: delivery}, err
	}
	// A broadcast reaches every target at once, so a busy one waiting for
	// idle never holds up the rest; one target's failure is its own result.
	results := make([]TargetCallOutput, len(targets))
	var wait sync.WaitGroup
	for index, target := range targets {
		wait.Go(func() {
			delivery, err := service.callOne(ctx, callEngine, caller, target, input)
			if err != nil {
				delivery = CallDelivery{Status: "error", Code: chat.CodeUndelivered, Message: err.Error()}
			}
			results[index] = TargetCallOutput{Target: target, CallDelivery: delivery}
		})
	}
	wait.Wait()
	var failed []string
	for index := range results {
		if result := &results[index]; result.Code != 0 {
			failed = append(failed, fmt.Sprintf("%s (%s: %s)", result.Target, result.Status, result.Message))
		}
	}
	output := CallOutput{CallDelivery: CallDelivery{Status: "delivered"}, Results: results}
	output.Message = fmt.Sprintf("broadcast delivered %d/%d", len(targets)-len(failed), len(targets))
	if len(failed) > 0 {
		output.Status, output.Code = "partial", chat.CodeUndelivered
		if len(failed) == len(targets) {
			output.Status = "undelivered"
		}
		output.Message += "; not delivered: " + strings.Join(failed, "; ")
	}
	return nil, output, nil
}

// callOne delivers one call to one target for this request's caller.
func (service *Service) callOne(
	ctx context.Context,
	callEngine callService,
	caller callerIdentity,
	target string,
	input CallInput,
) (CallDelivery, error) {
	target, crosses := service.linkTarget(target)
	if crosses {
		if caller.valid {
			ctx = chat.PinCaller(ctx, caller.identity, caller.row.Name)
		}
		return service.linkCall(ctx, target, input)
	}
	if refusal, detail := service.selfCallerRefusal(caller); selfTarget(target) && refusal != "" {
		return CallDelivery{Status: refusal, Code: chat.CodeUnknown, Message: detail}, nil
	}
	request := chat.CallRequest{Target: target, Message: input.Message, ForceNow: input.ForceNow, Then: input.Then}
	// An unsigned call stays with pfm's engine, whose refusal (or ambient identity) decides it.
	if route := service.backend.callRoute; route != nil && !selfTarget(target) && caller.valid {
		if result, handled, err := route(ctx, request, caller.identity.ID); handled {
			if refusal, ok := asRefusal(err); ok {
				return CallDelivery{Status: refusal.Status, Code: refusal.Code, Message: refusal.Message}, nil
			}
			return outputFromCall(result), err
		}
	}
	result, err := callEngine.Call(ctx, request)
	if err == nil && service.backend.chat != nil && !selfTarget(target) {
		answer, ladderTarget, dormant := service.backend.chat.CallAnswer(ctx, result, target)
		if dormant && ladderTarget != target {
			answer = chat.ResumableRefusal(answer, target)
		}
		result = answer
	}
	output := outputFromCall(result)
	if caller.present && !caller.valid && caller.detail != "" &&
		strings.Contains(output.Message, chat.ErrUnsigned.Error()) {
		// The request did carry an identity that failed to bind: name why, so
		// a binding failure never reads as "no identity was sent".
		output.Message += " The request's own caller identity did not bind: " + caller.detail
	}
	return output, err
}

// mcpUnsignedMessage restates chat.ErrUnsigned's refusal for an MCP
// caller. The engine's own wording (call/body.go) is CLI-oriented — it
// tells the reader to set an environment variable or pass --allow-unsigned,
// both unreachable from an MCP tool call, and it blames a detached process
// chain that is not what happened here. The daemon-level cause is real (this
// process still derived no identity of its own), so only the remedy half is
// replaced with one an MCP caller can act on.
func mcpUnsignedMessage() string {
	return chat.ErrUnsigned.Error() +
		": this process derived no identity of its own, so the recipient " +
		"would be asked to act on an instruction from nobody. " +
		noAmbientCallerRemedy
}

func outputFromCall(result chat.CallResult) CallDelivery {
	message := result.Message
	if strings.Contains(message, chat.ErrUnsigned.Error()) {
		message = mcpUnsignedMessage()
	}
	return CallDelivery{
		Status:        result.Status,
		Code:          result.Code,
		Message:       message,
		SocketPath:    result.SocketPath,
		Pane:          result.Pane,
		Proof:         result.Proof,
		Busy:          result.Busy,
		Interrupted:   result.Interrupted,
		DraftStashed:  result.DraftStashed,
		Typed:         result.Typed,
		SubmitRetries: result.SubmitRetries,
		Steers:        result.Steers,
		SteerLog:      result.SteerLog,
		Unsigned:      result.Unsigned,
		AutoFilePath:  result.AutoFilePath,
		LiteralChunks: result.LiteralChunks,
	}
}

// CallRoute delivers one call elsewhere than pfm's call engine; handled false leaves it to pfm.
type CallRoute func(ctx context.Context, request chat.CallRequest, caller string) (result chat.CallResult, handled bool, err error)
