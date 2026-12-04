package paths

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// HerdrShellWrapper is the executable Herdr runs for a new interactive pane.
func HerdrShellWrapper(home string) string {
	return filepath.Join(home, ".local", "share", "pfm", "install", "bin", "pfm-herdr-shell")
}

// HerdrConfig resolves the same config for shell wiring and theme sync. A
// debug config is ambiguous unless the operator identifies the server's file.
func HerdrConfig(home string, env Env) (string, error) {
	if path, set := env.Lookup("HERDR_CONFIG_PATH"); set {
		if path == "" {
			return "", errors.New("HERDR_CONFIG_PATH is empty")
		}
		absolute, err := filepath.Abs(path)
		if err != nil {
			return path, fmt.Errorf("resolve Herdr config %s: %w", path, err)
		}
		return absolute, nil
	}
	directory, set := env.Lookup("XDG_CONFIG_HOME")
	if !set || directory == "" {
		directory = filepath.Join(home, ".config")
	}
	debug := filepath.Join(directory, "herdr-dev", "config.toml")
	if _, err := os.Stat(debug); err == nil {
		return debug, fmt.Errorf(
			"debug Herdr config exists at %s; set HERDR_CONFIG_PATH to identify the server's config",
			debug,
		)
	} else if !errors.Is(err, os.ErrNotExist) {
		return debug, fmt.Errorf("inspect debug Herdr config %s: %w", debug, err)
	}
	path := filepath.Join(directory, "herdr", "config.toml")
	absolute, err := filepath.Abs(path)
	if err != nil {
		return path, fmt.Errorf("resolve Herdr config %s: %w", path, err)
	}
	return absolute, nil
}

// HerdrPluginRegistry is Herdr's plugin registry: plugins.json, a JSON array
// of entries carrying plugin_id, in {XDG_CONFIG_HOME}/herdr when env sets
// XDG_CONFIG_HOME, else {home}/.config/herdr. HERDR_CONFIG_PATH moves only
// config.toml (Herdr 0.9.5's `herdr plugin link` writes plugins.json here
// under each).
func HerdrPluginRegistry(home string, env Env) string {
	directory := env.Get("XDG_CONFIG_HOME")
	if directory == "" {
		directory = filepath.Join(home, ".config")
	}
	return filepath.Join(directory, "herdr", "plugins.json")
}

// HerdrServerSocket is the socket the `herdr` command itself serves and
// attaches to from env: HERDR_SOCKET_PATH, else the named session
// HERDR_SESSION's socket, else the default session's, all under
// XDG_CONFIG_HOME (~/.config when unset or empty).
func HerdrServerSocket(env Env) (string, error) {
	if socket := env.Get("HERDR_SOCKET_PATH"); socket != "" {
		absolute, err := filepath.Abs(socket)
		if err != nil {
			return socket, fmt.Errorf("resolve HERDR_SOCKET_PATH %s: %w", socket, err)
		}
		return absolute, nil
	}
	directory := env.Get("XDG_CONFIG_HOME")
	if directory == "" {
		home, err := env.Home()
		if err != nil {
			return "", fmt.Errorf("resolve the Herdr socket: home directory: %w", err)
		}
		directory = filepath.Join(home, ".config")
	}
	directory = filepath.Join(directory, "herdr")
	if session := env.Get("HERDR_SESSION"); session != "" {
		directory = filepath.Join(directory, "sessions", session)
	}
	return filepath.Join(directory, "herdr.sock"), nil
}

// HerdrClaudeRemoteManifest is the Claude agent-detection manifest Herdr
// fetches: {XDG_STATE_HOME, else home/.local/state}/herdr/agent-detection/remote/claude.toml.
func HerdrClaudeRemoteManifest(home string, env Env) (string, error) {
	if home == "" {
		return "", errors.New("resolve Herdr's Claude manifest: home directory is empty")
	}
	state := env.Get("XDG_STATE_HOME")
	if state == "" {
		state = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(state, "herdr", "agent-detection", "remote", "claude.toml"), nil
}

// HerdrClaudeOverride is Herdr's local override of its Claude manifest:
// agent-detection/claude.toml beside the Herdr config file, which replaces the
// remote manifest whole.
func HerdrClaudeOverride(home string, env Env) (string, error) {
	config, err := HerdrConfig(home, env)
	if err != nil {
		return "", fmt.Errorf("resolve Herdr's Claude override: %w", err)
	}
	return filepath.Join(filepath.Dir(config), "agent-detection", "claude.toml"), nil
}
