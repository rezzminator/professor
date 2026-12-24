package claudelaunch

import "slices"

// Claude Code's permission modes that ask less than its default one does;
// every other mode asks as much or more.
const (
	permissionModeBypass = "bypassPermissions"
	permissionModeAsk    = "default"
)

// permissionPosture is what an argv lets a chat do unasked.
type permissionPosture struct {
	mode  string // "" is none stated
	typed bool   // a flag states mode, not the --settings payload
	allow bool   // bypass is one shift+tab away
}

func (posture permissionPosture) rank() int {
	switch posture.mode {
	case permissionModeBypass:
		return 3
	case permissionModeAuto:
		return 2
	case "acceptEdits":
		return 1
	}
	return 0
}

func readPermissions(args []string) permissionPosture {
	var posture permissionPosture
	bypass := false
	for _, flag := range typedFlags(args) {
		switch flag.name {
		case flagAllowBypass:
			posture.allow = true
		case flagBypass:
			posture.allow, bypass = true, true
		case flagPermissionMode:
			posture.mode = flag.value
		}
	}
	if posture.mode == "" && bypass {
		posture.mode = permissionModeBypass
	}
	posture.typed = posture.mode != ""
	if !posture.typed {
		posture.mode = settingsPermissionMode(args)
	}
	posture.allow = posture.allow || posture.mode == permissionModeBypass
	return posture
}

// settingsPermissionMode is the mode args' --settings payload starts a chat in.
func settingsPermissionMode(args []string) string {
	parsed, err := Parse(append([]string{""}, args...))
	if err != nil { // a payload that cannot be read states no mode
		return ""
	}
	permissions, _ := parsed.Settings["permissions"].(map[string]any)
	mode, _ := permissions["defaultMode"].(string)
	return mode
}

// CapPermissions is rendered, a relaunch's argv from the current config,
// holding the chat to the permissions it had: of saved, its last argv, and
// rendered the stricter posture stands, and a mode the person typed that no
// config renders (plan) stays. Both are argvs without their binary.
func CapPermissions(saved, rendered []string) []string {
	had, config := readPermissions(saved), readPermissions(rendered)
	kept := permissionPosture{mode: config.mode, allow: had.allow && config.allow}
	own := had.typed && had.mode != permissionModeAuto && had.mode != permissionModeBypass
	if own || had.rank() < config.rank() {
		kept.mode = had.mode
	}
	if kept.mode == config.mode && kept.allow == config.allow {
		return rendered
	}
	capped := slices.Clone(rendered)
	for _, flag := range slices.Backward(typedFlags(rendered)) {
		switch flag.name {
		case flagAllowBypass, flagBypass, flagPermissionMode:
			capped = slices.Delete(capped, flag.start, flag.end)
		}
	}
	if kept.allow {
		capped = append(capped, flagAllowBypass)
	}
	switch {
	case kept.mode == permissionModeBypass:
		return append(capped, flagBypass)
	case kept.mode != "":
		return append(capped, flagPermissionMode, kept.mode)
	case settingsPermissionMode(capped) != "": // a flag outranks the payload's mode
		return append(capped, flagPermissionMode, permissionModeAsk)
	}
	return capped
}
