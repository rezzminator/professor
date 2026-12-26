package mockengine

// What a running Claude Code keeps for others on its machine: its record {config}/sessions/{pid}.json, the
// messaging socket the record names, and, for the plugins the scenario loads, their hooks and MCP servers.

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/rezzminator/professor/pfm/internal/claudeplugin"
)

// The status words of a sessions record.
const (
	claudeIdle    = "idle"
	claudeBusy    = "busy"
	claudeWaiting = "waiting"
)

const (
	pluginRootToken   = "${CLAUDE_PLUGIN_ROOT}"
	envClaudeSocket   = "CLAUDE_CODE_MESSAGING_SOCKET"
	envClaudePlugRoot = "CLAUDE_PLUGIN_ROOT"
)

// claudeLive is one interactive session as others see it. nil is a session that shows nothing.
type claudeLive struct {
	record   string // the sessions file
	started  int64
	socket   net.Listener
	frames   chan string // the prompts the socket took
	children []*mcp.ClientSession
}

// claudeSessionRecord is the part of a sessions file its readers use.
type claudeSessionRecord struct {
	PID        int    `json:"pid"`
	SessionID  string `json:"sessionId"`
	CWD        string `json:"cwd"`
	StartedAt  int64  `json:"startedAt"`
	Kind       string `json:"kind"`
	Status     string `json:"status"`
	Name       string `json:"name,omitempty"`
	NameSource string `json:"nameSource,omitempty"`
	Socket     string `json:"messagingSocketPath,omitempty"`
}

// loadedPlugins is the scenario's plugin directories whose ids the account's settings.json enables.
func loadedPlugins(configDir string, plugins map[string]string) ([]string, error) {
	if len(plugins) == 0 {
		return nil, nil
	}
	enabled, err := claudeplugin.EnabledPlugins(configDir)
	var roots []string
	for _, id := range enabled {
		if root := plugins[id]; root != "" {
			roots = append(roots, root)
		}
	}
	return roots, err
}

// goLive writes the session's record, before any hook runs, and opens its messaging socket when it has plugins,
// the only readers of it.
func (session *claudeSession) goLive() error {
	if session.live != nil || session.proc.script.Quiet {
		return nil
	}
	directory := filepath.Join(session.configDir, "sessions")
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return fmt.Errorf("create %s: %w", directory, err)
	}
	pid := strconv.Itoa(os.Getpid())
	live := &claudeLive{
		record: filepath.Join(directory, pid+".json"), started: time.Now().UnixMilli(), frames: make(chan string, 64),
	}
	if len(session.plugins) > 0 {
		listener, err := (&net.ListenConfig{}).Listen(session.proc.ctx, "unix", filepath.Join(directory, pid+".sock"))
		if err != nil {
			return fmt.Errorf("open the messaging socket: %w", err)
		}
		live.socket = listener
		session.environ = append(session.environ, envClaudeSocket+"="+listener.Addr().String())
		if err := session.loadModule(listener.Addr().String()); err != nil {
			return err
		}
		go live.listen()
	}
	session.live = live
	return session.showStatus(claudeIdle)
}

// listen takes the frames sent to the socket, one JSON line each, until it closes.
func (live *claudeLive) listen() {
	for {
		connection, err := live.socket.Accept()
		if err != nil {
			return // closed with the session
		}
		go func() {
			defer func() { _ = connection.Close() }()
			lines := bufio.NewReader(connection)
			for {
				line, err := lines.ReadBytes('\n')
				if err != nil {
					return // the sender hung up
				}
				var frame struct {
					Type    string `json:"type"`
					Message struct {
						Content string `json:"content"`
					} `json:"message"`
				}
				if json.Unmarshal(line, &frame) != nil || frame.Type != roleUser || frame.Message.Content == "" {
					continue
				}
				if order, isOrder := strings.CutPrefix(frame.Message.Content, crosschatOrder); isOrder {
					live.perform(order)
					continue
				}
				live.frames <- frame.Message.Content
			}
		}()
	}
}

// showStatus writes the session's record as it stands now.
func (session *claudeSession) showStatus(status string) error {
	if session.live == nil {
		return nil
	}
	record := claudeSessionRecord{
		PID: os.Getpid(), SessionID: session.sessionID, CWD: session.proc.cwd, StartedAt: session.live.started,
		Kind: "interactive", Status: status,
	}
	if session.title != "" {
		record.Name, record.NameSource = session.title, "user"
	}
	if session.live.socket != nil {
		record.Socket = session.live.socket.Addr().String()
	}
	encoded, err := json.Marshal(record)
	if err != nil {
		return fmt.Errorf("encode the sessions record: %w", err)
	}
	staged := session.live.record + ".tmp"
	if err := os.WriteFile(staged, append(encoded, '\n'), 0o600); err != nil {
		return fmt.Errorf("write %s: %w", staged, err)
	}
	if err := os.Rename(staged, session.live.record); err != nil {
		return fmt.Errorf("publish %s: %w", session.live.record, err)
	}
	return nil
}

// incoming is the prompts sent to the session's socket.
func (session *claudeSession) incoming() <-chan string {
	if session.live == nil {
		return nil
	}
	return session.live.frames
}

// startPluginServers starts the MCP servers of the session's plugins; they run until it ends.
func (session *claudeSession) startPluginServers() error {
	if session.live == nil {
		return nil
	}
	for _, root := range session.plugins {
		path := filepath.Join(root, claudeManifestDir, claudePluginManifest)
		content, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("read %s: %w", path, err)
		}
		var manifest struct {
			Servers map[string]struct {
				Command string   `json:"command"`
				Args    []string `json:"args"`
			} `json:"mcpServers"`
		}
		if err := json.Unmarshal(
			[]byte(strings.ReplaceAll(string(content), pluginRootToken, root)),
			&manifest,
		); err != nil {
			return fmt.Errorf("decode %s: %w", path, err)
		}
		for name, server := range manifest.Servers {
			command := exec.Command(server.Command, server.Args...)
			command.Dir = session.proc.cwd
			command.Env = append(slices.Clone(session.environ),
				envClaudePlugRoot+"="+root, claudeSessionEnv+"="+session.sessionID)
			client := session.proc.mcpClient()
			child, err := client.Connect(
				context.WithoutCancel(session.proc.ctx),
				discoveringTransport{&mcp.CommandTransport{Command: command}},
				claudeMCPHandshake,
			)
			if err != nil {
				return fmt.Errorf("start plugin server %s: %w", name, err)
			}
			session.live.children = append(session.live.children, child)
		}
	}
	return nil
}

// goDark ends the session's servers, closes its socket and removes its record.
func (session *claudeSession) goDark() error {
	live := session.live
	if live == nil {
		return nil
	}
	session.live = nil
	var failures error
	for _, child := range live.children {
		failures = errors.Join(failures, child.Close())
	}
	if live.socket != nil {
		failures = errors.Join(failures, live.socket.Close())
	}
	if err := os.Remove(live.record); err != nil && !errors.Is(err, fs.ErrNotExist) {
		failures = errors.Join(failures, fmt.Errorf("remove %s: %w", live.record, err))
	}
	return failures
}
