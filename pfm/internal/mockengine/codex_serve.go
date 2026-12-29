package mockengine

// `codex app-server` and the screen that runs on it. Over stdio the server answers one request a line. With
// --listen unix://PATH it answers them in websocket text frames, as Codex does, and hosts the session of the
// screen `codex --remote unix://PATH`: its hooks, rollout and MCP child are the server's. The screen is a
// dumb relay of its terminal, over a private path of the same socket.

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

const (
	codexScreenPath = "/screen"
	// codexExitStatus is the close status of a screen's connection less the session's exit code.
	codexExitStatus = 4000
)

// codexUnixAddress is the unix socket flag names in args, "" for none.
func codexUnixAddress(args []string, flag string) string {
	for index, argument := range args {
		if argument == "--" {
			break
		}
		if argument == flag && index+1 < len(args) {
			argument = flag + "=" + args[index+1]
		}
		if path, ok := strings.CutPrefix(argument, flag+"=unix://"); ok {
			return path
		}
	}
	return ""
}

func codexAppServer(proc *process) int {
	if socket := codexUnixAddress(proc.args, "--listen"); socket != "" {
		return codexListenServer(proc, socket)
	}
	if len(proc.script.RateLimits) == 0 {
		warn(proc.stderr, "codex app-server JSON-RPC is unpinned — supply rate_limits in the scenario")
		return ExitUnpinned
	}
	scanner := bufio.NewScanner(proc.stdin)
	scanner.Buffer(make([]byte, 64*1024), 1<<20)
	encoder := json.NewEncoder(proc.stdout)
	for scanner.Scan() {
		reply := codexReply(proc, scanner.Bytes(), nil)
		if reply == nil {
			continue
		}
		if err := encoder.Encode(reply); err != nil {
			warn(proc.stderr, "write app-server reply: %v", err)
			return ExitUsage
		}
	}
	if err := scanner.Err(); err != nil {
		warn(proc.stderr, "read app-server requests: %v", err)
		return ExitUsage
	}
	return 0
}

// codexReply answers one request line, nil for a notification; host is the listening server's session, nil
// over stdio.
func codexReply(proc *process, line []byte, host *codexHost) map[string]any {
	var request struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	reply := map[string]any{"jsonrpc": "2.0"}
	if err := json.Unmarshal(line, &request); err != nil {
		warn(proc.stderr, "decode app-server request: %v", err)
		reply["id"] = nil
		reply["error"] = codexError(-32700, "parse app-server request: "+err.Error())
		return reply
	}
	if len(request.ID) == 0 {
		return nil
	}
	reply["id"] = request.ID
	var result any
	var err error
	switch {
	case request.Method == "initialize":
		result = map[string]any{}
	case request.Method == "account/rateLimits/read" && len(proc.script.RateLimits) != 0:
		result = map[string]any{"rateLimits": proc.script.RateLimits}
	case request.Method == "hooks/list" || request.Method == "config/value/write":
		result, err = codexHookRPC(proc, request.Method, request.Params)
	case host != nil && strings.HasPrefix(request.Method, "thread/") || host != nil && request.Method == "turn/start":
		result, err = host.thread(request.Method, request.Params)
	default:
		reply["error"] = codexError(-32601, "unknown method "+request.Method)
		return reply
	}
	switch {
	case errors.Is(err, errCodexNoMethod):
		reply["error"] = codexError(-32601, "unknown method "+request.Method)
	case err != nil:
		warn(proc.stderr, "%s: %v", request.Method, err)
		reply["error"] = codexError(-32602, err.Error())
	default:
		reply["result"] = result
	}
	return reply
}

var errCodexNoMethod = errors.New("unknown method")

// codexListKey holds the entries of an app server's list answer.
const codexListKey = "data"

// codexError is an app server's JSON-RPC error object.
func codexError(code int, message string) map[string]any {
	return map[string]any{"code": code, "message": message}
}

// codexHost is what a listening server knows of the session it hosts, "" thread for none.
type codexHost struct {
	mu              sync.Mutex
	id, path, cwd   string
	created         int64
	frames, renames chan string
	hosting         sync.WaitGroup
	taken           bool // a screen is or was attached
	closed          bool // the server is leaving: no screen is attached any more
}

func (host *codexHost) thread(method string, raw json.RawMessage) (any, error) {
	var params struct {
		ThreadID string `json:"threadId"`
		Name     string `json:"name"`
		Input    []struct {
			Text string `json:"text"`
		} `json:"input"`
	}
	if err := json.Unmarshal(raw, &params); err != nil {
		return nil, fmt.Errorf("decode %s: %w", method, err)
	}
	host.mu.Lock()
	defer host.mu.Unlock()
	if method == "thread/loaded/list" {
		loaded := []string{}
		if host.id != "" {
			loaded = append(loaded, host.id)
		}
		return map[string]any{codexListKey: loaded}, nil
	}
	var queue chan string
	var text string
	switch method {
	case "thread/read":
	case "turn/start":
		words := make([]string, 0, len(params.Input))
		for _, input := range params.Input {
			words = append(words, input.Text)
		}
		queue, text = host.frames, strings.Join(words, "\n")
	case "thread/name/set":
		queue, text = host.renames, params.Name
	default:
		return nil, errCodexNoMethod
	}
	if params.ThreadID == "" || params.ThreadID != host.id {
		return nil, fmt.Errorf("thread not found: %s", params.ThreadID)
	}
	if queue == nil {
		return map[string]any{"thread": map[string]any{
			"id": host.id, "cwd": host.cwd, "createdAt": host.created, "parentThreadId": nil, "path": host.path,
		}}, nil
	}
	select {
	case queue <- text:
		return map[string]any{}, nil
	default:
		return nil, fmt.Errorf("%s: the thread takes no more", method)
	}
}

// codexHosted is a session a server hosts for a screen: it tells the server each thread it starts.
type codexHosted struct {
	*codexSession
	host *codexHost
}

func (hosted codexHosted) start(resumed bool) error {
	err := hosted.codexSession.start(resumed)
	hosted.publish()
	return err
}

func (hosted codexHosted) clear() error {
	err := hosted.codexSession.clear()
	hosted.publish()
	return err
}

func (hosted codexHosted) publish() {
	hosted.host.mu.Lock()
	defer hosted.host.mu.Unlock()
	hosted.host.id, hosted.host.path, hosted.host.cwd = hosted.threadID, hosted.rollout, hosted.proc.cwd
	hosted.host.created = time.Now().Unix()
}
