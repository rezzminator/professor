package mcpserv

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/rezzminator/professor/pfm/internal/action"
	"github.com/rezzminator/professor/pfm/internal/chat"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/naming"
	"github.com/rezzminator/professor/pfm/internal/resolve"
	"github.com/rezzminator/professor/pfm/internal/spawn"
)

const chatCommand = "chat"

// statusError is an ActionOutput's failure status, beside server.go's
// statusNotFound and chat.StatusAmbiguous: the verb did not run. A chat that is
// simply not there is statusNotFound — absence and a step that could not run
// are never the same answer.
const statusError = chat.StatusError

func (service *Service) chatLast(
	ctx context.Context,
	request *mcp.CallToolRequest,
	input LastInput,
) (*mcp.CallToolResult, LastOutput, error) {
	if strings.TrimSpace(input.Target) == "" {
		return nil, LastOutput{}, fmt.Errorf("target is required")
	}
	local, crosses := service.linkTarget(input.Target)
	if crosses {
		output, err := service.linkLast(ctx, input)
		return nil, output, err
	}
	if service.backend.chat == nil {
		return nil, LastOutput{}, fmt.Errorf("last verb is not configured")
	}
	ctx, target, err := service.cliTargetForRequest(ctx, request, local)
	if err != nil {
		return nil, LastOutput{}, err
	}
	result, err := service.backend.chat.Last(ctx, chat.LastRequest{Target: target})
	if output, refused := lastReceipt(err, result, target, input.Target); refused {
		return nil, output, nil
	}
	if err != nil {
		return nil, LastOutput{}, fmt.Errorf("last: %w", err)
	}
	// An answer with no text is still the chat's answer: both doors give it, the CLI an empty line.
	return nil, LastOutput{Target: input.Target, Text: strings.TrimRight(result.Text, "\r\n")}, nil
}

func (service *Service) chatStatus(
	ctx context.Context,
	request *mcp.CallToolRequest,
	input StatusInput,
) (*mcp.CallToolResult, StatusOutput, error) {
	if strings.TrimSpace(input.Target) == "" {
		return nil, StatusOutput{}, fmt.Errorf("target is required")
	}
	if !input.Summary && !input.Ask && (input.Engine != "" || input.Model != "") {
		return nil, StatusOutput{}, fmt.Errorf("engine and model require summary=true or ask=true")
	}
	var engine pfmengine.ID
	if input.Engine != "" {
		parsed, err := pfmengine.Parse(input.Engine)
		if err != nil {
			return nil, StatusOutput{}, fmt.Errorf("status: %w", err)
		}
		engine = parsed
	}
	local, crosses := service.linkTarget(input.Target)
	if crosses {
		output, err := service.linkStatus(ctx, input)
		return nil, output, err
	}
	if service.backend.chat == nil {
		return nil, StatusOutput{}, fmt.Errorf("status verb is not configured")
	}
	ctx, target, err := service.cliTargetForRequest(ctx, request, local)
	if err != nil {
		return nil, StatusOutput{}, err
	}
	// A dead chat is a status, not an error: it comes back with its state.
	status, err := service.backend.chat.Status(ctx, chat.StatusRequest{
		Target: target, Summary: input.Summary, Ask: input.Ask,
		Engine: engine, Model: input.Model,
	})
	output, err := statusAnswer(status, err, target)
	return nil, output, err
}

// statusOutput copies the JSON contract of a status field by field: headless.Status
// also carries json:"-" evidence (PendingTool, QuietSeconds) the tool never returns.
func statusOutput(status headless.Status) StatusOutput {
	return StatusOutput{
		Name: status.Name, State: status.State, StateSource: status.StateSource, IdleSeconds: status.IdleSeconds,
		Engine: status.Engine, Model: status.Model, CWD: status.CWD,
		SessionID: status.SessionID, Socket: status.Socket, ContextPct: status.ContextPct,
		Last: status.Last, Error: status.Error, LostNote: status.LostNote, Summary: status.Summary,
		SummaryCached: status.SummaryCached, Ask: status.Ask, TurnStartedAt: status.TurnStartedAt,
	}
}

