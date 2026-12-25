package claudelaunch

import (
	"encoding/json"
	"reflect"
	"slices"
)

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

// settingsPermissions is the permissions block of args' --settings payload, nil
// for one that cannot be read.
func settingsPermissions(args []string) map[string]any {
	parsed, err := Parse(append([]string{""}, args...))
	if err != nil {
		return nil
	}
	permissions, _ := parsed.Settings["permissions"].(map[string]any)
	return permissions
}

// settingsPermissionMode is the mode args' --settings payload starts a chat in.
func settingsPermissionMode(args []string) string {
	mode, _ := settingsPermissions(args)["defaultMode"].(string)
	return mode
}

// CapPermissions is rendered, a relaunch's argv from the current config,
// holding the chat to the permissions it had: of saved, its last argv, and
// rendered the stricter posture stands, and a mode the person typed that no
// config renders (plan) stays. The --settings permission lists are held the
// same way. Both are argvs without their binary.
func CapPermissions(saved, rendered []string) []string {
	return capLists(saved, capPosture(saved, rendered))
}

// capLists holds rendered's --settings permission lists to saved's: a rule or
// directory allowed now and not then is dropped, one denied or asked about then
// stays so.
func capLists(saved, rendered []string) []string {
	flags := typedFlags(rendered)
	at := slices.IndexFunc(flags, func(flag typedFlag) bool { return flag.name == flagSettings })
	parsed, err := Parse(append([]string{""}, rendered...))
	if at < 0 || err != nil || parsed.Settings == nil { // no payload to hold
		return rendered
	}
	had := settingsPermissions(saved)
	now, _ := parsed.Settings["permissions"].(map[string]any)
	if now == nil {
		now = map[string]any{}
	}
	changed := false
	in := func(list []any, entry any) bool {
		return slices.ContainsFunc(list, func(other any) bool { return reflect.DeepEqual(entry, other) })
	}
	for _, name := range []string{"allow", "additionalDirectories"} {
		list, _ := now[name].([]any)
		then, _ := had[name].([]any)
		kept := slices.DeleteFunc(slices.Clone(list), func(entry any) bool { return !in(then, entry) })
		if len(kept) != len(list) {
			now[name], changed = kept, true
		}
	}
	for _, name := range []string{"deny", "ask"} {
		list, _ := now[name].([]any)
		then, _ := had[name].([]any)
		for _, entry := range then {
			if !in(list, entry) {
				list, changed = append(list, entry), true
				now[name] = list
			}
		}
	}
	if !changed {
		return rendered
	}
	parsed.Settings["permissions"] = now
	payload, err := json.Marshal(parsed.Settings)
	if err != nil { // decoded from JSON just above, so it encodes
		return rendered
	}
	return slices.Replace(slices.Clone(rendered), flags[at].start, flags[at].end, flagSettings, string(payload))
}

// capPosture is CapPermissions for the mode and the bypass switch.
func capPosture(saved, rendered []string) []string {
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
