package doctor

import (
	"fmt"
	"io"
	"path/filepath"

	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/installer"
)

// PrintMCPClientCutover checks each Codex account's config.toml for crosschat's
// server, without which no message reaches a Codex chat. Claude and OpenCode get
// the chat tools from crosschat's own plugin.
func PrintMCPClientCutover(stdout io.Writer, runtime config.Runtime) int {
	warnings := 0
	for _, account := range runtime.Config.CodexAccounts {
		warnings += printCodexRow(stdout, runtime.Paths.Home, filepath.Join(account.Home, "config.toml"))
	}
	if warnings == 0 {
		fmt.Fprintln(stdout, "doctor: mcp client-cutover=complete")
	}
	return warnings
}

// printCodexRow prints one Codex account home's row. pfm install replaces only
// the table it wrote, so a foreign one is named as user-owned.
func printCodexRow(stdout io.Writer, home, path string) int {
	state, err := installer.InspectCodexCrosschat(path, home)
	base := fmt.Sprintf("doctor: mcp client=codex config=%s crosschat=%s", path, state)
	switch state {
	case installer.MCPClientPFM, installer.MCPClientPlugin:
		fmt.Fprintln(stdout, base)
		return 0
	case installer.MCPClientUnreadable:
		return printRow(stdout, "%s error=%v\n", base, err)
	case installer.MCPClientForeignRegistration:
		return printRow(stdout, "%s remediation=crosschat in %s is a user-owned entry pfm install will not replace — "+
			"remove or rename it, then run pfm install --yes\n", base, path)
	default:
		return printRow(stdout, "%s remediation=run pfm install --yes\n", base)
	}
}
