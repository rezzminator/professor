package chatrouter

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	"github.com/rezzminator/professor/pfm/internal/clock"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// start runs request over MCP, or through crosschat's command line when the turns are to be printed.
func (verbs Verbs) start(ctx context.Context, birth NewRequest, request Request) (Answer, error) {
	router, err := verbs.routerAt(birth.Terminal)
	if err != nil {
		return Answer{}, err
	}
	if !birth.Await || birth.Progress == nil {
		server, err := router.connect(ctx)
		if err != nil {
			return Answer{}, err
		}
		defer server.close()
		return server.ask(ctx, request)
	}
	request.Args["progress"] = true
	return router.runAnswer(ctx, request, birth.Progress)
}

// runAnswer is Run read as a tool's answer: its JSON, and its error line as the text. The other lines it prints
// beside its answer go to progress.
func (router Router) runAnswer(ctx context.Context, request Request, progress io.Writer) (Answer, error) {
	var stdout bytes.Buffer
	stderr := &errorLineFilter{out: progress}
	code, err := router.Run(ctx, request, nil, &stdout, stderr)
	if err := errors.Join(err, stderr.flush()); err != nil {
		return Answer{}, err
	}
	return Answer{Exit: code, JSON: stdout.Bytes(), Text: stderr.failure}, nil
}

// promptTaken is nil once the model has the launch prompt: answered, or still at work on it. An engine that
// began no session yet is asked about until it does, unless a question on its screen holds it.
func (verbs Verbs) promptTaken(ctx context.Context, request NewRequest, row launched) error {
	name := cmp.Or(request.Name, row.Address)
	look := "attach it and look: pfm chat open " + strconv.Quote(name)
	switch row.Outcome {
	case "turn_error":
		return pfmcall.Refusal{Status: pfmcall.StatusError, Code: codeTurnFailed, Message: fmt.Sprintf(
			"%s's first turn ended on an API error (%s) — the model server refused the prompt; %s",
			name, row.Error, look)}
	case "ended":
		return diedUnanswered(name)
	case "undelivered":
	default:
		return nil
	}
	undelivered := func(why string) error {
		return pfmcall.Refusal{Status: pfmcall.StatusError, Code: pfmcall.CodeUndelivered, Message: name + " " + why}
	}
	if pfmengine.ClaudeTrustDialog(row.Error) {
		return undelivered("is alive, held at Claude's folder-trust dialog; open it with `pfm chat open " + name +
			"` and choose " + pfmengine.ClaudeTrustYesOption + " there to trust the folder; pfm left it unanswered")
	}
	if row.Error != "" {
		return undelivered(fmt.Sprintf("is alive, held at a question: %s; open it with `pfm chat open %s` and "+
			"answer it; pfm left it unanswered", row.Error, name))
	}
	clk := cmp.Or(request.Clock, clock.Real)
	server, err := verbs.connect(ctx)
	if err != nil {
		return err
	}
	defer server.close()
	for deadline := clk.Now().Add(launchBeginLimit); ; {
		chat, err := verbs.resolved(ctx, server, row.ChatID)
		switch {
		case err != nil:
			return fmt.Errorf("%s received its prompt, but its state could not be read: %w", name, err)
		case chat.State == stateEnded:
			return diedUnanswered(name)
		case !strings.HasPrefix(chat.SessionID, pendingID):
			return nil
		case !clk.Now().Before(deadline):
			return undelivered("never recorded the prompt — its engine began no session; " + look)
		}
		if err := clk.Sleep(ctx, time.Second); err != nil {
			return err
		}
	}
}

// diedUnanswered is a chat that ended holding its launch prompt.
func diedUnanswered(name string) error {
	return pfmcall.Refusal{
		Status: pfmcall.StatusDead, Code: pfmcall.CodeDead,
		Message: name + " received its prompt and died before replying",
	}
}
