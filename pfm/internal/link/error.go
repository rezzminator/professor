package link

import (
	"fmt"
	"strings"
)

// Kind names why a remote call failed; each prints as itself, so a listing never reads a failed
// link as one with no chats.
type Kind string

const (
	KindUnreachable Kind = "unreachable"
	KindAuth        Kind = "auth failed"
	KindTimeout     Kind = "timed out"
	KindProtocol    Kind = "protocol mismatch"
	KindFailed      Kind = "failed"
)

// Error is one link's failed call. Remote is the answering side's protocol for KindProtocol.
type Error struct {
	Link   string
	Kind   Kind
	Detail string
	Remote int
}

func (e *Error) Error() string {
	if e.Kind == KindProtocol {
		return protocolMessage(e.Link, e.Remote)
	}
	if e.Detail == "" {
		return fmt.Sprintf("%s: %s", e.Link, e.Kind)
	}
	return fmt.Sprintf("%s: %s (%s)", e.Link, e.Kind, e.Detail)
}

func protocolMessage(name string, remote int) string {
	side := "on " + name
	if remote > Protocol {
		side = "here"
	}
	if remote <= 0 {
		return fmt.Sprintf("%s runs no link protocol, this machine %d: update pfm %s", name, Protocol, side)
	}
	return fmt.Sprintf("%s runs link protocol %d, this machine %d: update pfm %s", name, remote, Protocol, side)
}

// sshExit is the status ssh itself exits with when it, not the remote command, failed.
const sshExit = 255

// classifySSH reads ssh's own failure from the last line it wrote to stderr.
func classifySSH(name, stderr string) *Error {
	detail := lastOutputLine(stderr)
	lower := strings.ToLower(detail)
	kind := KindUnreachable
	switch {
	case strings.Contains(lower, "permission denied"),
		strings.Contains(lower, "host key verification failed"),
		strings.Contains(lower, "too many authentication failures"):
		kind = KindAuth
	case strings.Contains(lower, "timed out"):
		kind = KindTimeout
	}
	if detail == "" {
		detail = "ssh exited 255"
	}
	return &Error{Link: name, Kind: kind, Detail: detail}
}

func lastOutputLine(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}
