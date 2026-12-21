package link

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/naming"
)

// Address is a chat target after ParseAddress: Link is "" for this machine, Chat the target the
// owning machine resolves.
type Address struct {
	Link   string
	Remote config.Link
	Chat   string
}

// IsRemote reports a target on a linked machine.
func (address Address) IsRemote() bool { return address.Link != "" }

// String is the address as the user types it.
func (address Address) String() string {
	if !address.IsRemote() {
		return address.Chat
	}
	return address.Link + ":" + address.Chat
}

// UnknownLinkError is a `pfm link` verb naming a link this machine does not have.
type UnknownLinkError struct{ Name string }

func (e *UnknownLinkError) Error() string { return "no link named " + e.Name }

// ErrNoChat is a {link}: target with nothing after the colon.
var ErrNoChat = errors.New("no chat after the link name")

// ParseAddress is the one split of a chat target every chat verb takes. A target is remote only when
// the text before its first ':' is a link this machine has and a chat name follows with no space:
// `devbox:builder`. Any other target — a bare name, a seat: handle, a socket path, a label such as
// `fix: tests` or `COSMOS:x` with no link COSMOS — stays local, exactly as before links existed.
func ParseAddress(cfg config.LinkConfig, target string) (Address, error) {
	local := Address{Chat: target}
	prefix, chat, found := strings.Cut(target, ":")
	if !found || naming.ReservedLabel(target) || strings.Contains(prefix, "/") ||
		config.ValidateLinkName(prefix) != nil {
		return local, nil
	}
	if first, _ := utf8.DecodeRuneInString(chat); chat != "" && unicode.IsSpace(first) {
		return local, nil
	}
	remote, ok := cfg.Links[prefix]
	if !ok {
		return local, nil
	}
	if chat == "" {
		return local, fmt.Errorf("%s: %w", target, ErrNoChat)
	}
	return Address{Link: prefix, Remote: remote, Chat: chat}, nil
}
