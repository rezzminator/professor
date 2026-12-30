package transcript

import (
	"strings"
	"unicode/utf8"
)

// Condensed line caps, the established recipe for feeding a transcript to
// another model cheaply: a tool call is identified, not reproduced; a message
// is recognizable, not complete.
const (
	ToolInputCap = 160
	TextCap      = 220
)

// Condensed renders one entry as a single line: T for a tool call, A for the
// assistant, E for the error a turn ended on, U for the human, S for a
// compaction summary.
func Condensed(entry Entry) string {
	switch entry.Role {
	case RoleTool:
		return "T " + entry.Tool + "|" + flatten(Truncate(entry.Input, ToolInputCap))
	case RoleAssistant:
		if entry.Error != "" {
			return "E " + entry.Error + ": " + flatten(Truncate(entry.Text, TextCap))
		}
		return "A " + flatten(Truncate(entry.Text, TextCap))
	case RoleUser:
		return "U " + flatten(Truncate(entry.Text, TextCap))
	case RoleSummary:
		return "S " + flatten(Truncate(entry.Text, TextCap))
	default:
		return ""
	}
}

func flatten(value string) string {
	return strings.Join(strings.Fields(value), " ")
}

// Truncate cuts to a byte budget without splitting a rune.
func Truncate(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	value = value[:limit]
	for !utf8.ValidString(value) && value != "" {
		value = value[:len(value)-1]
	}
	return value
}
