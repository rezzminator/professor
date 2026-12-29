package mockengine

// What a running Codex keeps for others on its machine: crosschat's server of its config.toml, alive for the
// session's life, and the queue `codex queue --thread=ID --message=TEXT` puts a prompt in.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/BurntSushi/toml"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// crosschatPlugin is the plugin whose Codex server and OpenCode plugin the fakes run, once a scenario names it.
const crosschatPlugin = "crosschat@professor"

// codexExec is the subcommand of a one-shot run.
const codexExec = "exec"

// codexLive is one interactive thread as others reach it. nil is a thread nothing reaches.
type codexLive struct {
	server *mcp.ClientSession
	queue  net.Listener
	record string // names the queue's socket under the thread's id
	frames chan<- string
}

func codexQueueRecord(home, thread string) string { return filepath.Join(home, "queue", thread) }

// goLive opens the thread's queue and starts crosschat's server, for a scenario that names the plugin and a
// home whose config.toml has the server.
func (session *codexSession) goLive() error {
	if session.live != nil || session.call.subcommand == codexExec ||
		session.proc.script.Plugins[crosschatPlugin] == "" {
		return nil
	}
	server, err := session.mcpServer("crosschat")
	if err != nil {
		warn(session.proc.stderr, "%v", err)
		return nil
	}
	record := codexQueueRecord(session.codexHome, session.threadID)
	if err := os.MkdirAll(filepath.Dir(record), 0o700); err != nil {
		return fmt.Errorf("create the queue directory: %w", err)
	}
	socket := filepath.Join(filepath.Dir(record), strconv.Itoa(os.Getpid())+".sock")
	queue, err := (&net.ListenConfig{}).Listen(session.proc.ctx, "unix", socket)
	if err != nil {
		return fmt.Errorf("open the thread's queue: %w", err)
	}
	if session.frames == nil {
		session.frames = make(chan string, 64)
	}
	live := &codexLive{queue: queue, record: record, frames: session.frames}
	session.live = live
	if err := os.WriteFile(record, []byte(socket), 0o600); err != nil {
		return fmt.Errorf("write %s: %w", record, err)
	}
	go live.listen()
	command := exec.Command(server.Command, server.Args...)
	command.Dir, command.Env = session.proc.cwd, session.mcpEnviron()
	live.server, err = session.proc.mcpClient().Connect(
		context.WithoutCancel(session.proc.ctx), &mcp.CommandTransport{Command: command}, nil,
	)
	if err != nil {
		return fmt.Errorf("start the crosschat server: %w", err)
	}
	return nil
}

// listen takes one prompt per connection until the queue closes, answering each it took.
func (live *codexLive) listen() {
	for {
		connection, err := live.queue.Accept()
		if err != nil {
			return // closed with the session
		}
		text, err := io.ReadAll(connection)
		if err == nil && len(text) > 0 {
			live.frames <- string(text)
			_, _ = connection.Write([]byte("queued"))
		}
		_ = connection.Close()
	}
}

// incoming is the prompts others give the thread.
func (session *codexSession) incoming() <-chan string { return session.frames }

// renamed is the names others give the thread.
func (session *codexSession) renamed() <-chan string { return session.renames }

// goDark ends the thread's server and closes its queue.
func (session *codexSession) goDark() error {
	live := session.live
	if live == nil {
		return nil
	}
	session.live = nil
	failures := errors.Join(live.queue.Close(), os.Remove(live.record))
	if live.server != nil {
		failures = errors.Join(failures, live.server.Close())
	}
	return failures
}

// codexQueue is `codex queue`: it hands the message to the process running the thread.
func codexQueue(proc *process, call codexInvocation) int {
	err := func() error {
		socket, err := os.ReadFile(codexQueueRecord(codexHomeDir(proc), call.threadID))
		if err != nil {
			return fmt.Errorf("no running thread %s: %w", call.threadID, err)
		}
		connection, err := (&net.Dialer{}).DialContext(proc.ctx, "unix", string(socket))
		if err != nil {
			return fmt.Errorf("reach thread %s: %w", call.threadID, err)
		}
		defer func() { _ = connection.Close() }()
		if err := proc.recorder.write("queued-"+call.threadID, call.prompt); err != nil {
			return err
		}
		if _, err := io.WriteString(connection, call.prompt); err != nil {
			return fmt.Errorf("queue on thread %s: %w", call.threadID, err)
		}
		if err := connection.(*net.UnixConn).CloseWrite(); err != nil {
			return fmt.Errorf("queue on thread %s: %w", call.threadID, err)
		}
		if answer, err := io.ReadAll(connection); err != nil || string(answer) != "queued" {
			return fmt.Errorf("thread %s answered %q: %w", call.threadID, answer, err)
		}
		return nil
	}()
	if err != nil {
		warn(proc.stderr, "codex queue: %v", err)
		return ExitUsage
	}
	return 0
}

// codexServer is one [mcp_servers] table of a home's config.toml.
type codexServer struct {
	Command string   `toml:"command"`
	Args    []string `toml:"args"`
}

func (session *codexSession) mcpServer(name string) (codexServer, error) {
	var config struct {
		Servers map[string]codexServer `toml:"mcp_servers"`
	}
	path := filepath.Join(session.codexHome, "config.toml")
	if _, err := toml.DecodeFile(path, &config); err != nil {
		return codexServer{}, fmt.Errorf("read %s: %w", path, err)
	}
	server := config.Servers[name]
	if server.Command == "" {
		return codexServer{}, fmt.Errorf("%s has no [mcp_servers.%s] command", path, name)
	}
	return server, nil
}

func (session *codexSession) mcpEnviron() []string {
	return append(
		slices.Clone(session.environ),
		"TMUX="+session.proc.env("TMUX"),
		"TMUX_PANE="+session.proc.env("TMUX_PANE"),
		"CODEX_HOME="+session.codexHome,
		"CODEX_THREAD_ID="+session.threadID,
	)
}
