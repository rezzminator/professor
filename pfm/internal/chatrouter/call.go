package chatrouter

import (
	"context"
	"errors"
	"fmt"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	"github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
)

// Call sends one message for sender. pfm refuses first what crosschat would send: pfmcall.RefuseMessage's
// refusals, and a message nobody can be named for, once its target is known to exist.
func (verbs Verbs) Call(
	ctx context.Context, request chat.CallRequest, sender chat.CallSender,
) (chat.CallResult, error) {
	if refused, unfit := pfmcall.RefuseMessage(request.Message, request.Then); unfit {
		return refused, nil
	}
	server, err := verbs.connect(ctx)
	if err != nil {
		return chat.CallResult{}, err
	}
	defer server.close()
	signer, err := verbs.signature(ctx, server, sender)
	if err != nil {
		return chat.CallResult{}, err
	}
	if !signer.signed && !sender.AllowUnsigned {
		if _, err := verbs.request(ctx, server, "resolve", request.Target, nil, nil); err != nil {
			return chat.CallResult{}, err
		}
		return pfmcall.RefuseUnsigned(), nil
	}
	flags := map[string]any{flagJSON: true}
	if signer.from != "" {
		flags["from"] = signer.from
	}
	if request.ForceNow {
		flags["force-now"] = true
	}
	if len(request.Then) > 0 {
		flags["then"] = request.Then
	}
	if sender.ReplyVia != "" {
		flags[flagReplyVia] = sender.ReplyVia
	}
	answer, err := verbs.request(ctx, server, "call", request.Target, []string{request.Message}, flags,
		pfmcall.CodeUndelivered)
	if err != nil {
		var refused chat.Refusal
		if signer.from != "" && errors.As(err, &refused) && refused.Code == pfmcall.CodeUnknown {
			// crosschat answers the same for an unknown sender: the target is asked for alone.
			if _, err := verbs.request(ctx, server, "resolve", request.Target, nil, nil); err != nil {
				return chat.CallResult{}, err
			}
			return chat.CallResult{}, fmt.Errorf("the sending chat %s is unknown to crosschat", signer.from)
		}
		return chat.CallResult{}, err
	}
	result, err := CallResult(answer.JSON)
	if err != nil {
		return result, err
	}
	result.Unsigned = !signer.signed
	if result.Code == 0 {
		verbs.record(ctx, request, signer)
	}
	return result, nil
}

// record keeps a taken message in pfm's comms ledger; a ledger that fails costs a warning, never the call.
func (verbs Verbs) record(ctx context.Context, request chat.CallRequest, from signer) {
	event := fleetdb.CommsEvent{
		AtNS: clock.Real.Now().UnixNano(), Kind: fleetdb.KindCall,
		SenderUUID: from.id, SenderLabel: from.label, Target: request.Target, Message: request.Message,
	}
	if self, scoped := chat.ScopedSelf(ctx); scoped && self.ID != "" && isSelf(request.Target) {
		event.Target = self.ID
	}
	if err := verbs.Record(ctx, event); err != nil {
		fmt.Fprintf(verbs.Warnings, "pfm: comms ledger: %v\n", err)
	}
}

func isSelf(target string) bool { return target == "self" || target == "me" }

// signer is who a call is signed as: from the session id to name, "" when crosschat finds the sender
// itself; id and label what the comms ledger calls it; signed false a sender nobody can name.
type signer struct {
	from, id, label string
	signed          bool
}

func (verbs Verbs) signature(ctx context.Context, server *conn, sender chat.CallSender) (signer, error) {
	switch {
	case sender.Session != "":
		return signer{from: sender.Session, id: sender.Session, signed: true}, nil
	case sender.ReplyVia != "":
		return signer{label: sender.ReplyVia, signed: true}, nil
	case !sender.Ambient:
		return signer{}, nil
	}
	if stated := pfmcall.StatedSession(verbs.Env); stated != "" {
		session, err := verbs.Session(ctx, stated)
		if session == "" {
			session = stated
		}
		return signer{from: session, id: session, signed: true}, err
	}
	answer, err := server.ask(ctx, newRequest("whoami", map[string]any{flagJSON: true}))
	switch {
	case err != nil:
		return signer{}, err
	case answer.Exit == codeUsage: // run in no chat crosschat knows
		return signer{}, nil
	case answer.Exit != 0:
		return signer{}, fmt.Errorf("find the sending chat: %s", failureLine(answer.Text))
	}
	self, err := readRow(answer.JSON)
	return signer{id: self.SessionID, signed: true}, err
}
