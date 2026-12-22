package link

import (
	"cmp"
	"context"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/cmdparse"
	"github.com/rezzminator/professor/pfm/internal/config"
)

// pathMarker leads the probe's path line, so a line a remote rc file prints is never read as it.
const pathMarker = "pfm-path "

// noPFMExit is the probe's exit when no login shell of the remote user finds pfm.
const noPFMExit = 127

// probeScript finds pfm the way the user's own terminal would: a non-interactive ssh command's
// PATH often lacks it, so it asks the remote login shell, then the interactive login shell, for
// an absolute path, prints it, and hands over to that pfm's hello. Both tries failing (pfm is
// a shell function or alias there, so `command -v` prints a bare word, or its PATH is set
// nowhere a login shell reads), it takes $HOME/.local/bin/pfm, where `pfm install` links pfm on
// every host, when that is executable.
var probeScript = `p=
for flags in -lc -lic; do
  p=$("${SHELL:-sh}" "$flags" 'command -v pfm' 2>/dev/null </dev/null | tail -n 1)
  case "$p" in /*) [ -x "$p" ] && break ;; esac
  p=
done
[ -n "$p" ] || { p="$HOME/.local/bin/pfm"; [ -x "$p" ] || p=; }
[ -n "$p" ] || { echo "no pfm on the login shell's PATH" >&2; exit ` + strconv.Itoa(noPFMExit) + `; }
printf '` + pathMarker + `%s\n' "$p"
exec "$p" internal link --protocol ` + strconv.Itoa(Protocol) + ` hello`

// Probe asks host for its pfm: the absolute path, self name, protocol and version a link records.
// A protocol mismatch returns the link as found together with its *Error.
func (c *Client) Probe(ctx context.Context, name, host string) (config.Link, error) {
	if err := config.ValidateLinkHost(host); err != nil {
		return config.Link{}, &Error{Link: name, Kind: KindFailed, Detail: err.Error()}
	}
	result, err := c.ssh(ctx, name, host, "sh -c "+cmdparse.Quote(probeScript))
	if err != nil {
		return config.Link{}, err
	}
	path := ""
	for _, line := range strings.Split(string(result.Stdout), "\n") {
		if found, ok := strings.CutPrefix(line, pathMarker); ok {
			path = found
		}
	}
	if result.ExitCode == noPFMExit || !filepath.IsAbs(path) {
		return config.Link{}, &Error{
			Link:   name,
			Kind:   KindFailed,
			Detail: cmp.Or(lastOutputLine(string(result.Stderr)), "no pfm path in the probe's answer"),
		}
	}
	response, err := decodeResponse(name, result)
	link := config.Link{
		Host:     host,
		PFM:      path,
		Self:     response.Self,
		Protocol: response.Protocol,
		Version:  response.Version,
	}
	return link, err
}