func (service *Service) chatNew(
	ctx context.Context,
	request *mcp.CallToolRequest,
	input NewInput,
) (result *mcp.CallToolResult, output ActionOutput, returnErr error) {
	local, crosses := service.linkTarget(input.Name)
	if crosses {
		return service.linkNew(ctx, input)
	}
	input.Name = local
	if err := naming.ValidateLabel(input.Name); err != nil {
		return nil, ActionOutput{}, err
	}
	caller, err := service.backend.callerForRequest(ctx, requestMeta(request))
	if err != nil {
		return nil, ActionOutput{}, err
	}
	if !caller.valid && caller.present && !errors.Is(caller.err, resolve.ErrNotRegistered) && !caller.absent {
		return nil, ActionOutput{}, fmt.Errorf("new: resolve caller: %s", caller.detail)
	}
	if errors.Is(caller.err, resolve.ErrNotRegistered) &&
		(caller.identity.Backend != spawn.BackendHerdr || !filepath.IsAbs(caller.identity.SocketPath) || caller.identity.Pane == "" || caller.identity.HerdrWorkspace == "") {
		return nil, ActionOutput{}, fmt.Errorf("new: resolve caller: %s", caller.detail)
	}
	ctx = service.withBirthCaller(ctx, "mcp.new", caller)
	var self headless.Chat
	if caller.valid {
		self, err = service.resolvedSelf(ctx, caller)
		if err != nil {
			return nil, ActionOutput{}, fmt.Errorf("new: resolve caller: %w", err)
		}
		ctx = chat.WithResolvedSelf(ctx, self)
	}
	directory := input.CWD
	if directory != "" && caller.valid && !filepath.IsAbs(directory) {
		if strings.TrimSpace(self.CWD) == "" {
			return nil, ActionOutput{}, fmt.Errorf(
				"new: caller working directory is required to resolve relative cwd %q",
				directory,
			)
		}
		if !filepath.IsAbs(self.CWD) {
			return nil, ActionOutput{}, fmt.Errorf("new: caller working directory %q is not absolute", self.CWD)
		}
		directory = filepath.Join(self.CWD, directory)
	} else if directory == "" && caller.valid {
		if strings.TrimSpace(self.CWD) == "" {
			// Without --cwd the CLI would start the chat in this server's own directory.
			return nil, ActionOutput{}, fmt.Errorf("new: caller working directory is unknown: pass an absolute cwd")
		}
		directory = self.CWD
	}
	var nameClaim chat.NameReservation
	if strings.TrimSpace(input.Name) == "" {
		if directory == "" {
			return nil, ActionOutput{}, fmt.Errorf(
				"name is required: no working directory is known to look up a workbench",
			)
		}
		effective, err := pfmconfig.LoadRuntime("")
		if err != nil {
			return nil, ActionOutput{}, fmt.Errorf("new: name the chat: %w", err)
		}
		service.nameMutex.Lock()
		reserved := make([]string, 0, len(service.pendingNames))
		for name := range service.pendingNames {
			reserved = append(reserved, name)
		}
		claim, found, err := chat.ReserveWorkbenchName(
			ctx,
			directory,
			service.backend.warnings,
			&effective,
			reserved...)
		if err == nil && found {
			if service.pendingNames == nil {
				service.pendingNames = make(map[string]struct{})
			}
			service.pendingNames[claim.Name] = struct{}{}
		}
		service.nameMutex.Unlock()
		if err != nil {
			return nil, ActionOutput{}, fmt.Errorf("new: name the chat: %w", err)
		}
		if !found {
			return nil, ActionOutput{}, fmt.Errorf("name is required outside a workbench")
		}
		input.Name = claim.Name
		nameClaim = claim
		ctx = chat.WithWorkbenchNameReservation(ctx, claim)
		defer func() {
			if releaseErr := claim.Release(); releaseErr != nil {
				returnErr = errors.Join(
					returnErr,
					fmt.Errorf("new: release automatic name %s: %w", claim.Name, releaseErr),
				)
				output.Status = statusError
				if output.Code == 0 {
					output.Code = 1
				}
				output.Message = returnErr.Error()
			}
			service.nameMutex.Lock()
			delete(service.pendingNames, claim.Name)
			service.nameMutex.Unlock()
		}()
	}
	args := []string{chatCommand, "new", "--name", input.Name}
	launch, benchNote := newLaunchArgs(input, caller, directory)
	args = append(args, launch...)
	if input.Cache != "" {
		if input.Cache != "1h" && input.Cache != "5m" {
			return nil, ActionOutput{}, fmt.Errorf("new: cache must be 1h|5m")
		}
		args = append(args, "--cache", input.Cache)
	}
	if input.Model != "" {
		args = append(args, "--model", input.Model)
	}
	if input.Effort != "" {
		args = append(args, "--effort", input.Effort)
	}
	if input.AgentRole != "" {
		args = append(args, "--agent-role", input.AgentRole)
	}
	if input.Await {
		args = append(args, "--await")
	}
	if input.Timeout != nil {
		args = append(args, "--timeout", fmt.Sprint(*input.Timeout))
	}
	if input.Settle != 0 {
		args = append(args, "--settle", fmt.Sprint(input.Settle))
	}
	if input.Progress {
		args = append(args, "--progress")
	}
	if input.Attach {
		args = append(args, "--attach")
	}
	if input.Prompt != "" {
		args = append(args, input.Prompt)
	}
	result, output, returnErr = service.cliAction(ctx, args...)
	if returnErr == nil && output.Code == 0 && errors.Is(caller.err, resolve.ErrNotRegistered) {
		output.Message = "caller seat not registered yet; born in a new tab of its place's Herdr workspace"
	}
	if benchNote != "" {
		output.Message = strings.TrimSpace(output.Message + "\n" + benchNote)
	}
	if nameClaim.Name != "" && returnErr == nil && output.Code == 0 {
		if commitErr := nameClaim.Commit(); commitErr != nil {
			returnErr = fmt.Errorf("new: commit automatic name %s: %w", nameClaim.Name, commitErr)
			output = ActionOutput{Status: statusError, Code: 1, Message: returnErr.Error()}
		}
	}
	return result, output, returnErr
}

