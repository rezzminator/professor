package mockengine

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// crosschatOrder opens an order crosschat sends its own module inside Claude Code
// (plugins/crosschat/plugins/crosschat/hooks/claude-module.mjs, which this file plays).
const crosschatOrder = "crosschat-op "

// orderStop is the kind of an order that ends the chat, commandExit what ends it typed.
const (
	orderStop   = "stop"
	commandExit = "/exit"
)

// loadModule marks crosschat's module as running in this process, by its messaging socket.
func (session *claudeSession) loadModule(socket string) error {
	for _, root := range session.plugins {
		if _, err := os.Stat(filepath.Join(root, "hooks", "claude-module.mjs")); errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			return fmt.Errorf("find crosschat's module: %w", err)
		}
		state := cmp.Or(session.proc.env("CROSSCHAT_STATE"),
			filepath.Join(session.proc.env("HOME"), ".local", "state", "crosschat"))
		marker := filepath.Join(state, "claude-module", "socket-"+filepath.Base(socket))
		if err := os.MkdirAll(filepath.Dir(marker), 0o700); err != nil {
			return fmt.Errorf("mark crosschat's module loaded: %w", err)
		}
		if err := os.WriteFile(marker, []byte(socket), 0o600); err != nil {
			return fmt.Errorf("mark crosschat's module loaded: %w", err)
		}
	}
	return nil
}

// perform turns an order into the slash command the module runs, and answers in the file it names. One the
// mock does not play is refused, which sends crosschat to its fallback.
func (live *claudeLive) perform(raw string) {
	var order struct {
		Kind string `json:"kind"`
		Arg  string `json:"arg"`
		Ack  string `json:"ack"`
	}
	if json.Unmarshal([]byte(raw), &order) != nil || order.Ack == "" {
		return
	}
	command := strings.TrimSpace(
		map[string]string{"rename": "/rename " + order.Arg, orderStop: commandExit}[order.Kind],
	)
	answer := struct {
		Error string `json:"error"`
	}{}
	if command == "" {
		answer.Error = "the mock plays no " + order.Kind
	}
	encoded, err := json.Marshal(answer)
	if err != nil {
		return
	}
	staged := order.Ack + ".tmp"
	if os.WriteFile(staged, encoded, 0o600) != nil || os.Rename(staged, order.Ack) != nil {
		return // crosschat's wait for the answer runs out and names it
	}
	if command != "" {
		live.frames <- command
	}
}
