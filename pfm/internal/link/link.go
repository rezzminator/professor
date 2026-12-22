// Package link reaches another machine's pfm over SSH: the links in the machine config, the one
// ssh transport every remote call takes, the {link}:{chat} address every chat verb splits, the
// link protocol both sides check on every answer, and `pfm link` itself.
//
// Entry points:
//   - ParseAddress, LocalTargets (address.go): a chat target, split into a link and its remote chat, or
//     left local; targets that stay here, a {self}:{chat} one cut to the chat.
//   - NewClient, Client.Call, Client.Chat (transport.go): one remote verb through one ssh exec;
//     Client.ChatFrom sends it for another machine's chat, Client.AttachLine opens one in this terminal.
//   - Origin, WithOrigin, OriginFrom, BackLink (origin.go): the sender of a message that crossed a link.
//   - Each, ListChats, WriteListingJSON (fanout.go): one call per link, concurrent and bounded; the
//     remote chat rows; `pfm chat ls --json`.
//   - Comms (comms.go): `pfm chat comms`, the messages between chats over this machine and its links.
//   - SelfName (self.go): the name this machine's rows show.
//   - Client.Update, UpdateAll, UpdateLine (update.go): move a link's Professor clone to a commit.
//   - Updater (update_remote.go): the remote side of that update, git, make, then pfm install.
//   - Answer (answer.go): the remote side, `pfm internal link`, one JSON Response per call.
//   - Main (cli.go): `pfm link add|ls|rename|test|rm|self`.
//
// cwd.go: WithCWD, the working directory a remote chat new starts in when the caller named none.
// error.go: Error and its kinds, how a failed ssh run or answer is classified.
// probe.go: Probe, the remote pfm's absolute path, self name, protocol and version.
// cli_ls.go: `pfm link ls|test`, each link answered live, one row or failure line each.
// cli_edit.go: `pfm link rename|rm|self`.
package link

import "github.com/rezzminator/professor/pfm/internal/config"

// Protocol is this pfm's link protocol: bumped only when the cross-machine format below or a
// remote verb's arguments change; two pfm builds with the same number work together.
const Protocol = 1

// The remote side's argv after the recorded pfm path: `pfm internal link --protocol N {verb} …`.
const (
	VerbHello  = "hello"
	VerbLs     = "ls"
	VerbChat   = "chat"
	VerbUpdate = "update"
)

// ChatVerbs are the `pfm chat` verbs a link carries through VerbChat.
var ChatVerbs = []string{"last", "status", "read", "call", "ask", "new", "kill", "capture", "comms"}

// Response is the one JSON line every `pfm internal link` call prints: the answering side's
// protocol, version and self name always, then the verb's result.
type Response struct {
	Protocol int           `json:"protocol"`
	Version  string        `json:"version"`
	Self     string        `json:"self"`
	Error    string        `json:"error,omitempty"`
	Chats    []Chat        `json:"chats,omitempty"`
	Update   *UpdateResult `json:"update,omitempty"`
	Exit     int           `json:"exit,omitempty"`
	Stdout   string        `json:"stdout,omitempty"`
	Stderr   string        `json:"stderr,omitempty"`
}

// Chat is one `pfm chat ls` row as it crosses a link. Machine is filled by the asking side: the
// link's name for a remote row, the self name for a local one.
type Chat struct {
	Machine string `json:"-"`
	Name    string `json:"name"`
	// Nameless says Name is a stand-in drawn for people; WriteListingJSON empties it.
	Nameless   bool   `json:"nameless,omitempty"`
	Session    string `json:"session"`
	State      string `json:"state"`
	Presence   string `json:"presence,omitempty"`
	Dir        string `json:"dir,omitempty"`
	LastPrompt string `json:"lastPrompt,omitempty"`
	Note       string `json:"note,omitempty"`
	// Address is the target every chat verb takes for exactly this chat, two of one name included;
	// "" from a linked pfm that does not send it.
	Address string `json:"address,omitempty"`
}

// Named is one link with its name, the unit Each and the CLI walk.
type Named struct {
	Name string
	Link config.Link
}

// Sorted is every link of cfg in name order.
func Sorted(cfg config.LinkConfig) []Named {
	names := cfg.LinkNames()
	links := make([]Named, 0, len(names))
	for _, name := range names {
		links = append(links, Named{Name: name, Link: cfg.Links[name]})
	}
	return links
}