// chatOpen never routes through cliTargetAction/Dispatch: that seam ends in
// action.Dispatch, whose K1 non-terminal branch only ever prints the eval
// line for a shell wrapper to `eval` — the MCP daemon has no shell reading
// its stdout, so the line went nowhere and nothing opened. open instead
// takes chat.OpenDetachedTarget, the verb layer's own door for a caller with no
// terminal to attach: the same resolution and the same preparation `pfm chat
// open` runs, ending in action.Executor.Open's detached mode instead of an eval
// line. The request's caller is carried (withBirthCaller), so a revive is placed as `pfm chat open` places it.
func (service *Service) chatOpen(
	ctx context.Context,
	request *mcp.CallToolRequest,
	input TargetInput,
) (*mcp.CallToolResult, ActionOutput, error) {
	local, crosses := service.linkTarget(input.Target)
	if crosses { // the ssh attach line, for the caller's terminal to run
		return service.cliAction(ctx, chatCommand, "open", input.Target)
	}
	ctx, target, err := service.cliTargetForRequest(ctx, request, local)
	if err != nil {
		return nil, callerActionFailure(err), err
	}
	caller, err := service.backend.callerForRequest(ctx, requestMeta(request))
	if err != nil {
		return nil, callerActionFailure(err), err
	}
	return service.chatOpenDetached(service.withBirthCaller(ctx, "mcp.open", caller), target)
}

func (service *Service) chatOpenDetached(
	ctx context.Context,
	target string,
) (*mcp.CallToolResult, ActionOutput, error) {
	if strings.TrimSpace(target) == "" {
		return nil, ActionOutput{}, fmt.Errorf("target is required")
	}
	// The daemon carries only a thin projection of the machine's config
	// (server.go's Runtime); a real open needs the FULL config — every
	// configured Codex/OpenCode account among them — so it is loaded fresh
	// here, exactly as a bare CLI invocation would load it.
	effective, err := pfmconfig.LoadRuntime("")
	if err != nil {
		return nil, ActionOutput{}, fmt.Errorf("open: load machine config: %w", err)
	}
	// Resolved exactly as `pfm chat open` resolves it — by name, id prefix or
	// socket — because a name is how a caller addresses a chat. A door
	// matching only the indexed id answers a perfectly good name with an
	// absence.
	resolved, err := chat.Target(ctx, target, &effective)
	// Absence and a fleet that could not be read are different answers: a refusal (no such chat, several) is a
	// receipt, a lookup that could not run a tool error.
	if refusal, ok := asRefusal(chat.TargetRefusal(err, target)); ok {
		return nil, ActionOutput{Status: refusal.Status, Code: refusal.Code, Message: refusal.Message}, nil
	}
	if err != nil {
		failed := chat.LookupFailed(err)
		output := ActionOutput{Status: failed.Status, Code: failed.Code, Message: failed.Message}
		return nil, output, fmt.Errorf("open: %w", err)
	}
	result, err := chat.OpenDetachedTarget(ctx, resolved, service.backend.warnings, &effective)
	if err != nil {
		output := ActionOutput{Status: statusError, Code: spawn.FailureCode(err), Message: err.Error()}
		return nil, output, fmt.Errorf("open: %w", err)
	}
	return nil, ActionOutput{Status: "ok", Code: 0, Message: openMessage(result)}, nil
}

