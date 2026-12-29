package config

import (
	"fmt"
	"slices"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/lazyregexp"
)

// The GOOS values an install line is keyed by.
const (
	goosDarwin = "darwin"
	goosLinux  = "linux"
)

// keyDoctorAgentTools is the machine-config key listing the command-line tools
// agent chats run, which `pfm doctor` checks on the PATH a launched chat gets.
const keyDoctorAgentTools = "doctor.agentTools"

// AgentTool is one doctor.agentTools entry: a tool agent chats run, never one
// pfm runs itself (those are the deps registry's).
type AgentTool struct {
	// Command is the bare name a chat runs, looked up on the chat's PATH.
	Command string `json:"command"`
	// Breaks is what agents lose without it, printed on its warning.
	Breaks string `json:"breaks"`
	// MinVersion is the lowest dotted version that serves; "" checks none.
	MinVersion string `json:"minVersion,omitempty"`
	// VersionArgs makes the command print its version; unset, --version.
	VersionArgs []string `json:"versionArgs,omitempty"`
	// Probe is arguments the command must run with and exit 0, e.g. python3
	// importing yaml under -I; unset, none.
	Probe []string `json:"probe,omitempty"`
	// Install is the install line per GOOS (darwin, linux) a warning prints.
	Install map[string]string `json:"install,omitempty"`
}

// String is the tool's command, so a list of tools prints as its commands.
func (tool AgentTool) String() string { return tool.Command }

// EffectiveAgentTools is the list doctor checks: the file's, [] included, else
// DefaultAgentTools.
func (doctor Doctor) EffectiveAgentTools() []AgentTool {
	if doctor.AgentTools == nil {
		return DefaultAgentTools()
	}
	return doctor.AgentTools
}

// VersionArguments is the arguments the version check runs the command with.
func (tool AgentTool) VersionArguments() []string {
	if len(tool.VersionArgs) == 0 {
		return []string{"--version"}
	}
	return tool.VersionArgs
}

// DefaultAgentTools is the list in force when doctor.agentTools is unset: the
// tools agent chats were seen failing on (macOS lacks timeout; rg is only a
// Claude Code shell function, so xargs and bash -c miss it; Apple's Python 3.9
// ignores the user site under -I, where agents' YAML-reading helpers run).
func DefaultAgentTools() []AgentTool {
	return []AgentTool{
		{
			Command: "timeout",
			Breaks:  "agents' time-bounded commands (timeout N command)",
			Install: map[string]string{
				goosDarwin: "brew install coreutils, then put $(brew --prefix)/opt/coreutils/libexec/gnubin on PATH" +
					" (coreutils alone names it gtimeout)",
				goosLinux: "sudo apt install coreutils",
			},
		},
		{
			Command: "rg",
			Breaks:  "searches agents run through xargs, bash -c or a script (Claude Code's rg is a shell function)",
			Install: map[string]string{goosDarwin: "brew install ripgrep", goosLinux: "sudo apt install ripgrep"},
		},
		{
			Command: "jq",
			Breaks:  "agents' JSON reads in shell",
			Install: map[string]string{goosDarwin: "brew install jq", goosLinux: "sudo apt install jq"},
		},
		{
			Command: "shellcheck",
			Breaks:  "agents' shell script linting",
			Install: map[string]string{goosDarwin: "brew install shellcheck", goosLinux: "sudo apt install shellcheck"},
		},
		{
			Command:    "python3",
			Breaks:     "agents' isolated Python helpers (python3 -I) that read YAML",
			MinVersion: "3.10",
			Probe:      []string{"-I", "-c", "import yaml"},
			Install: map[string]string{
				goosDarwin: "brew install python, then python3 -m pip install --break-system-packages --ignore-installed pyyaml (Homebrew has no pyyaml formula; Apple's python3 is 3.9, and a copy in the user site is invisible under -I)",
				goosLinux:  "sudo apt install python3 python3-yaml (a mise, pyenv or other non-system python3: python3 -m pip install --ignore-installed pyyaml, since a copy in the user site is invisible under -I)",
			},
		},
	}
}

// agentToolVersionPattern is a minVersion doctor can compare: dotted numbers.
var agentToolVersionPattern = lazyregexp.MustCompile(`^\d+(\.\d+)*$`)

// applyAgentTools validates doctor.agentTools at load and, when the file sets
// it, makes it the whole list: a file list replaces the default rather than
// merging, so an operator can drop a default tool, and [] checks none. An
// entry doctor could not check is a config error naming its index.
func applyAgentTools(result *Config, raw *[]AgentTool) error {
	if raw == nil {
		return nil
	}
	seen := map[string]bool{}
	for index, tool := range *raw {
		field := ""
		switch {
		case tool.Command == "" || strings.TrimSpace(tool.Command) != tool.Command ||
			strings.ContainsAny(tool.Command, "/ \t"):
			field = "command must be a bare, unpadded command name"
		case seen[tool.Command]:
			field = "duplicate command"
		case strings.TrimSpace(tool.Breaks) == "":
			field = "breaks must say what agents lose without it"
		case tool.MinVersion != "" && !agentToolVersionPattern.MatchString(tool.MinVersion):
			field = "minVersion must be dotted numbers"
		case slices.Contains(tool.VersionArgs, "") || slices.Contains(tool.Probe, ""):
			field = "versionArgs and probe must hold no empty argument"
		}
		if field != "" {
			return fmt.Errorf("config %s: %s[%d] %s", result.Path, keyDoctorAgentTools, index, field)
		}
		seen[tool.Command] = true
	}
	result.Doctor.AgentTools = append([]AgentTool{}, (*raw)...)
	result.Sources[keyDoctorAgentTools] = SourceFile
	return nil
}
