package chatrouter

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// ReloadUsage is the usage line of `pfm chat reload`, which a refused /pfm:reload shows too.
const ReloadUsage = "usage: pfm chat reload [--account N] [--model M] [--effort E] [--cache 1h|5m (or --1h, --5m, --cache on|off)] [--new [--hide]] [--force] [--then \"prompt\"] [--sock socket]\n" +
	"       with no --sock, the calling chat's own pane is detected automatically;\n" +
	"       --hide (with --new) hides the conversation left behind from the picker;\n" +
	"       --force reboots over running sub-agents and background shells, stopping them"

const reloadHelpAccounts = "see `pfm config show` for the configured accounts"

// The reload flags, as a person types them.
const (
	argumentAccount = "--account"
	argumentModel   = "--model"
	argumentEffort  = "--effort"
	argumentCache   = "--cache"
	argumentNew     = "--new"
	argumentHide    = "--hide"
	argumentForce   = "--force"
	argumentThen    = "--then"
	argumentSocket  = "--sock"
	argumentPane    = "--pane"
)

// ReloadTyped opens the arguments of a reload the person typed in the chat itself.
const ReloadTyped = "--typed"

// ParseReload reads reload's words as a person types them; an account is --account N or a bare number. The
// one reader of `pfm chat reload` and the typed /pfm:reload.
func ParseReload(args []string) (ReloadRequest, error) {
	return parseCanonicalReload(normalizeReloadArguments(args))
}

// parseCanonicalReload reads words already in the canonical flag spelling.
func parseCanonicalReload(args []string) (request ReloadRequest, err error) {
	switches := map[string]*bool{
		argumentNew: &request.New, argumentHide: &request.Hide, argumentForce: &request.Force,
		ReloadTyped: &request.Typed,
	}
	values := map[string]*string{
		argumentSocket: &request.Socket, argumentPane: &request.Pane,
		argumentModel: &request.Model, argumentEffort: &request.Effort,
	}
	for index := 0; index < len(args); index++ {
		word := args[index]
		if on, ok := switches[word]; ok {
			if *on {
				return request, fmt.Errorf("%s specified twice", strings.TrimPrefix(word, "--"))
			}
			*on = true
			continue
		}
		value, given := "", index+1 < len(args)
		if given {
			value = args[index+1]
		}
		into, takesValue := values[word]
		switch {
		case word == argumentAccount && !given:
			return request, errors.New("--account needs an account number, as in --account 2")
		case word == argumentAccount && positiveAccount(value) == 0:
			return request, fmt.Errorf("--account takes an account NUMBER, not %q — %s", value, reloadHelpAccounts)
		case word == argumentCache && value != "1h" && value != "5m":
			return request, errors.New("--cache must be 1h|5m")
		case (takesValue || word == argumentThen) && !given:
			return request, fmt.Errorf("%s needs a value", word)
		case takesValue:
			*into = value
		case word == argumentThen:
			request.Then = append(request.Then, value)
		case word == argumentCache:
			request.Cache = value
		default:
			account := positiveAccount(word)
			if word == argumentAccount {
				account = positiveAccount(value)
			} else if account == 0 {
				return request, errors.New(reloadArgumentHint(word))
			}
			if request.Account != 0 {
				return request, errors.New("account specified twice")
			}
			request.Account = account
			if word != argumentAccount {
				continue
			}
		}
		index++
	}
	if request.Hide && !request.New {
		return request, errors.New("--hide needs --new — a reload that resumes the same conversation cannot hide it")
	}
	return request, nil
}

// positiveAccount is a roster number as typed, 0 for any other word.
func positiveAccount(value string) int {
	account, err := strconv.Atoi(value)
	if err != nil || account < 0 {
		return 0
	}
	return account
}