// openMessage is what open tells its caller: where the chat lives, how it
// was opened, and every warning about it — a caller with no terminal reads
// nothing else.
func openMessage(result action.OpenResult) string {
	message := fmt.Sprintf("%s %s on socket %s", result.State, result.Name, result.Socket)
	if result.Detail != "" {
		message += " — " + result.Detail
	}
	for _, warning := range result.Warnings {
		message += " — WARNING: " + warning
	}
	return message
}

func (service *Service) chatName(
	ctx context.Context,
	request *mcp.CallToolRequest,
	input NameInput,
) (*mcp.CallToolResult, ActionOutput, error) {
	if strings.TrimSpace(input.Name) == "" || strings.ContainsAny(input.Name, "\r\n\x00") {
		return nil, ActionOutput{}, fmt.Errorf("name must be one non-empty line")
	}
	if err := naming.ValidateLabel(input.Name); err != nil {
		return nil, ActionOutput{}, err
	}
	ctx, target, err := service.cliTargetForRequest(ctx, request, input.Target)
	if err != nil {
		return nil, callerActionFailure(err), err
	}
	return service.cliAction(ctx, chatCommand, "name", target, input.Name)
}

func (service *Service) chatKill(
	ctx context.Context,
	request *mcp.CallToolRequest,
	input KillInput,
) (*mcp.CallToolResult, ActionOutput, error) {
	local, crosses := service.linkTarget(input.Target)
	if crosses {
		args := []string{chatCommand, "kill", input.Target}
		if input.Exit {
			args = append(args, "--exit")
		}
		return service.cliAction(ctx, args...)
	}
	ctx, target, err := service.cliTargetForRequest(ctx, request, local)
	if err != nil {
		return nil, callerActionFailure(err), err
	}
	args := []string{chatCommand, "kill", target}
	if input.Exit {
		args = append(args, "--exit")
	}
	return service.cliAction(ctx, args...)
}

// chatExit ends the calling chat itself. The caller is only ever this
// request's own identity (_meta.pfmProxy or _meta.threadId): a request with
// none is refused even where cliTargetForRequest would let "self" fall
// through to the CLI, because that ambient path reads the MCP server
// process's environment, never the chat asking. The exit verb returns once
// the finisher is spawned; it never waits for the pane, which closes only
// after the caller's own turn ends.
func (service *Service) chatExit(
	ctx context.Context,
	request *mcp.CallToolRequest,
	_ ExitInput,
) (*mcp.CallToolResult, ActionOutput, error) {
	caller, err := service.backend.callerForRequest(ctx, requestMeta(request))
	if err != nil {
		return nil, ActionOutput{}, fmt.Errorf("exit: resolve caller: %w", err)
	}
	if !caller.valid {
		detail := caller.detail
		if !caller.present {
			detail = noCallerIdentityForExit
			if !service.backend.allowAmbientIdentity {
				detail = noAmbientCallerRemedy
			}
		}
		failure := callerRefusal{status: identityFailureStatus(caller.err), message: "exit: nothing ended: " + detail}
		return nil, callerActionFailure(failure), failure
	}
	self, err := service.resolvedSelf(ctx, caller)
	if err != nil {
		return nil, ActionOutput{}, fmt.Errorf("exit: resolve caller: %w", err)
	}
	if service.backend.chat == nil {
		return nil, ActionOutput{}, fmt.Errorf("exit: chat verb layer is not configured")
	}
	outcome, err := service.backend.chat.Exit(ctx, self)
	if err != nil {
		output := ActionOutput{Status: statusError, Code: 1, Message: err.Error()}
		return nil, output, fmt.Errorf("exit: %w", err)
	}
	return nil, ActionOutput{
		Status: "ok", Code: 0,
		Message: "exit scheduled: " + strings.TrimSpace(outcome) +
			" — reply one line and end this turn; the pane closes once the turn is over",
	}, nil
}

// noCallerIdentityForExit is exit's refusal on a server that would
// otherwise answer "self" from its own process environment (stdio): that
// environment belongs to whatever launched the server, so exit never
// reads it.
const noCallerIdentityForExit = "this MCP request carries no caller identity " +
	"(_meta.pfmProxy or _meta.threadId), and exit never reads the server " +
	"process's own environment; run `pfm chat kill self --exit` from this chat's own shell instead"

