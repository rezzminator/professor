package installer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/paths"
)

// The chat MCP server pfm ran until crosschat's took its place. Install and
// uninstall take away what an older pfm wired for it: its table in each Codex
// home, its OpenCode entry, its service and that service's staged file. Claude
// got it in a launch's own --mcp-config file, which claudelaunch rewrites.
const (
	retiredChatServer = "chat-professor"
	retiredChatUnit   = "pfm-mcp.service"
	retiredChatAgent  = "com.professor.pfm.mcp"
)

// retiredChatArgv is the command that served it to one chat.
func retiredChatArgv(home string) []string {
	return []string{
		filepath.Join(home, ".local", "bin", "pfm"), mcpCommand, "serve", "--stdio", "--family", "chat",
	}
}

// retiredCodexChatBody is the body an older pfm wrote under Codex's
// [mcp_servers.chat-professor] table.
func retiredCodexChatBody(home string) ([]string, error) {
	argv := retiredChatArgv(home)
	return codexTableBody(map[string]any{configCommandKey: argv[0]}, map[string]any{configArgsKey: argv[1:]})
}

// retireOpenCodeChatServer removes the OpenCode entry an older pfm wrote, the
// one its ledger records or its exact shape, and the ledger with it. A user's
// own entry of that name stays, as does every other byte of the file.
func (installer *engine) retireOpenCodeChatServer() error {
	path := strings.TrimSpace(installer.options.OpenCodeConfigPath)
	if path == "" {
		return nil
	}
	path = physicalSettingsPath(path)
	ownership, err := installer.loadMCPOwnership()
	if err != nil {
		return err
	}
	original, existed, err := readMCPFile(path)
	if err != nil {
		return fmt.Errorf("read OpenCode MCP config %s: %w", path, err)
	}
	if existed {
		wanted, err := withoutOpenCodeChatServer(original, []any{
			ownership.OpenCodeRegistrations[path][retiredChatServer],
			ownership.OpenCodePending[path][retiredChatServer],
			map[string]any{
				"type":           openCodeLocalServer,
				configCommandKey: retiredChatArgv(installer.options.Home),
				"enabled":        true,
			},
		})
		if err != nil {
			return fmt.Errorf("plan OpenCode MCP config %s: %w", path, err)
		}
		if !bytes.Equal(original, wanted) {
			if err := installer.changeMCPFile(changeDescription(path, true), path, original, wanted, true); err != nil {
				return err
			}
		}
	}
	ledger := installer.mcpOwnershipPath()
	if _, err := os.Lstat(ledger); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return fmt.Errorf("inspect MCP ownership %s: %w", ledger, err)
	}
	return installer.change("remove "+ledger, func() error { return os.Remove(ledger) })
}

// withoutOpenCodeChatServer is raw without its chat-professor entry when that
// entry is one of wrote, which holds nil where nothing was recorded.
func withoutOpenCodeChatServer(raw []byte, wrote []any) ([]byte, error) {
	document, err := decodeJSONCObject(raw)
	if err != nil {
		return nil, err
	}
	servers, _ := document[mcpCommand].(map[string]any)
	current, present := servers[retiredChatServer]
	if !present || current == nil {
		return raw, nil
	}
	for _, registration := range wrote {
		if !sameJSONValue(current, registration) {
			continue
		}
		top, err := parseJSONCObject(raw, 0)
		if err != nil {
			return nil, err
		}
		return removeJSONCProperty(raw, top.byName[mcpCommand].valueStart, retiredChatServer)
	}
	return raw, nil
}

// retireChatAgent unloads and removes the launch agent of the retired server.
func (installer *engine) retireChatAgent(ctx context.Context) error {
	path := filepath.Join(paths.LaunchAgentsDir(installer.options.Home), retiredChatAgent+".plist")
	return installer.retirePresentLaunchAgent(ctx, path, retiredChatAgent, "remove "+path)
}

// retireChatAssets removes the retired server's staged service files, once the
// service manager let go of them: systemd refuses to disable a unit whose file
// is gone and leaves it running.
func (installer *engine) retireChatAssets() error {
	for _, relative := range []string{"systemd/" + retiredChatUnit, "launchd/" + retiredChatAgent + ".plist"} {
		if err := installer.retire(
			filepath.Join(installer.managedRoot, filepath.FromSlash(relative)), "pfm no longer serves chat tools",
		); err != nil {
			return err
		}
	}
	return nil
}
