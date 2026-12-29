package naming

import (
	"strconv"
	"strings"
	"unicode"
)

// WorkbenchPrefix turns a title into the prefix of its numbered chat names.
func WorkbenchPrefix(title string) string {
	prefix := strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return r
		}
		return -1
	}, strings.ToUpper(title))
	if prefix == "" {
		return "WORKBENCH"
	}
	return prefix
}

// NextNumbered fills the first gap among exact numbered names; `prefix:n`, named before crosschat
// reserved ':' in names, takes n too.
func NextNumbered(prefix string, taken []string) string {
	names := make(map[string]bool, len(taken))
	for _, name := range taken {
		names[name] = true
	}
	for n := 1; ; n++ {
		name := prefix + "." + strconv.Itoa(n)
		if !names[name] && !names[prefix+":"+strconv.Itoa(n)] {
			return name
		}
	}
}

// NumberedPrefix is the prefix of a numbered name (`prefix.n` or `prefix:n`), false for any other name.
func NumberedPrefix(name string) (string, bool) {
	at := strings.LastIndexAny(name, ".:")
	if at <= 0 {
		return "", false
	}
	number := name[at+1:]
	n, err := strconv.Atoi(number)
	if err != nil || n < 1 || strconv.Itoa(n) != number {
		return "", false
	}
	return name[:at], true
}
