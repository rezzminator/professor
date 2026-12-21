package mcpserv

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/compose"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/resolve"
	"github.com/rezzminator/professor/pfm/internal/store"
)

const (
	lastToolName = "last"
	// defaultCaptureBytes bounds a whole-scrollback capture for the default
	// caller; maxCaptureBytes is the ceiling an explicit max_bytes may ask for.
	defaultCaptureBytes = 256 << 10
	maxCaptureBytes     = 4 << 20
	statusNotFound      = "not_found"
	statusNotRegistered = "not_registered"
)

const (
	killToolName = "kill"
	newToolName  = "new"
	saveToolName = "save"
)

var chatToolNames = []string{
	"call", "capture", "exit",
	"keys", killToolName, lastToolName, "ls", "name",
	newToolName, "open", "resolve",
	saveToolName, "status", "unkill", "whoami",
}

// chatInstructions is the chat part of every professor server's routing text.
const chatInstructions = "Message a chat → call; list chats → ls; who am I → whoami; start a chat or model run → new, never claude -p or pfm headless exec; kill a run once done, exit this chat; fork this conversation → pfm chat branch; is a chat idle or busy → status; its last answer → last; old transcripts → /chatlog; save my transcript → save. Chats are sessions, never sub-agents. end, modal, watch, stream, recover and history stay shell-only pfm chat commands."

// ToolNames returns the canonical advertised chat MCP roster. The jailed
// protocol test compares it to tools/list, so a registered tool cannot vanish
// from daemon status and doctor through a second hand-maintained list.
func ToolNames() []string {
	return append([]string(nil), chatToolNames...)
}

// Service owns one MCP server and its long-lived SQLite handle.
type Service struct {
	server       *mcp.Server
	backend      *backend
	nameMutex    sync.Mutex
	pendingNames map[string]struct{}
}

// Runtime is the already-loaded machine policy the stdio server shares with
// the command that started it. The server never re-reads machine config.
type Runtime struct {
	Clock        clock.Clock
	Paths        paths.Values
	Accounts     []pfmconfig.Account
	ConfigPath   string
	ClaudeBinary string
	CodexBinary  string
	// OpenCodeBinary is the configured OpenCode launch command; empty means
	// the registered OpenCode descriptor's default binary.
	OpenCodeBinary string
	DaemonAddress  string
	// Chat is the typed verb layer (production: chat.Verbs over the command's
	// runtime). Verbs not yet on it still reach package main through Dispatch.
	Chat ChatVerbs
	// Names is call's fleet roster rung (production: chat.NameResolver over
	// the command's runtime). Nil leaves call to its raw pane fallbacks.
	Names    chat.CallNameResolver
	Dispatch Dispatch
	// CallRoute, when set, delivers a local call before pfm's call engine (production: the chat
	// router, handing it to crosschat); handled false runs pfm's call engine. caller is the calling
	// chat's session id, "" when unknown.
	CallRoute CallRoute
	// Links, SelfName and RemoteChats are the machine's SSH links: Links decides which targets are
	// {link}:{chat} (those run through Dispatch on the remote machine), SelfName is the machine
	// column of local ls rows, RemoteChats lists each link's chats (all, or those of a repository
	// directory name) and the links that failed. Zero values leave every target local.
	Links       pfmconfig.LinkConfig
	SelfName    string
	RemoteChats RemoteChats
	// AllowAmbientIdentity is reserved for the stdio server, whose process is
	// launched by the calling chat. A shared HTTP daemon must leave it false:
	// its environment and ancestry identify the daemon's launcher, not the MCP
	// request that happens to be using it now.
	AllowAmbientIdentity bool
	// Store, when set, is the store (cache and shared state) the server reads
	// and writes; its owner closes it. Nil opens the on-disk store (store.Open)
	// and closes it with the server.
	Store *store.Store
}

// ChatVerbs is the slice of the chat verb layer this server calls typed. Its
// production value is chat.Verbs; tests substitute a recorder. MCP owns only
// the adaptation — input validation, payload bounds, the wire shape — never a
// second implementation of a verb.
type ChatVerbs interface {
	Last(context.Context, chat.LastRequest) (chat.LastResult, error)
	Status(context.Context, chat.StatusRequest) (headless.Status, error)
	List(context.Context, chat.ListRequest) (chat.ListResult, error)
	Exit(ctx context.Context, self headless.Chat) (string, error)
	Capture(ctx context.Context, target string, tail int) (chat.Captured, error)
	Keys(ctx context.Context, target string, request chat.KeysRequest) (chat.Keyed, error)
	Inspect(ctx context.Context, row compose.Row) (headless.Status, error)
	CallAnswer(ctx context.Context, result chat.CallResult, name string) (chat.CallResult, string, bool)
}

