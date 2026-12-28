package mockengine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const envClaudePlugRoot = "CLAUDE_PLUGIN_ROOT"

// defaultMCPServer is the server an mcp step calls when it names none: the chat tools.
const defaultMCPServer = "crosschat"

// claudeDiscoverMethod is the probe Claude Code (2.1.281 on) sends a stdio MCP server before initialize.
const claudeDiscoverMethod = "server/discover"

// claudeMCPHandshake is the protocol Claude Code initializes its MCP servers with. A client asking for
// the SDK's newest protocol (2026-07-28) sends the stateless server/discover itself and never
// initializes; Claude probes, then initializes whatever the probe answered.
var claudeMCPHandshake = &mcp.ClientSessionOptions{ProtocolVersion: "2025-11-25"}

// discoveringTransport opens an MCP connection as Claude Code does: the server/discover probe sent and
// its answer read before the handshake, which goes on whatever the server answered. A server that
// never answers the probe fails the connection when the context ends.
type discoveringTransport struct {
	inner mcp.Transport
}

func (transport discoveringTransport) Connect(ctx context.Context) (mcp.Connection, error) {
	connection, err := transport.inner.Connect(ctx)
	if err != nil {
		return nil, err
	}
	if err := probeDiscover(ctx, connection); err != nil {
		return nil, errors.Join(err, connection.Close())
	}
	return connection, nil
}

// probeDiscover sends the probe and reads up to its answer.
func probeDiscover(ctx context.Context, connection mcp.Connection) error {
	id, err := jsonrpc.MakeID("discover")
	if err != nil {
		return fmt.Errorf("make the %s id: %w", claudeDiscoverMethod, err)
	}
	if err := connection.Write(ctx, &jsonrpc.Request{ID: id, Method: claudeDiscoverMethod}); err != nil {
		return fmt.Errorf("send %s: %w", claudeDiscoverMethod, err)
	}
	for {
		message, err := connection.Read(ctx)
		if err != nil {
			return fmt.Errorf("read the answer to %s: %w", claudeDiscoverMethod, err)
		}
		if response, ok := message.(*jsonrpc.Response); ok && response.ID == id {
			return nil
		}
	}
}

// mcpClient is the MCP client an engine reaches its servers with.
func (proc *process) mcpClient() *mcp.Client {
	return mcp.NewClient(&mcp.Implementation{Name: "mock-engine", Version: proc.script.Version}, nil)
}

// claudeServer is one stdio MCP server a Claude config or plugin manifest declares.
type claudeServer struct {
	Type    string   `json:"type"`
	Command string   `json:"command"`
	Args    []string `json:"args"`
	env     []string
}

// pluginServers reads the MCP servers the session's plugins declare, by name.
func (session *claudeSession) pluginServers() (map[string]claudeServer, error) {
	servers := map[string]claudeServer{}
	for _, root := range session.plugins {
		path := filepath.Join(root, claudeManifestDir, claudePluginManifest)
		content, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", path, err)
		}
		var manifest struct {
			Servers map[string]claudeServer `json:"mcpServers"`
		}
		if err := json.Unmarshal(
			[]byte(strings.ReplaceAll(string(content), pluginRootToken, root)),
			&manifest,
		); err != nil {
			return nil, fmt.Errorf("decode %s: %w", path, err)
		}
		for name, server := range manifest.Servers {
			server.env = []string{envClaudePlugRoot + "=" + root}
			servers[name] = server
		}
	}
	return servers, nil
}

// startPluginServers starts the MCP servers of the session's plugins; they run until it ends.
func (session *claudeSession) startPluginServers() error {
	if session.live == nil {
		return nil
	}
	servers, err := session.pluginServers()
	if err != nil {
		return err
	}
	for name, server := range servers {
		command := exec.Command(server.Command, server.Args...)
		command.Dir = session.proc.cwd
		command.Env = append(append(slices.Clone(session.environ), server.env...),
			claudeSessionEnv+"="+session.sessionID)
		client := session.proc.mcpClient()
		child, err := client.Connect(
			context.WithoutCancel(session.proc.ctx),
			discoveringTransport{&mcp.CommandTransport{Command: command}},
			claudeMCPHandshake,
		)
		if err != nil {
			return fmt.Errorf("start plugin server %s: %w", name, err)
		}
		if session.live.children == nil {
			session.live.children = map[string]*mcp.ClientSession{}
		}
		session.live.children[name] = child
	}
	return nil
}

// mcpServer is the stdio server name: the --mcp-config one, else a plugin's.
func (session *claudeSession) mcpServer(name string) (claudeServer, error) {
	config := session.call.mcpConfig
	content := []byte(config)
	if config != "" && !strings.HasPrefix(strings.TrimSpace(config), "{") {
		path := config
		if !filepath.IsAbs(path) {
			path = filepath.Join(session.proc.cwd, path)
		}
		var err error
		content, err = os.ReadFile(path)
		if err != nil {
			return claudeServer{}, fmt.Errorf("read %s %q: %w", flagMCPConfig, path, err)
		}
	}
	var document struct {
		Servers map[string]claudeServer `json:"mcpServers"`
	}
	if config != "" {
		if err := json.Unmarshal(content, &document); err != nil {
			return claudeServer{}, fmt.Errorf("decode %s %q: %w", flagMCPConfig, config, err)
		}
	}
	server, present := document.Servers[name]
	if !present {
		plugins, err := session.pluginServers()
		if err != nil {
			return claudeServer{}, err
		}
		server = plugins[name]
	}
	if server.Command == "" || (server.Type != "" && server.Type != "stdio") {
		return claudeServer{}, fmt.Errorf("neither %s %q nor a plugin has a stdio mcpServers.%s command",
			flagMCPConfig, config, name)
	}
	return server, nil
}