// reloadArgumentHint turns a rejected word into an error the CALLER can act on
// without re-reading the usage line and guessing again.
//
// The usage string alone was not enough: a caller told "reload the cache off"
// sent `reload cache off`, got the bare usage back, and had to work out on its
// own that "cache" meant --cache. An error that only restates the grammar makes
// the reader do the mapping the command already knows how to do.
func reloadArgumentHint(argument string) string {
	suggestion := ""
	switch strings.ToLower(strings.TrimPrefix(argument, "--")) {
	case "cache", "ttl", "prompt-cache":
		suggestion = "did you mean --cache 1h|5m?"
	case "account", "acct", "seat", "profile":
		suggestion = "did you mean --account N?"
	case "fresh", flagNew, "restart", "reset":
		suggestion = "did you mean --new?"
	case flagHide, "kill", "close", "forget":
		suggestion = "did you mean --hide? (beside --new: hides the conversation left behind)"
	case "then", "prompt", "continue":
		suggestion = "did you mean --then \"prompt\"?"
	case "sock", "socket", "chat", "target":
		suggestion = "did you mean --sock socket? (omit it and the calling chat is detected automatically)"
	case "model":
		suggestion = "did you mean --model NAME?"
	case flagEffort, "level", "reasoning", "thinking":
		suggestion = "did you mean --effort LEVEL?"
	}
	if suggestion == "" {
		suggestion = "an account is passed as --account N, and every other setting has its own flag"
	}
	return fmt.Sprintf("%q is not a reload argument — %s\n%s", argument, suggestion, ReloadUsage)
}

// normalizeReloadArguments maps every spelling a person reaches for onto the
// canonical flags before validation: a setting with or without its dashes and
// with `=` or a space before its value (`--model=opus`, `effort high`,
// `effort=high`), and every cache spelling onto --cache 1h|5m: `--1h` and
// `--5m`, bare too, each with an optional trailing `on`, and `--cache on|off`, since the
// launch knob is the cache1h boolean. A flag's value is copied untouched, so
// `--then --1h` keeps its prompt.
func normalizeReloadArguments(args []string) []string {
	args = splitArgumentSpellings(args)
	normalized := make([]string, 0, len(args))
	for index := 0; index < len(args); index++ {
		switch word := args[index]; word {
		case argumentThen, argumentSocket, argumentPane, argumentModel, argumentEffort, argumentAccount:
			normalized = append(normalized, word)
			if index+1 < len(args) {
				index++
				normalized = append(normalized, args[index])
			}
		case "--1h", "--5m", "1h", "5m":
			normalized = append(normalized, argumentCache, strings.TrimPrefix(word, "--"))
			if index+1 < len(args) && strings.EqualFold(args[index+1], "on") {
				index++
			}
		case argumentCache:
			normalized = append(normalized, word)
			if index+1 < len(args) {
				index++
				value := strings.ToLower(args[index])
				switch value {
				case "on":
					value = "1h"
				case "off":
					value = "5m"
				}
				normalized = append(normalized, value)
			}
		default:
			normalized = append(normalized, word)
		}
	}
	return normalized
}

// argumentFlags holds every /pfm:reload flag by its bare name, true for the ones
// followed by a value.
var argumentFlags = map[string]bool{
	"account": true, "model": true, flagEffort: true, "cache": true, "then": true, "sock": true, "pane": true,
	flagNew: false, flagHide: false, "force": false,
}

// ReloadHelp recognizes discovery before selecting a pane. Reload has its own
// grammar: even bare "then" consumes a prompt, which may itself be "--help".
func ReloadHelp(args []string) bool {
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--":
			return false
		case "--help", "-help", "-h", "--h":
			return true
		}
		name, _, inline := strings.Cut(strings.TrimPrefix(args[i], "--"), "=")
		if !inline && argumentFlags[strings.ToLower(name)] {
			i++
		}
	}
	return false
}

// splitArgumentSpellings rewrites `--name=value`, `name=value` and a bare
// `name` of a known flag into `--name` [value]; a value following a flag is
// never rewritten, so `--then effort=high` keeps its prompt.
func splitArgumentSpellings(args []string) []string {
	split := make([]string, 0, len(args))
	for index := 0; index < len(args); index++ {
		word := args[index]
		name, value, hasValue := strings.Cut(strings.TrimPrefix(word, "--"), "=")
		name = strings.ToLower(name)
		takesValue, known := argumentFlags[name]
		if !known || (hasValue && !takesValue) {
			split = append(split, word)
			continue
		}
		split = append(split, "--"+name)
		if hasValue {
			split = append(split, value)
		} else if takesValue && index+1 < len(args) {
			index++
			split = append(split, args[index])
		}
	}
	return split
}