// Dispatch is the in-process command dispatcher used by stateful chat tools.
// The callback receives the same argv beginning with "chat" that the CLI
// receives after global flags have been handled.
type Dispatch func(context.Context, []string, io.Writer, io.Writer) int

// NewConfigured creates the production service over one command runtime.
func NewConfigured(version string, warnings io.Writer, runtime Runtime) (*Service, error) {
	backend, err := newBackendConfigured(warnings, runtime)
	if err != nil {
		return nil, err
	}
	return newService(version, backend), nil
}

func newService(version string, backend *backend) *Service {
	server := mcp.NewServer(&mcp.Implementation{
		Name:    pfmconfig.MCPRegistrationName(pfmconfig.MCPServerChat),
		Version: version,
	}, &mcp.ServerOptions{Instructions: chatInstructions})
	service := &Service{server: server, backend: backend}
	service.registerTools(server)
	return service
}

// Run serves until the transport closes.
func (service *Service) Run(ctx context.Context, transport mcp.Transport) error {
	return service.server.Run(ctx, transport)
}

// Server exposes the SDK server for in-memory protocol tests.
func (service *Service) Server() *mcp.Server {
	return service.server
}

// Close closes the long-lived store.
func (service *Service) Close() error {
	return service.backend.close()
}

// registerTools adds the chat family to server, bound to this service: its
// own server and every professor server carrying the chat family.
func (service *Service) registerTools(server *mcp.Server) {
	readOnly := &mcp.ToolAnnotations{ReadOnlyHint: true}
	mutating := &mcp.ToolAnnotations{ReadOnlyHint: false}
	mcp.AddTool(server, &mcp.Tool{
		Name:        "ls",
		Description: "Lists live and resumable chats as rows — \"what chats are running\", \"is there a chat named X\". Call ls{} or ls{project:\"substring\", all:true}. Scoped to the caller's repository when the caller resolves, else to every one, named in scope; all drops the scope and adds killed and background rows (pfm chat ls --all stays on live chats). Returns rows plus matched, truncated, scope, elsewhere, and the filter echoed back; rows empty with matched 0 = nothing matched; a tool error = the fleet could not be read. Address a row with call by its session or name.",
		Annotations: readOnly,
	}, obs.Tool("ls", service.chatLS))
	mcp.AddTool(server, &mcp.Tool{
		Name:        "resolve",
		Description: "Resolves one exact name to its tmux socket and pane — \"where does chat X live\", checking a target before call or keys. Call resolve{kind:\"label\", name:\"my-chat\"}. Returns status ok (code 0) with socket_path and pane; not_found (4) = no such chat, message says so; ambiguous (2) = several match, listed in candidates; a tool error = the resolver itself failed.",
		Annotations: readOnly,
	}, obs.Tool("resolve", service.chatResolve))
	mcp.AddTool(server, &mcp.Tool{
		Name:        "call",
		Description: "Types and submits a message into another live chat — every \"send / tell / message / reply to / call into chat X\" ask. Call call{target:\"my-chat\", message:\"…\"}; a broadcast passes targets:[\"a\",\"b\"], delivered in parallel; follow-up steers go in then. Cross-chat only — one independent chat addressing another; a sub-agent reports to its parent by returning its result and never calls this. Returns status delivered with proof; queued = target mid-turn, submits after; refused or undelivered = not sent, message says why; not_found (4) = no such chat; dead (3) = the chat is not running, message says how to revive it; a tool error = delivery itself broke. A broadcast returns results, one per target, and status delivered only when all took it, else partial or undelivered; a target whose delivery itself broke reports status error in results, never a tool error.",
		Annotations: mutating,
	}, obs.Tool("call", service.chatCall))
	mcp.AddTool(server, &mcp.Tool{
		Name:        "keys",
		Description: "Presses tmux keys in a live chat — \"press Escape / Enter in chat X\", accept a modal, interrupt a turn. Call keys{target:\"my-chat\", keys:[\"Escape\"]}; raw text is keys:[\"y\"] with literal:true. For a whole message use call; a sub-agent never drives its parent's pane. Returns status ok with count sent; not_found (4) = no such chat; dead (3) = the chat is not running, or its pane vanished mid-sequence, count says how many landed; refused (2) = this host cannot press that key; a tool error = an unknown key name, the valid ones listed. Same answers as pfm chat keys.",
		Annotations: mutating,
	}, obs.Tool("keys", service.chatKeys))
	mcp.AddTool(server, &mcp.Tool{
		Name:        "capture",
		Description: "Captures a live chat's screen text — \"what is on chat X's screen\", \"show me its scrollback\". Call capture{target:\"my-chat\"} or capture{target:\"my-chat\", tail_lines:200}. Returns status ok with text, the screen's last tail_lines rows after its trailing blank rows (truncated flags a cut, most recent kept); not_found (4) = no such chat; ambiguous (2) = several match; dead (3) = the chat is not running or its pane could not be read; a tool error = the capture could not run. Same text as pfm chat capture. For the last answer only, last; for a killed or old chat, use /chatlog.",
		Annotations: readOnly,
	}, obs.Tool("capture", service.chatCapture))
	mcp.AddTool(server, &mcp.Tool{
		Name:        "whoami",
		Description: "Reports THIS chat's own identity — \"who am I\", \"what is my address\" — the session name another chat targets with call. Call whoami{}. Returns status ok with session, socket_path, pane, engine, id; not_found = this transport carries no caller identity, message names the pfm chat command to run from the chat's own shell instead. A sub-agent has no chat identity — it reports to its parent by returning.",
		Annotations: readOnly,
	}, obs.Tool("whoami", service.chatWhoami))
	mcp.AddTool(server, &mcp.Tool{
		Name:        lastToolName,
		Description: "Returns the newest assistant answer of a chat — \"what did chat X just say\", \"read its last reply\". Call last{target:\"my-chat\"}. Returns text; else a status with code and message, as pfm chat last answers: not_found (4) = no such chat; not_answered (3) = no answer or no transcript yet; in_progress (1) = a Codex turn still running; unsupported (1) = OpenCode content; Claude and OpenCode return the newest answer written so far. For screen text, capture; for older turns, use /chatlog.",
		Annotations: readOnly,
	}, obs.Tool(lastToolName, service.chatLast))
	mcp.AddTool(server, &mcp.Tool{
		Name:        "status",
		Description: "Inspects one chat — \"is chat X idle / busy / dead\", \"what is it doing\". Call status{target:\"my-chat\"}; summary:true adds a digest of its last exchange, ask:true a live-screen answer. Returns name, state, idle_seconds (nonzero only while state is idle or error), context_pct and last; state error is a turn the model server ended (error names its kind, e.g. server_overloaded) and the chat waits at its prompt; state blocked is a chat held by a permission dialog, question or modal on its screen, waiting for its human to answer it; state dead is a result, not an error, with code 3 as pfm chat status exits; an unknown target answers state not-found with code 4 and message; a tool error = the status command failed.",
		Annotations: readOnly,
	}, obs.Tool("status", service.chatStatus))
	newInputSchema, err := jsonschema.For[NewInput](nil)
	if err != nil {
		panic(fmt.Sprintf("new input schema: %v", err))
	}
	newInputSchema.Properties["cache"].Enum = []any{"1h", "5m"}
	mcp.AddTool(server, &mcp.Tool{
		Name:        newToolName,
		Description: "MANDATORY for every chat or model run this chat starts — a seat, a worker, a probe, at any model, effort or agent role; never claude -p or pfm headless exec. Call new{name:\"auth-review\", model:\"claude-sonnet-5-5\", effort:\"xhigh\", agentRole:\"flights:foreman\", prompt:\"…\", await:true}. kill it once its job is done, or it stays listed in pfm ls. Returns status ok with the launch message, or with await the first answer; a tool error = the launch failed or its first turn hit an API error, its stderr in the message. Not for a helper inside THIS chat → a harness sub-agent.",
		Annotations: mutating,
		InputSchema: newInputSchema,
	}, obs.Tool(newToolName, service.chatNew))
	mcp.AddTool(server, &mcp.Tool{
		Name:        "open",
		Description: "Reopens a resumable (not live) chat in a pane — \"resume / reopen chat X\". Call open{target:\"my-chat\"}. Returns status ok with the open message; a tool error = no such resumable chat or the open failed, message carries its stderr. A live chat needs no opening — address it with call.",
		Annotations: mutating,
	}, obs.Tool("open", service.chatOpen))
	mcp.AddTool(server, &mcp.Tool{
		Name:        "name",
		Description: "Names or renames a live chat — \"call this chat X\", \"rename chat A to B\". Call name{target:\"self\", name:\"my-chat\"}. Returns status ok; a tool error = the name was empty or multi-line, the target did not resolve, or the rename failed, message says which.",
		Annotations: mutating,
	}, obs.Tool("name", service.chatName))
	mcp.AddTool(server, &mcp.Tool{
		Name:        killToolName,
		Description: "Hides a chat from the fleet — \"kill / hide / close chat X\". A live target is also ended (its pane and socket close); a resumable-only target is only hidden. Call kill{target:\"my-chat\"}. Returns status ok; a tool error = the target did not resolve or the kill failed, message says which. Reverse with unkill.",
		Annotations: mutating,
	}, obs.Tool(killToolName, service.chatKill))
	mcp.AddTool(server, &mcp.Tool{
		Name:        "exit",
		Description: "Ends THIS chat itself — \"exit / quit / close this chat\". Call exit{} as this chat's LAST action: then reply one line and end the turn — once the turn ends the pane closes, background work stops, and the chat is hidden from pfm ls; unkill reverses the hide. Only the main chat calls it; a sub-agent returns to its parent instead. Returns status ok, the exit scheduled; a tool error = this call carries no caller identity or the kill failed — nothing ended, unless the error says the chat is hidden with its pane still open. Another chat → kill.",
		Annotations: mutating,
	}, obs.Tool("exit", service.chatExit))
	mcp.AddTool(server, &mcp.Tool{
		Name:        "unkill",
		Description: "Restores a killed chat to the fleet listing — \"unkill / unhide chat X\", the reverse of kill. Call unkill{target:\"my-chat\"}. Returns status ok; a tool error = no killed chat by that name or the restore failed. It does not relaunch a pane — open does that.",
		Annotations: mutating,
	}, obs.Tool("unkill", service.chatUnkill))
	mcp.AddTool(server, &mcp.Tool{
		Name:        saveToolName,
		Description: "Appends a transcript snapshot plus environment snapshot to a FILE — \"save / dump this conversation to notes.md\". Call save{target:\"./notes/session.md\"}; the calling chat's own transcript by default. target is a file path, never a chat — a bare word is refused. Returns status ok with the write message; a tool error = the path had no directory separator, the transcript was not found, or the write failed.",
		Annotations: mutating,
	}, obs.Tool(saveToolName, service.chatSave))
}

