package deps

import (
	"fmt"

	"github.com/rezzminator/professor/pfm/internal/lazyregexp"
)

// embeddedVersionPattern is a dotted number: digits, then one or more ".digits".
var embeddedVersionPattern = lazyregexp.MustCompile(`\d+(\.\d+)+`)

// EmbeddedVersion is the first dotted number anywhere in output, for a command whose
// version output has no fixed shape: `jq-1.7.1`, ShellCheck's `version: 0.9.0` on its
// second line. firstVersion reads only the first line's first numeric field, so it
// cannot serve those.
func EmbeddedVersion(output string) (string, error) {
	if version := embeddedVersionPattern.FindString(output); version != "" {
		return version, nil
	}
	return "", fmt.Errorf("no version in %q", FirstLine(output))
}
