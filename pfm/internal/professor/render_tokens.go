package professor

import (
	"sort"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/lazyregexp"
)

// installTimeTokenPattern matches an ALL-CAPS brace metavariable, with the
// `$` that makes it a shell parameter expansion (${NAME}) when one leads it.
var installTimeTokenPattern = lazyregexp.MustCompile(`\$?\{[A-Z][A-Z0-9_]+\}`)

// bareTokens returns every {TOKEN} of text, braces kept, a `$`-led ${TOKEN}
// (shell parameter expansion, never an install-time token) excluded.
func bareTokens(text string) []string {
	var tokens []string
	for _, match := range installTimeTokenPattern.FindAllString(text, -1) {
		if !strings.HasPrefix(match, "$") {
			tokens = append(tokens, match)
		}
	}
	return tokens
}

func tokenSet(text string) map[string]bool {
	set := make(map[string]bool)
	for _, match := range bareTokens(text) {
		set[strings.Trim(match, "{}")] = true
	}
	return set
}

func carriesRegisteredToken(value string, installTime, runtimeSet map[string]bool) bool {
	for _, match := range bareTokens(value) {
		token := strings.Trim(match, "{}")
		if installTime[token] || runtimeSet[token] {
			return true
		}
	}
	return false
}

// substituteTokens replaces every {KEY} of every supplied key with its
// value in one pass over the original bytes, and returns the substitution count.
// A ${KEY} is a shell expansion: it maps to itself and is not counted.
func substituteTokens(raw []byte, values map[string]string) ([]byte, int) {
	text := string(raw)
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	replacements := make([]string, 0, 4*len(keys))
	total := 0
	for _, key := range keys {
		token := "{" + key + "}"
		total += strings.Count(text, token) - strings.Count(text, "$"+token)
		replacements = append(replacements, "$"+token, "$"+token, token, values[key])
	}
	return []byte(strings.NewReplacer(replacements...).Replace(text)), total
}

// leftoverTokens names every install-time token still present in content,
// sorted and unique — the interview's remaining work.
func leftoverTokens(content []byte, installTime map[string]bool) []string {
	seen := make(map[string]bool)
	for _, match := range bareTokens(string(content)) {
		token := strings.Trim(match, "{}")
		if installTime[token] {
			seen[token] = true
		}
	}
	tokens := make([]string, 0, len(seen))
	for token := range seen {
		tokens = append(tokens, "{"+token+"}")
	}
	sort.Strings(tokens)
	return tokens
}