type requestScopedCallEngine interface {
	WithIdentity(resolve.Identity, string) *chat.CallEngine
}

func requestMeta(request *mcp.CallToolRequest) mcp.Meta {
	if request == nil || request.Params == nil {
		return nil
	}
	return request.Params.Meta
}

func selfTarget(target string) bool {
	return target == "self" || target == "me"
}

func relativeResolveTarget(target string) bool {
	if selfTarget(target) {
		return true
	}
	if len(target) < 2 || target[0] != '%' {
		return false
	}
	return strings.Trim(target[1:], "0123456789") == ""
}

// noAmbientCallerRemedy explains a missing-identity refusal in terms an MCP
// caller can act on, instead of the config fact chat.sh's CLI-oriented
// wording states. The shared HTTP daemon (one process serving every chat on
// the machine) genuinely cannot derive who is calling it over this
// transport: Claude Code attaches no per-call caller identity, so there is
// nothing here to sign or resolve "self" against. A Codex chat is
// unaffected — its MCP client attaches _meta.threadId to every call, and
// that is what this daemon reads. The remedy is architectural, not
// something available to THIS call: run the equivalent `pfm chat ...`
// command from the chat's own shell, since that process IS the chat and can
// derive its own identity; or ask the operator to move this chat's MCP
// transport onto per-chat stdio (`pfm mcp serve --stdio`), which inherits
// ambient identity deliberately.
const noAmbientCallerRemedy = "MCP request has no _meta.threadId, and this " +
	"server is pfm's shared HTTP daemon (one process serving every chat on " +
	"the machine), so it cannot derive who is calling: Claude Code does not " +
	"attach per-call caller identity over this transport. Run the " +
	"equivalent `pfm chat ...` command from the chat's own shell instead — " +
	"that process IS the chat. A Codex chat should resolve automatically; " +
	"if it does not, its MCP client is not attaching _meta.threadId to this call."

