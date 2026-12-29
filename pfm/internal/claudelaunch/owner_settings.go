package claudelaunch

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"os"
	"slices"
	"strings"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
)

// settingsEnvKey is the --settings key holding the launch's environment variables.
const settingsEnvKey = "env"

// settingsArgv folds the project's claude.settings, then every --settings the caller typed (a file or
// inline JSON), into pfm's own settings and returns the caller's other words with the one --settings
// value Claude reads. Claude takes a single --settings, the last one winning: appended behind
// `claude --settings ~/mine.json`, pfm's own would silently discard the caller's file. So the project's
// keys win over pfm's and the caller's over both, except env and skillOverrides, merged variable by variable
// and skill by skill (the later value winning), and hooks, where each event runs pfm's hooks, then the project's, then the caller's.
// A caller's settings that cannot be read, are not a JSON object or hold a hooks or env that is not one
// refuse the launch, naming them.
func settingsArgv(args []string, project, settings map[string]any) (rest []string, payload string, err error) {
	project, err = pfmconfig.LayerClaudeSettings(project)
	if err != nil {
		return nil, "", err
	}
	pfmconfig.MergeClaudeSettings(settings, project)
	rest, values := splitSettingsArgs(args)
	for _, value := range values {
		owner, readErr := ownerSettings(value)
		if readErr != nil {
			return nil, "", readErr
		}
		pfmconfig.MergeClaudeSettings(settings, owner)
	}
	pfmconfig.DropNullClaudeSettings(settings)
	encoded, err := json.Marshal(settings)
	if err != nil {
		return nil, "", fmt.Errorf("render --settings: %w", err)
	}
	return rest, string(encoded), nil
}

// LayerSettingsArgs is args with overlay laid under the --settings they type, as the one --settings
// value Claude reads; args itself when overlay is nil. For a launch pfm adds no settings of its own to.
func LayerSettingsArgs(args []string, overlay map[string]any) ([]string, error) {
	if overlay == nil {
		return args, nil
	}
	rest, payload, err := settingsArgv(args, overlay, map[string]any{})
	if err != nil {
		return nil, err
	}
	end := slices.Index(rest, "--")
	if end < 0 {
		end = len(rest)
	}
	return slices.Insert(rest, end, flagSettings, payload), nil
}

// launchOwner is the account whose overlay and variables a launch is: a launcher states a config dir alone.
func launchOwner(request Request, machine pfmconfig.Config) int {
	if request.Account != 0 {
		return request.Account
	}
	return machine.AccountOwningConfigDir(request.ConfigDir)
}

// layerLaunchSettings is the claude.settings layer of a launch. request.Settings is the persona's
// machine-then-project layer, the account's overlay laid last; a launch no persona read carries the machine's
// claude.settings under the account's (EffectiveClaude).
func layerLaunchSettings(
	request Request, prefs pfmconfig.ClaudePrefs, machine pfmconfig.Config,
) (map[string]any, error) {
	if request.Settings == nil {
		return prefs.Settings, nil
	}
	owner := launchOwner(request, machine)
	overlay := machine.AccountClaudeSettings(owner)
	if overlay == nil {
		return request.Settings, nil
	}
	layered, err := pfmconfig.LayerClaudeSettings(request.Settings, overlay)
	if err != nil {
		return nil, fmt.Errorf("account %d claude.settings: %w", owner, err)
	}
	return layered, nil
}

// HeadlessSettingsArgs is args with a headless run's --settings: the one typed in callerArgs with the account's
// claude.settings overlay under it, else the shipped defaults, the overlay and the run's preferences; files
// are where the run's user keeps skill choices of their own.
func HeadlessSettingsArgs(
	args, callerArgs []string, overlay, settings map[string]any, files SkillFiles,
) ([]string, error) {
	for _, word := range callerArgs {
		if word == flagSettings || strings.HasPrefix(word, flagSettings+"=") {
			return LayerSettingsArgs(args, overlay)
		}
	}
	payload, err := RenderHeadlessOver(overlay, settings, files)
	if err != nil {
		return nil, err
	}
	return append(args, flagSettings, payload), nil
}

// splitSettingsArgs separates the caller's words from the values of the
// --settings flags among them (`--settings v` and `--settings=v`), in order;
// everything from a "--" on is the caller's.
func splitSettingsArgs(args []string) (rest, values []string) {
	rest = make([]string, 0, len(args))
	for index := 0; index < len(args); index++ {
		word := args[index]
		if word == "--" {
			return append(rest, args[index:]...), values
		}
		value, inline := strings.CutPrefix(word, flagSettings+"=")
		if !inline {
			if word != flagSettings || index+1 >= len(args) {
				rest = append(rest, word)
				continue
			}
			index++
			value = args[index]
		}
		values = append(values, value)
	}
	return rest, values
}

// withCallerTUI is layered with the "tui" a caller's own --settings sets laid
// over it, the last one winning as in settingsArgv, so the fullscreen verdict
// judges the tui the launch carries. A --settings value that cannot be read
// is passed over here: settingsArgv refuses the launch over it next.
func withCallerTUI(args []string, layered map[string]any) map[string]any {
	_, values := splitSettingsArgs(args)
	var tui any
	found := false
	for _, value := range values {
		if owner, err := ownerSettings(value); err == nil {
			if set, present := owner[settingsTUI]; present {
				tui, found = set, true
			}
		}
	}
	if !found {
		return layered
	}
	view := maps.Clone(layered)
	if view == nil {
		view = map[string]any{}
	}
	view[settingsTUI] = tui
	return view
}

// ownerSettings is the JSON object a caller's --settings value names: inline JSON, or a file holding it.
func ownerSettings(value string) (map[string]any, error) {
	body, source := []byte(value), "inline JSON"
	if !strings.HasPrefix(strings.TrimSpace(value), "{") {
		read, err := os.ReadFile(value)
		if err != nil {
			return nil, fmt.Errorf("%s %s: read the settings file: %w", flagSettings, value, err)
		}
		body, source = read, value
	}
	return DecodeOwnerSettings(body, flagSettings+" "+source)
}

// DecodeOwnerSettings is body as settings to lay over pfm's own (pfmconfig.DecodeClaudeSettings).
func DecodeOwnerSettings(body []byte, source string) (map[string]any, error) {
	return pfmconfig.DecodeClaudeSettings(body, source)
}

// CleanupPeriodDays is the effective cleanupPeriodDays under claude: a positive whole number of days,
// else an error naming the value.
func CleanupPeriodDays(claude map[string]any) (int, error) {
	value := EffectiveSettings(claude)[knobCleanupPeriodDays]
	if days, ok := integer(value); ok && days >= 1 && days <= math.MaxInt32 {
		return int(days), nil
	}
	return 0, fmt.Errorf(
		"claude.settings.%s must be a positive whole number of days, got %v",
		knobCleanupPeriodDays,
		value,
	)
}
