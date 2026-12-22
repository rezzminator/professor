package call

import (
	"context"
	"strings"
	"unicode"

	"github.com/rezzminator/professor/pfm/internal/naming"
)

// signatureParts builds the footer a recipient reads to know who spoke and
// how to answer. Two rules it got wrong for a long time are load-bearing here.
//
// The reply hint advertises the LABEL whenever there is one, and the sid
// otherwise — never the tmux session. A chat knows names; the fleet's
// resolver turns them into panes (ResolveRosterName: the exact name, or an
// id prefix of eight or more characters — the same eight the sid part shows).
// The session is a socket file name: it used to be the fallback here, and a
// server whose first capture showed no statusline yet stamped it on every
// message for a day, so peers replied to a socket, which landed in the
// comms ledger as the target and minted a cosmos node named after it. A
// sender with neither a label nor an id has nothing a peer could resolve,
// and says so (unsignedFooter) instead of offering its socket.
//
// There is no 🔖 part any more, and its absence is deliberate rather than an
// omission. 🔖 is the STATUSLINE's identity marker, and naming.BookmarkLabelFor
// scrapes a pane's own label by finding the last 🔖 line on screen. Stamping
// it into a delivered message wrote the SENDER's identity into the
// RECIPIENT's pane, where the scraper could read it back as the recipient's
// own label — a chat's identity becoming whatever the last message it
// received claimed its sender was called. The reply hint above already names
// the sender, so nothing is lost by not re-stating it under a marker that
// means something else.
func signatureParts(sender Sender) []string {
	parts := make([]string, 0, 2)
	if sender.UUID != "" {
		parts = append(parts, "sid "+headRunes(sender.UUID, 8))
	}
	if sender.Machine != "" && sender.Label == "" && sender.UUID == "" {
		// A remote chat that could not name itself: the machine is all the receiver can state.
		return append(parts, "sent from a chat on machine "+sender.Machine+" with no label or sid: no reply address")
	}
	if sender.Machine != "" && sender.Link == "" {
		// No reply marker: a sender this machine cannot route to offers no address.
		return append(parts, "sent from machine "+sender.Machine+", which has no link here: no reply address")
	}
	if address := replyAddress(sender); address != "" {
		parts = append(
			parts,
			naming.DeliveredFooterMarker+address+" <message>",
		)
	}
	return parts
}

// PinSender makes sender the identity every footer of one delivery signs with, as a message
// carried over a link names its remote sender instead of this process's own chat.
func PinSender(ctx context.Context, sender Sender) context.Context { return withSender(ctx, sender) }

// OutgoingSender is who this process's delivery would sign as, for a message sent on to another machine.
func (engine *Engine) OutgoingSender(ctx context.Context) Sender { return engine.sender(ctx) }

// replyAddress is the one string a recipient can pass straight back to
// call. A label with whitespace is quoted, because a codex chat's
// label is its tmux WINDOW name and those legitimately contain spaces —
// unquoted, "call Delivery Trust <message>" reads as a target plus a
// stray word. Quoting is safe for the label's other hazard too: ':' is tmux's
// session:window separator, but this is a call argument and never a
// tmux target, and pfmcall.Resolve hands a label to the label resolver, which
// answers with a %pane id.
//
// Without a label the address is the sid — the same eight characters the
// footer's sid part shows, which the roster resolves as an id prefix. It is
// never the session: see signatureParts.
func replyAddress(sender Sender) string {
	address := sender.Label
	if address == "" {
		address = headRunes(sender.UUID, 8)
	}
	if address != "" && sender.Link != "" {
		address = sender.Link + ":" + address
	}
	if strings.ContainsFunc(address, unicode.IsSpace) {
		return `"` + address + `"`
	}
	return address
}