func (service *Service) selfCallerRefusal(caller callerIdentity) (string, string) {
	if caller.valid {
		return "", ""
	}
	if caller.present {
		return identityFailureStatus(caller.err), caller.detail
	}
	if !service.backend.allowAmbientIdentity {
		return statusNotFound, noAmbientCallerRemedy
	}
	return "", ""
}

// callerForRequest binds a valid Codex _meta.threadId to a fresh call
// engine. A malformed or unknown metadata value remains usable only for an
// explicit target; self is refused by each stateful handler below.
func (service *Service) callEngineForRequest(
	ctx context.Context,
	request *mcp.CallToolRequest,
) (callService, callerIdentity, error) {
	caller, err := service.backend.callerForRequest(ctx, requestMeta(request))
	if err != nil {
		return nil, caller, err
	}
	if !caller.valid {
		return service.backend.callEngine, caller, nil
	}
	scoped, ok := service.backend.callEngine.(requestScopedCallEngine)
	if !ok {
		return nil, caller, fmt.Errorf("request-scoped MCP caller identity is unsupported by the call engine")
	}
	return scoped.WithIdentity(caller.identity, caller.row.Name), caller, nil
}

func (service *Service) chatLS(
	ctx context.Context,
	request *mcp.CallToolRequest,
	input LSInput,
) (*mcp.CallToolResult, LSOutput, error) {
	repo, scope, err := service.backend.lsScope(ctx, requestMeta(request), input)
	if err != nil {
		return nil, LSOutput{}, err
	}
	output, err := service.backend.listProjected(ctx, input, true, repo, true)
	output.Scope = scope
	if err == nil {
		output = service.withMachines(ctx, input, repo, output)
	}
	return nil, output, err
}

