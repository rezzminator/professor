package mcpserv

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/link"
)

const (
	statusVerb = "status"
	callVerb   = "call"
)

// RemoteChats lists the chats of every SSH link: all of them, or those whose repository directory is
// named repoName; the links that failed come back as errors, never as an empty list.
type RemoteChats func(ctx context.Context, all bool, repoName string) ([]link.Chat, []error)

// linkTarget splits a chat tool's target. crosses is a {link}:{chat} target of a configured link, or a
// refused one (nothing after the colon): both run through the CLI, whose refusal wording the shell verb
// already gives. Any other target is local, the chat here: one naming this machine ({self}:{chat}) cut
// to the chat, every other one as given.
func (service *Service) linkTarget(target string) (local string, crosses bool) {
	trimmed := strings.TrimSpace(target)
	address, err := link.ParseAddress(service.backend.links, trimmed)
	switch {
	case err != nil || address.IsRemote():
		return target, true
	case address.Chat != trimmed:
		return address.Chat, false
	}
	return target, false
}

// linkVerb runs `pfm chat {args…}` through the argv dispatch, where a {link}:{chat} target crosses its
// link, and returns what the verb printed and exited with.
func (service *Service) linkVerb(ctx context.Context, args ...string) (stdout, stderr string, code int, err error) {
	if service.backend.dispatch == nil {
		return "", "", 1, fmt.Errorf("chat action in-process CLI dispatcher is not configured")
	}
	var out, errOut strings.Builder
	code = service.backend.dispatch(ctx, append([]string{chatCommand}, args...), &out, &errOut)
	return out.String(), errOut.String(), code, nil
}

func (service *Service) linkLast(ctx context.Context, input LastInput) (LastOutput, error) {
	stdout, stderr, code, err := service.linkVerb(ctx, lastToolName, input.Target)
	if err != nil {
		return LastOutput{}, err
	}
	if code == 0 {
		return LastOutput{Target: input.Target, Text: strings.TrimRight(stdout, "\r\n")}, nil
	}
	if refusal, ok := chat.ExitRefusal(code, cliRefusalMessage(stderr)); ok {
		return LastOutput{
			Target: input.Target, Status: refusal.Status, Code: refusal.Code, Message: refusal.Message,
		}, nil
	}
	return LastOutput{}, fmt.Errorf("last: exited %d: %s", code, strings.TrimSpace(stderr))
}

func (service *Service) linkStatus(ctx context.Context, input StatusInput) (StatusOutput, error) {
	args := []string{statusVerb, "--json"}
	if input.Summary {
		args = append(args, "--summary")
	}
	if input.Ask {
		args = append(args, "--ask")
	}
	if input.Engine != "" {
		args = append(args, "--engine", input.Engine)
	}
	if input.Model != "" {
		args = append(args, "--model", input.Model)
	}
	stdout, stderr, code, err := service.linkVerb(ctx, append(args, input.Target)...)
	if err != nil {
		return StatusOutput{}, err
	}
	var output StatusOutput
	if json.Unmarshal([]byte(stdout), &output) == nil && output.Name != "" {
		output.Code = code
		return output, nil
	}
	if refusal, ok := chat.ExitRefusal(code, cliRefusalMessage(stderr)); ok {
		output = StatusOutput{Name: input.Target, State: refusal.Status}
		if refusal.Code == chat.CodeUnknown {
			output = statusOutput(headless.Missing(input.Target))
		}
		output.Code, output.Message = refusal.Code, refusal.Message
		return output, nil
	}
	return StatusOutput{}, fmt.Errorf("status: exited %d: %s", code, strings.TrimSpace(stderr+stdout))
}

// linkCall delivers one message to a chat on a link.
func (service *Service) linkCall(ctx context.Context, target string, input CallInput) (CallDelivery, error) {
	args := []string{callVerb}
	if input.ForceNow {
		args = append(args, "--force-now")
	}
	for _, steer := range input.Then {
		args = append(args, "--then", steer)
	}
	stdout, stderr, code, err := service.linkVerb(ctx, append(args, target, input.Message)...)
	if err != nil {
		return CallDelivery{}, err
	}
	if code == 0 {
		return CallDelivery{Status: "delivered", Message: strings.TrimSpace(stdout)}, nil
	}
	if refusal, ok := chat.ExitRefusal(code, cliRefusalMessage(stderr)); ok {
		return CallDelivery{Status: refusal.Status, Code: refusal.Code, Message: refusal.Message}, nil
	}
	message := strings.TrimSpace(stderr + stdout)
	if code == chat.CodeUndelivered {
		return CallDelivery{Status: "undelivered", Code: code, Message: cliRefusalMessage(message)}, nil
	}
	exited := fmt.Errorf("call: exited %d: %s", code, message)
	return CallDelivery{Status: statusError, Code: code, Message: message}, exited
}

// linkNew starts a chat on a link: the same flags the shell verb takes, the name the {link}:{chat} address.
func (service *Service) linkNew(ctx context.Context, input NewInput) (*mcp.CallToolResult, ActionOutput, error) {
	args := []string{"new", "--name", input.Name}
	for _, flag := range [][2]string{
		{"--engine", input.Engine},
		{"--cwd", input.CWD},
		{"--cache", input.Cache},
		{"--model", input.Model},
		{"--effort", input.Effort},
		{"--agent-role", input.AgentRole},
	} {
		if flag[1] != "" {
			args = append(args, flag[0], flag[1])
		}
	}
	if input.Account != 0 {
		args = append(args, "--account", strconv.Itoa(input.Account))
	}
	if input.Await {
		args = append(args, "--await")
		if input.Timeout != nil {
			args = append(args, "--timeout", strconv.Itoa(*input.Timeout))
		}
		if input.Settle != 0 {
			args = append(args, "--settle", strconv.Itoa(input.Settle))
		}
		if input.Progress {
			args = append(args, "--progress")
		}
	}
	if input.Attach {
		args = append(args, "--attach")
	}
	if input.Prompt != "" {
		args = append(args, input.Prompt)
	}
	return service.cliAction(ctx, append([]string{chatCommand}, args...)...)
}

// withMachines is ls with each row's machine named: this machine's own rows carry its self name, and
// every link's chats follow (all of them under all or when the caller's repository is unknown, else
// those of the repository directory's name), under the same project filter and limit as this machine's
// rows; a link that failed is one of the output's errors. Killed views list this machine only.
func (service *Service) withMachines(ctx context.Context, input LSInput, repo string, output LSOutput) LSOutput {
	for index := range output.Rows {
		output.Rows[index].Machine = service.backend.selfName
	}
	if service.backend.remoteChats == nil || input.Killed || len(service.backend.links.Links) == 0 {
		return output
	}
	limit := input.Limit
	if limit == 0 {
		limit = defaultChatLSLimit
	}
	remote, failures := service.backend.remoteChats(ctx, input.All || repo == "", filepath.Base(repo))
	for index := range remote {
		row := &remote[index]
		project := filepath.Base(row.Dir)
		if !chat.MatchesProject(input.Project, project, row.Dir) {
			continue
		}
		output.Matched++
		if len(output.Rows) >= limit {
			continue
		}
		output.Rows = append(output.Rows, ChatRow{
			Machine: row.Machine, Name: row.Name, Session: row.Session, State: row.State, Dir: row.Dir,
			Project: project, LostNote: row.Note, Herdr: row.Presence,
		})
	}
	output.Count, output.Truncated = len(output.Rows), output.Matched > len(output.Rows)
	for _, failure := range failures {
		output.Errors = append(output.Errors, failure.Error())
	}
	return output
}
