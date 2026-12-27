package gather

import (
	"fmt"
	"strconv"
	"strings"
)

// parseProcessStatus reads one status file's identity and thread count, -1 for
// a file with no Threads line.
func parseProcessStatus(pid int, path, content string) (ProcessIdentity, int, error) {
	var identity ProcessIdentity
	foundName := false
	foundUID := false
	ended := false
	threads := -1
	for _, line := range strings.Split(content, "\n") {
		if value, found := strings.CutPrefix(line, "State:"); found {
			fields := strings.Fields(value)
			ended = len(fields) > 0 && (fields[0] == "Z" || fields[0] == "X")
		}
		if value, found := strings.CutPrefix(line, "Threads:"); found {
			count, parseErr := strconv.Atoi(strings.TrimSpace(value))
			if parseErr != nil {
				return ProcessIdentity{}, 0, fmt.Errorf(
					"parse thread count for pid %d from %s: %w",
					pid,
					path,
					parseErr,
				)
			}
			threads = count
		}
		if value, found := strings.CutPrefix(line, "Name:"); found {
			identity.Command = strings.TrimSpace(value)
			foundName = identity.Command != ""
			continue
		}
		if value, found := strings.CutPrefix(line, "Uid:"); found {
			fields := strings.Fields(value)
			if len(fields) < 2 {
				return ProcessIdentity{}, 0, fmt.Errorf(
					"parse effective uid for pid %d from %s: malformed Uid field",
					pid,
					path,
				)
			}
			effectiveUID, parseErr := strconv.ParseUint(fields[1], 10, 32)
			if parseErr != nil {
				return ProcessIdentity{}, 0, fmt.Errorf(
					"parse effective uid for pid %d from %s: %w",
					pid,
					path,
					parseErr,
				)
			}
			identity.EffectiveUID = uint32(effectiveUID)
			foundUID = true
		}
	}
	if !foundName {
		return ProcessIdentity{}, 0, fmt.Errorf(
			"read process identity for pid %d from %s: missing Name field",
			pid,
			path,
		)
	}
	if !foundUID {
		return ProcessIdentity{}, 0, fmt.Errorf(
			"read process identity for pid %d from %s: missing Uid field",
			pid,
			path,
		)
	}
	if ended && threads < 0 {
		return ProcessIdentity{}, 0, fmt.Errorf(
			"read process identity for pid %d from %s: missing Threads field",
			pid,
			path,
		)
	}
	identity.Zombie = ended && threads == 1
	return identity, threads, nil
}