func (service *Service) chatResolve(
	ctx context.Context,
	request *mcp.CallToolRequest,
	input ResolveInput,
) (*mcp.CallToolResult, ResolveOutput, error) {
	kind := resolve.Kind(input.Kind)
	if kind != resolve.Label && kind != resolve.Session && kind != resolve.CxWindow {
		return nil, ResolveOutput{}, fmt.Errorf(
			"kind must be label, session, or cxwin",
		)
	}
	name := strings.TrimSpace(input.Name)
	if len(name) >= 2 && strings.HasPrefix(name, `"`) && strings.HasSuffix(name, `"`) {
		name = strings.TrimSpace(name[1 : len(name)-1])
	}
	relative := relativeResolveTarget(name)
	requiredEngine := ""
	if kind == resolve.CxWindow && !relative {
		requiredEngine = string(pfmengine.Codex)
	}
	callEngine, caller, err := service.callEngineForRequest(ctx, request)
	if err != nil {
		return nil, ResolveOutput{}, err
	}
	if refusal, detail := service.selfCallerRefusal(caller); relative && refusal != "" {
		return nil, ResolveOutput{Status: refusal, Code: 1, Candidates: detail}, nil
	}
	type kindResolver interface {
		ResolveKind(context.Context, string, resolve.Kind, string) (chat.CallTarget, int, string, error)
	}
	var target chat.CallTarget
	var code int
	var detail string
	if resolver, ok := callEngine.(kindResolver); ok {
		target, code, detail, err = resolver.ResolveKind(ctx, name, kind, requiredEngine)
	} else if requiredEngine != "" {
		target, code, detail, err = callEngine.ResolveEngine(ctx, name, requiredEngine)
	} else {
		target, code, detail, err = callEngine.Resolve(ctx, name)
	}
	if err == nil {
		err = chat.ResolveRefusal(code, detail, name)
	}
	status, message := "ok", ""
	if refusal, ok := asRefusal(err); ok {
		status, code, message = refusal.Status, refusal.Code, refusal.Message
	} else if err != nil {
		return nil, ResolveOutput{}, err
	}
	return nil, ResolveOutput{
		Status: status, Code: code, SocketPath: target.SocketPath,
		Pane: target.Pane, Candidates: detail, Message: message,
	}, nil
}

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
		return nil, WhoamiOutput{
			Status:     "ok",
			Session:    identity.Session,
			SocketPath: identity.SocketPath,
			SocketName: identity.SocketName,
			Pane:       identity.Pane,
			Engine:     identity.Engine,
			ID:         identity.ID,
			Source:     identity.Source,
			Recovered:  identity.Recovered,
		}, nil
	}
	if !service.backend.allowAmbientIdentity {
		return nil, WhoamiOutput{
			Status:  statusNotFound,
			Message: noAmbientCallerRemedy,
		}, nil
	}
	identifier, err := resolve.NewWhoami(resolve.WhoamiDependencies{CodexSeats: service.backend.codexSeats})
	if err != nil {
		return nil, whoamiFailure(resolve.Identity{}, err, err.Error()), nil
	}
	identity, err := identifier.Identify(ctx)
	if err != nil {
		return nil, whoamiFailure(identity, err, err.Error()), nil
	}
	return nil, WhoamiOutput{
		Status:     "ok",
		Session:    identity.Session,
		SocketPath: identity.SocketPath,
		SocketName: identity.SocketName,
		Pane:       identity.Pane,
		Engine:     identity.Engine,
		ID:         identity.ID,
		Source:     identity.Source,
		Recovered:  identity.Recovered,
	}, nil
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

