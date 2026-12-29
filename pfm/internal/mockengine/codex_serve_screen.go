// The listening app server and the screen that runs on it: one relays its terminal, the other hosts the session.

package mockengine

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/coder/websocket"
)

func codexListenServer(proc *process, socket string) int {
	listener, err := (&net.ListenConfig{}).Listen(proc.ctx, "unix", socket)
	if err != nil {
		warn(proc.stderr, "listen on %s: %v", socket, err)
		return ExitUsage
	}
	host := &codexHost{frames: make(chan string, 64), renames: make(chan string, 8)}
	server := &http.Server{ReadHeaderTimeout: time.Minute, Handler: http.HandlerFunc(
		func(writer http.ResponseWriter, request *http.Request) {
			connection, err := websocket.Accept(writer, request, nil)
			if err != nil {
				warn(proc.stderr, "accept: %v", err)
				return
			}
			connection.SetReadLimit(-1)
			defer func() { _ = connection.CloseNow() }()
			if request.URL.Path == codexScreenPath {
				host.attach(proc, connection)
				return
			}
			for {
				_, line, err := connection.Read(proc.ctx)
				if err != nil {
					return // the client went away
				}
				reply := codexReply(proc, line, host)
				if reply == nil {
					continue
				}
				encoded, err := json.Marshal(reply)
				if err == nil {
					err = connection.Write(proc.ctx, websocket.MessageText, encoded)
				}
				if err != nil {
					warn(proc.stderr, "write app-server reply: %v", err)
					return
				}
			}
		})}
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	select {
	case <-proc.ctx.Done():
	case err := <-served:
		warn(proc.stderr, "serve %s: %v", socket, err)
		return ExitUsage
	}
	host.mu.Lock()
	host.closed = true // no screen joins the group once it is waited on
	host.mu.Unlock()
	host.hosting.Wait() // the session's SessionEnd runs before the server ends
	if err := server.Close(); err != nil {
		warn(proc.stderr, "close %s: %v", socket, err)
		return ExitUsage
	}
	return 0
}

// codexTerminal writes a hosted session's screen to its connection.
type codexTerminal struct{ connection *websocket.Conn }

func (terminal codexTerminal) Write(frame []byte) (int, error) {
	// Not the server's context: the session paints its way out after that one ended.
	if err := terminal.connection.Write(context.Background(), websocket.MessageBinary, frame); err != nil {
		return 0, err
	}
	return len(frame), nil
}

// attach runs the one session of the screen on connection, whose first message is its command line.
func (host *codexHost) attach(server *process, connection *websocket.Conn) {
	var args []string
	_, hello, err := connection.Read(server.ctx)
	if err == nil {
		err = json.Unmarshal(hello, &args)
	}
	host.mu.Lock()
	taken := host.taken || host.closed
	if err == nil && !taken {
		host.taken = true // only a screen that said its command line is one
		host.hosting.Add(1)
	}
	host.mu.Unlock()
	if err != nil || taken {
		warn(server.stderr, "refuse a screen (one already %t): %v", taken, err)
		return
	}
	defer host.hosting.Done()
	keys, typed := io.Pipe()
	defer func() { _ = keys.Close() }()
	go func() {
		for {
			// Ends with the connection, never with the server: a context would close it under the last frames.
			_, input, err := connection.Read(context.Background())
			if err == nil {
				_, err = typed.Write(input)
			}
			if err != nil {
				_ = typed.Close()
				return
			}
		}
	}()
	terminal := codexTerminal{connection}
	code := runCodexSession(&process{
		ctx: server.ctx, abort: server.abort, engine: server.engine, args: args,
		stdin: keys, stdout: terminal, stderr: terminal,
		env: server.env, script: server.script, cwd: server.cwd, pid: server.pid, recorder: server.recorder,
	}, parseCodexArgs(args), host)
	if err := connection.Close(websocket.StatusCode(codexExitStatus+code), ""); err != nil {
		warn(server.stderr, "close the screen: %v", err)
	}
}

// codexRemoteScreen is `codex --remote unix://PATH`: this terminal, for a session the server at PATH hosts.
func codexRemoteScreen(proc *process, socket string) int {
	client := &http.Client{
		Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return new(net.Dialer).DialContext(ctx, "unix", socket)
		}},
	}
	connection, _, err := websocket.Dial(
		proc.ctx,
		"ws://localhost"+codexScreenPath,
		&websocket.DialOptions{HTTPClient: client},
	)
	if err != nil {
		warn(proc.stderr, "reach the app server at %s: %v", socket, err)
		return ExitUsage
	}
	defer func() { _ = connection.CloseNow() }()
	connection.SetReadLimit(-1)
	restore, err := rawTerminal(proc.stdin, proc.stderr)
	if err != nil {
		warn(proc.stderr, "%v", err)
		return ExitUsage
	}
	defer restore()
	hello, err := json.Marshal(proc.args)
	if err == nil {
		err = connection.Write(proc.ctx, websocket.MessageText, hello)
	}
	if err != nil {
		warn(proc.stderr, "attach to %s: %v", socket, err)
		return ExitUsage
	}
	go func() {
		buffer := make([]byte, 256)
		for {
			count, err := proc.stdin.Read(buffer)
			if count > 0 {
				// What was typed into this terminal, so a test can tell a delivered message from a typed one.
				if recordErr := proc.recorder.write(
					"typed-"+strconv.Itoa(proc.pid),
					string(buffer[:count]),
				); recordErr != nil {
					warn(proc.stderr, "%v", recordErr)
				}
				if connection.Write(context.Background(), websocket.MessageBinary, buffer[:count]) != nil {
					return
				}
			}
			if err != nil {
				_ = connection.Close(websocket.StatusNormalClosure, "")
				return
			}
		}
	}()
	for {
		_, frame, err := connection.Read(proc.ctx)
		if status := websocket.CloseStatus(err); status >= codexExitStatus {
			return int(status) - codexExitStatus
		}
		if err != nil {
			if proc.ctx.Err() == nil && !errors.Is(err, os.ErrClosed) && websocket.CloseStatus(err) < 0 {
				warn(proc.stderr, "read from %s: %v", socket, err)
				return ExitUsage
			}
			return 0
		}
		if _, err := proc.stdout.Write(frame); err != nil {
			warn(proc.stderr, "paint: %v", err)
			return ExitUsage
		}
	}
}