func (service *Service) chatUnkill(
	ctx context.Context,
	request *mcp.CallToolRequest,
	input TargetInput,
) (*mcp.CallToolResult, ActionOutput, error) {
	ctx, target, err := service.cliTargetForRequest(ctx, request, input.Target)
	if err != nil {
		return nil, callerActionFailure(err), err
	}
	return service.cliTargetAction(ctx, "unkill", target)
}

func (service *Service) chatSave(
	ctx context.Context,
	request *mcp.CallToolRequest,
	input SaveInput,
) (*mcp.CallToolResult, ActionOutput, error) {
	// A bare word here is almost always a chat name reached for by habit, and
	// obeying it writes a transcript into a file of that name beside whatever
	// directory the server happens to sit in. Demand a path shape instead.
	if !strings.ContainsRune(input.Target, filepath.Separator) {
		return nil, ActionOutput{}, fmt.Errorf(
			"save target %q is not a file path: this verb appends a transcript to a FILE, "+
				"not to a chat — pass a path such as ./%s.md",
			input.Target, strings.TrimSpace(input.Target),
		)
	}
	target := input.Target
	transcriptPath := input.Transcript
	caller, err := service.backend.callerForRequest(ctx, requestMeta(request))
	if err != nil {
		return nil, ActionOutput{}, fmt.Errorf("save: resolve caller: %w", err)
	}
	needsCaller := !filepath.IsAbs(target) || transcriptPath == "" || !filepath.IsAbs(transcriptPath)
	if !caller.valid {
		if refusal, detail := service.selfCallerRefusal(caller); needsCaller && refusal != "" {
			failure := callerRefusal{status: refusal, message: "save: resolve caller: " + detail}
			return nil, callerActionFailure(failure), failure
		}
	} else {
		self, resolveErr := service.resolvedSelf(ctx, caller)
		if resolveErr != nil {
			return nil, ActionOutput{}, fmt.Errorf("save: resolve caller: %w", resolveErr)
		}
		ctx = chat.WithResolvedSelf(ctx, self)
		if !filepath.IsAbs(target) || (transcriptPath != "" && !filepath.IsAbs(transcriptPath)) {
			if strings.TrimSpace(self.CWD) == "" {
				return nil, ActionOutput{}, fmt.Errorf(
					"save: caller working directory is required to resolve relative paths",
				)
			}
			if !filepath.IsAbs(self.CWD) {
				return nil, ActionOutput{}, fmt.Errorf(
					"save: caller working directory %q is not absolute",
					self.CWD,
				)
			}
			if !filepath.IsAbs(target) {
				target = filepath.Join(self.CWD, target)
			}
			if transcriptPath != "" && !filepath.IsAbs(transcriptPath) {
				transcriptPath = filepath.Join(self.CWD, transcriptPath)
			}
		}
		if transcriptPath == "" {
			if strings.TrimSpace(self.Path) == "" {
				return nil, ActionOutput{}, fmt.Errorf(
					"save: caller transcript path is required when transcript is omitted",
				)
			}
			transcriptPath = self.Path
		}
	}
	args := []string{chatCommand, "save", target}
	if transcriptPath != "" {
		args = append(args, transcriptPath)
	}
	return service.cliAction(ctx, args...)
}

// cliTargetForRequest binds a validated request caller to context while
// preserving the literal self/me or raw-pane target consumed by typed verbs
// and the in-process CLI dispatcher. The HTTP daemon has no caller identity of
// its own, so the context carries the exact socket, pane and transcript instead.
func (service *Service) cliTargetForRequest(
	ctx context.Context,
	request *mcp.CallToolRequest,
	target string,
) (context.Context, string, error) {
	normalized := resolve.NormalizeTarget(target)
	isSelf := selfTarget(normalized)
	if !isSelf && !resolve.IsRawPane(normalized) {
		return ctx, target, nil
	}
	caller, err := service.backend.callerForRequest(ctx, requestMeta(request))
	if err != nil {
		return ctx, "", err
	}
	// The present/valid/ambient tri-state is decided in exactly one place —
	// selfCallerRefusal (server.go) — so this door and every handler that
	// refuses "self" can never drift apart on what counts as identity.
	if refusal, detail := service.selfCallerRefusal(caller); refusal != "" {
		if !isSelf {
			return ctx, "", callerRefusal{status: refusal, message: "resolve MCP raw pane: " + detail, detail: detail}
		}
		return ctx, "", callerRefusal{status: refusal, message: "resolve MCP self: " + detail, detail: detail}
	}
	if !caller.valid {
		// Not refused and not valid is the stdio server's ambient case: the
		// word "self" travels on to the CLI, which derives the identity from
		// the process that launched this server.
		return ctx, target, nil
	}
	self, err := service.resolvedSelf(ctx, caller)
	if err != nil {
		return ctx, "", err
	}
	return chat.WithResolvedSelf(ctx, self), target, nil
}