// callerRefusal refuses a target this request's caller could not bind: message names the step, detail is the
// caller's own failure alone.
type callerRefusal struct{ status, message, detail string }

func (refusal callerRefusal) Error() string { return refusal.message }

func callerActionFailure(err error) ActionOutput {
	status := statusError
	var refusal callerRefusal
	if errors.As(err, &refusal) {
		status = refusal.status
	}
	return ActionOutput{Status: status, Code: 1, Message: err.Error()}
}

// asRefusal is the chat function's refusal err carries, when it carries one.
func asRefusal(err error) (chat.Refusal, bool) {
	var refusal chat.Refusal
	ok := errors.As(err, &refusal)
	return refusal, ok
}

// selfRefusalOf is the refusal of a self or raw-pane target this request's caller could not bind
// (cliTargetForRequest's callerRefusal), as the receipt keys and capture answer it.
func selfRefusalOf(err error) (chat.Refusal, bool) {
	var refused callerRefusal
	if !errors.As(err, &refused) {
		return chat.Refusal{}, false
	}
	return chat.Refusal{Status: refused.status, Code: chat.CodeUnknown, Message: refused.detail}, true
}

func (service *Service) chatKeys(
	ctx context.Context,
	request *mcp.CallToolRequest,
	input KeysInput,
) (*mcp.CallToolResult, KeysOutput, error) {
	if strings.TrimSpace(input.Target) == "" {
		return nil, KeysOutput{}, fmt.Errorf("target is required")
	}
	keys := chat.KeysRequest{
		Keys: input.Keys, Literal: input.Literal, Delay: chat.KeysDefaultDelay,
		Capture: input.Capture, Clock: service.backend.clock,
	}
	if err := keys.Validate(); err != nil {
		return nil, KeysOutput{}, err
	}
	if input.DelayMS != 0 {
		if input.DelayMS < 0 {
			return nil, KeysOutput{}, fmt.Errorf("delay_ms must not be negative")
		}
		keys.Delay = time.Duration(input.DelayMS) * time.Millisecond
	}
	output := KeysOutput{Status: "ok", Keys: append([]string(nil), input.Keys...)}
	ctx, target, err := service.cliTargetForRequest(ctx, request, input.Target)
	if refusal, ok := selfRefusalOf(err); ok {
		output.Status, output.Code, output.Message = refusal.Status, refusal.Code, refusal.Message
		return nil, output, nil
	}
	if err != nil {
		return nil, KeysOutput{}, err
	}
	if service.backend.chat == nil {
		return nil, KeysOutput{}, fmt.Errorf("keys verb is not configured")
	}
	keyed, err := service.backend.chat.Keys(ctx, target, keys)
	output.SocketPath, output.Pane = keyed.Seat.SocketPath, keyed.Seat.Pane
	output.Count, output.Text = keyed.Sent.Count, keyed.Sent.Screen
	if refusal, ok := asRefusal(err); ok {
		output.Status, output.Code, output.Message = refusal.Status, refusal.Code, refusal.Message
		return nil, output, nil
	}
	if err != nil {
		return nil, KeysOutput{}, fmt.Errorf("keys: %w", err)
	}
	return nil, output, nil
}

