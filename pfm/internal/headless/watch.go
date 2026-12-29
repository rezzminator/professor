package headless

import (
	"fmt"
	"path"
	"strings"
	"time"
)

// MinPoll is the shortest cadence a watch samples at, and its default.
const MinPoll = 10 * time.Second

// ClassifyTarget says whether a watch target is a glob (it contains any of
// `*?[`) rather than a seat name, and refuses a malformed pattern with
// path.ErrBadPattern wrapped.
func ClassifyTarget(target string) (glob bool, err error) {
	if !strings.ContainsAny(target, "*?[") {
		return false, nil
	}
	if _, err := path.Match(target, ""); err != nil {
		return true, fmt.Errorf("watch target %q: %w", target, err)
	}
	return true, nil
}

// ErrorLine is the ERROR line of a target whose resolving failed: the cause with every run of whitespace
// collapsed to one space, so the line stays one monitor event.
func ErrorLine(name string, cause error) string {
	return "ERROR " + name + " " + strings.Join(strings.Fields(cause.Error()), " ")
}