func (service *Service) resolvedSelf(ctx context.Context, caller callerIdentity) (headless.Chat, error) {
	path := caller.row.transcriptPath
	engine := caller.row.Engine
	if parsed, err := pfmengine.Parse(caller.identity.Engine); err == nil {
		engine = parsed
	}
	if service.backend.database != nil && caller.identity.ID != "" {
		switch engine {
		case pfmengine.Claude:
			transcript, found, err := service.backend.database.Transcript(ctx, caller.identity.ID)
			if err != nil {
				return headless.Chat{}, fmt.Errorf("resolve MCP self transcript %q: %w", caller.identity.ID, err)
			}
			if found && strings.TrimSpace(transcript.Path) != "" {
				path = transcript.Path
			}
		case pfmengine.Codex:
			lineage, found, err := service.backend.database.CodexLineage(ctx, caller.identity.ID)
			if err != nil {
				return headless.Chat{}, fmt.Errorf("resolve MCP self rollout %q: %w", caller.identity.ID, err)
			}
			if found && strings.TrimSpace(lineage.Newest.Path) != "" {
				path = lineage.Newest.Path
			}
		}
	}
	socket := caller.identity.SocketName
	if caller.identity.Backend == spawn.BackendHerdr {
		socket = caller.identity.SocketPath
	}
	if socket == "" {
		socket = filepath.Base(caller.identity.SocketPath)
	}
	return headless.Chat{
		Backend:        caller.identity.Backend,
		SeatID:         caller.identity.SeatID,
		HerdrWorkspace: caller.identity.HerdrWorkspace,
		Name:           caller.row.Name,
		ID:             caller.identity.ID,
		Engine:         engine,
		Path:           path,
		CWD:            caller.row.Dir,
		Socket:         socket,
		Session:        caller.identity.Session,
		Pane:           caller.identity.Pane,
		Live:           true,
	}, nil
}

func (service *Service) cliTargetAction(
	ctx context.Context,
	verb, target string,
) (*mcp.CallToolResult, ActionOutput, error) {
	if strings.TrimSpace(target) == "" {
		return nil, ActionOutput{}, fmt.Errorf("target is required")
	}
	return service.cliAction(ctx, chatCommand, verb, target)
}

func (service *Service) cliAction(ctx context.Context, args ...string) (*mcp.CallToolResult, ActionOutput, error) {
	if service.backend.dispatch == nil {
		output := ActionOutput{Status: statusError, Code: 1}
		return nil, output, fmt.Errorf("chat action in-process CLI dispatcher is not configured")
	}
	var stdout, stderr strings.Builder
	code := service.backend.dispatch(ctx, args, &stdout, &stderr)
	if refusal, ok := chat.ExitRefusal(code, cliRefusalMessage(stderr.String())); ok {
		return nil, ActionOutput{Status: refusal.Status, Code: refusal.Code, Message: refusal.Message}, nil
	}
	if code != 0 {
		message := strings.TrimSpace(stderr.String())
		if message == "" {
			message = strings.TrimSpace(stdout.String())
		}
		output := ActionOutput{Status: statusError, Code: code, Message: message}
		return nil, output, fmt.Errorf("pfm %s exited %d: %s", strings.Join(args, " "), code, message)
	}
	// A verb that exited 0 can still have written a warning — `pfm chat kill`
	// says on stderr when it only de-listed a row. Dropping it here is how the
	// caller came to read a bare "killed <id>" for a chat nothing was closed
	// for: an incomplete answer that reads like a complete one.
	message := strings.TrimSpace(stdout.String())
	if warning := strings.TrimSpace(stderr.String()); warning != "" {
		if message == "" {
			message = warning
		} else {
			message += "\n" + warning
		}
	}
	return nil, ActionOutput{Status: "ok", Code: 0, Message: message}, nil
}