func (service *Service) chatCapture(
	ctx context.Context,
	request *mcp.CallToolRequest,
	input CaptureInput,
) (*mcp.CallToolResult, CaptureOutput, error) {
	lines := 40
	if input.TailLines != nil {
		lines = *input.TailLines
	}
	if lines < 1 || lines > 1000 {
		return nil, CaptureOutput{}, fmt.Errorf("tail_lines must be between 1 and 1000")
	}
	maxBytes := defaultCaptureBytes
	if input.MaxBytes != nil {
		maxBytes = *input.MaxBytes
	}
	if maxBytes < 1 || maxBytes > maxCaptureBytes {
		return nil, CaptureOutput{}, fmt.Errorf("max_bytes must be between 1 and %d", maxCaptureBytes)
	}
	ctx, target, err := service.cliTargetForRequest(ctx, request, input.Target)
	if refusal, ok := selfRefusalOf(err); ok {
		return nil, CaptureOutput{Status: refusal.Status, Code: refusal.Code, Message: refusal.Message}, nil
	}
	if err != nil {
		return nil, CaptureOutput{}, err
	}
	if service.backend.chat == nil {
		return nil, CaptureOutput{}, fmt.Errorf("capture verb is not configured")
	}
	captured, err := service.backend.chat.Capture(ctx, target, lines)
	output := CaptureOutput{Status: "ok", SocketPath: captured.Seat.SocketPath, Pane: captured.Seat.Pane}
	if refusal, ok := asRefusal(err); ok {
		output.Status, output.Code, output.Message = refusal.Status, refusal.Code, refusal.Message
		return nil, output, nil
	}
	if err != nil {
		return nil, CaptureOutput{}, fmt.Errorf("capture: %w", err)
	}
	// The byte bound is this door's payload limit, applied after the tail, keeping the most recent screen.
	output.Text, output.Truncated = captured.Text, captured.Truncated
	if len(output.Text) > maxBytes {
		output.Text, output.Truncated = tailBytes(output.Text, maxBytes), true
	}
	output.Bytes = len(output.Text)
	return nil, output, nil
}

// tailBytes keeps the last budget bytes of text without splitting a rune.
func tailBytes(text string, budget int) string {
	if len(text) <= budget {
		return text
	}
	cut := len(text) - budget
	for cut < len(text) && !utf8.RuneStart(text[cut]) {
		cut++
	}
	return text[cut:]
}

// lastReceipt is the last tool's receipt of the refusal a failed last answer stands for (chat.LastRefusal); typed
// is the target as the request spelled it.
func lastReceipt(err error, result chat.LastResult, target, typed string) (LastOutput, bool) {
	refusal, ok := asRefusal(chat.LastRefusal(err, result, target))
	return LastOutput{Target: typed, Status: refusal.Status, Code: refusal.Code, Message: refusal.Message}, ok
}

// statusAnswer is the status tool's receipt of what chat status returned: a refusal (chat.TargetRefusal) with its
// code and message, else the status with chat.StatusCode; a status that could not be read is the tool error.
func statusAnswer(status headless.Status, err error, target string) (StatusOutput, error) {
	if refusal, ok := asRefusal(chat.TargetRefusal(err, target)); ok {
		output := StatusOutput{Name: target, State: refusal.Status}
		if refusal.Code == chat.CodeUnknown {
			output = statusOutput(headless.Missing(target))
		}
		output.Code, output.Message = refusal.Code, refusal.Message
		return output, nil
	}
	if err != nil {
		return StatusOutput{}, fmt.Errorf("status: %w", err)
	}
	output := statusOutput(status)
	output.Code = chat.StatusCode(status)
	return output, nil
}

// cliRefusalMessage is a refusal `pfm chat {verb}` printed, without its door's prefix: the last stderr line less
// "pfm chat: " or "pfm chat {verb}: ".
func cliRefusalMessage(stderr string) string {
	lines := strings.Split(strings.TrimSpace(stderr), "\n")
	line := lines[len(lines)-1]
	if rest, ok := strings.CutPrefix(line, "pfm chat"); ok {
		if _, message, found := strings.Cut(rest, ": "); found {
			return message
		}
	}
	return line
}
