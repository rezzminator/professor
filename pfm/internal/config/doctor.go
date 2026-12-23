package config

import (
	"fmt"
	"path/filepath"
	"strings"
)

// keyDoctorIgnoreWarnings is the machine-config key listing the doctor
// warnings an operator has chosen to silence.
const keyDoctorIgnoreWarnings = "doctor.ignoreWarnings"

// keyDoctorIgnoreProjects is the machine-config key listing the project roots
// doctor's update ledger leaves out.
const keyDoctorIgnoreProjects = "doctor.ignoreProjects"

// keyDoctorIgnorePlugins is the machine-config key listing the plugins whose
// health doctor skips.
const keyDoctorIgnorePlugins = "doctor.ignorePlugins"

// Doctor is the machine config's doctor block.
type Doctor struct {
	// IgnoreWarnings is doctor.ignoreWarnings: the warning IDs `pfm doctor`
	// prints as IGNORED and leaves out of its warning tally, the way a
	// linter's ignore comment names the rule it silences. Load keeps every
	// entry; whether one names a real warning is doctor's to answer, since
	// only doctor knows its IDs, and an unknown one is a doctor warning, so a
	// typo silences nothing.
	IgnoreWarnings []string
	// IgnoreProjects is doctor.ignoreProjects: project roots, clean absolute
	// paths, that doctor's project_updates ledger prints as IGNORED and builds
	// no report for — a project a chat once ran in that this host no longer
	// keeps in sync. Load refuses a relative, unclean or repeated path.
	IgnoreProjects []string
	// IgnorePlugins is doctor.ignorePlugins: plugin names, without their
	// marketplace, that doctor prints as IGNORED and judges nowhere. Load
	// refuses an empty, padded, qualified or repeated name.
	IgnorePlugins []string
	// AcceptedMCP records exact external declarations the operator keeps in place.
	AcceptedMCP []AcceptedMCP
	// AgentTools is doctor.agentTools as the file set it, nil when unset; EffectiveAgentTools reads it.
	AgentTools []AgentTool
}

// AcceptedMCP is one deliberately retained third-party MCP declaration.
type AcceptedMCP struct {
	Path   string `json:"path"`
	Server string `json:"server"`
	Reason string `json:"reason"`
}

const keyDoctorAcceptedMCP = "doctor.acceptedMCP"

type rawDoctor struct {
	AcceptedMCP    *[]AcceptedMCP `json:"acceptedMCP,omitempty"`
	IgnoreWarnings *[]string      `json:"ignoreWarnings,omitempty"`
	IgnoreProjects *[]string      `json:"ignoreProjects,omitempty"`
	IgnorePlugins  *[]string      `json:"ignorePlugins,omitempty"`
	AgentTools     *[]AgentTool   `json:"agentTools,omitempty"`
}

// applyDoctor validates the doctor block at load: an acceptedMCP entry that
// cannot name one declaration is a config error naming its index; ignored
// warning ids are kept as written for doctor to judge.
func applyDoctor(result *Config, raw *rawDoctor) error {
	if raw == nil {
		return nil
	}
	if err := applyAgentTools(result, raw.AgentTools); err != nil {
		return err
	}
	if raw.AcceptedMCP != nil {
		seen := map[string]bool{}
		for index, item := range *raw.AcceptedMCP {
			field := ""
			switch {
			case !filepath.IsAbs(item.Path) || filepath.Clean(item.Path) != item.Path:
				field = "path must be a clean absolute path"
			case strings.TrimSpace(item.Server) == "" || strings.TrimSpace(item.Server) != item.Server:
				field = "server must be nonempty and unpadded"
			case seen[item.Path+"\x00"+item.Server]:
				field = "duplicate path and server"
			}
			if field != "" {
				return fmt.Errorf("config %s: %s[%d] %s", result.Path, keyDoctorAcceptedMCP, index, field)
			}
			seen[item.Path+"\x00"+item.Server] = true
		}
		result.Doctor.AcceptedMCP = append([]AcceptedMCP{}, (*raw.AcceptedMCP)...)
		result.Sources[keyDoctorAcceptedMCP] = SourceFile
	}
	if raw.IgnoreProjects != nil {
		seen := map[string]bool{}
		for index, root := range *raw.IgnoreProjects {
			field := ""
			switch {
			case !filepath.IsAbs(root) || filepath.Clean(root) != root:
				field = "must be a clean absolute path"
			case seen[root]:
				field = "duplicate path"
			}
			if field != "" {
				return fmt.Errorf("config %s: %s[%d] %s", result.Path, keyDoctorIgnoreProjects, index, field)
			}
			seen[root] = true
		}
		result.Doctor.IgnoreProjects = append([]string{}, (*raw.IgnoreProjects)...)
		result.Sources[keyDoctorIgnoreProjects] = SourceFile
	}
	if raw.IgnorePlugins != nil {
		seen := map[string]bool{}
		for index, name := range *raw.IgnorePlugins {
			field := ""
			switch {
			case name == "" || strings.TrimSpace(name) != name || strings.Contains(name, "@"):
				field = "must be a plugin name, unpadded and without @marketplace"
			case seen[name]:
				field = "duplicate name"
			}
			if field != "" {
				return fmt.Errorf("config %s: %s[%d] %s", result.Path, keyDoctorIgnorePlugins, index, field)
			}
			seen[name] = true
		}
		result.Doctor.IgnorePlugins = append([]string{}, (*raw.IgnorePlugins)...)
		result.Sources[keyDoctorIgnorePlugins] = SourceFile
	}
	if raw.IgnoreWarnings == nil {
		return nil
	}
	result.Doctor.IgnoreWarnings = append([]string{}, (*raw.IgnoreWarnings)...)
	result.Sources[keyDoctorIgnoreWarnings] = SourceFile
	return nil
}

func marshalDoctor(config Config) map[string]any {
	value := map[string]any{}
	if len(config.Doctor.IgnoreWarnings) != 0 || config.Source(keyDoctorIgnoreWarnings) == SourceFile {
		ids := config.Doctor.IgnoreWarnings
		if ids == nil {
			ids = []string{}
		}
		value["ignoreWarnings"] = ids
	}
	if len(config.Doctor.IgnoreProjects) != 0 || config.Source(keyDoctorIgnoreProjects) == SourceFile {
		roots := config.Doctor.IgnoreProjects
		if roots == nil {
			roots = []string{}
		}
		value["ignoreProjects"] = roots
	}
	if len(config.Doctor.IgnorePlugins) != 0 || config.Source(keyDoctorIgnorePlugins) == SourceFile {
		names := config.Doctor.IgnorePlugins
		if names == nil {
			names = []string{}
		}
		value["ignorePlugins"] = names
	}
	if len(config.Doctor.AcceptedMCP) != 0 || config.Source(keyDoctorAcceptedMCP) == SourceFile {
		items := config.Doctor.AcceptedMCP
		if items == nil {
			items = []AcceptedMCP{}
		}
		value["acceptedMCP"] = items
	}
	// Only a list the file set is written, so a file left at the default
	// follows the default as later pfm releases change it.
	if config.Source(keyDoctorAgentTools) == SourceFile {
		tools := config.Doctor.AgentTools
		if tools == nil {
			tools = []AgentTool{}
		}
		value["agentTools"] = tools
	}
	return value
}
