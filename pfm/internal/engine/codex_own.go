package engine

import (
	"path/filepath"
	"slices"
	"strings"
)

// CodexScreenVerb is crosschat's entry that runs one Codex screen on an app server of its own.
const CodexScreenVerb = "codex-screen"

// CodexOwnSocket is the private socket of the screen and app server pair crosschat runs for one Codex
// chat, read from the command line of either: the server's --listen, the screen's --remote. server
// tells which of the two argv is; "" for any other command line.
func CodexOwnSocket(argv []string) (socket string, server bool) {
	server = slices.Contains(argv, "app-server")
	flag := "--remote"
	if server {
		flag = "--listen"
	}
	for index := 0; index+1 < len(argv); index++ {
		if argv[index] != flag {
			continue
		}
		path, unix := strings.CutPrefix(argv[index+1], "unix://")
		base := filepath.Base(path)
		if unix && strings.HasPrefix(base, "crosschat-") && strings.HasSuffix(base, ".sock") {
			return path, server
		}
	}
	return "", false
}
