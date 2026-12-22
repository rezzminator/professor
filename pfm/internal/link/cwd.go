package link

import "strings"

// WithCWD is the argv of a remote `chat new` with --cwd {dir} put first when the caller gave none and
// dir (this machine's working directory as a `~/` path) is not empty: the remote expands it against its
// own home, and an older remote reads it literally and fails. Any other verb or argv comes back as given.
func WithCWD(verb string, args []string, dir string) []string {
	if verb != "new" || dir == "" {
		return args
	}
	for _, arg := range args {
		if arg == "--" {
			break
		}
		if name := strings.TrimLeft(arg, "-"); arg != name && (name == "cwd" || strings.HasPrefix(name, "cwd=")) {
			return args
		}
	}
	return append([]string{"--cwd", dir}, args...)
}
