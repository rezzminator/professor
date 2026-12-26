package main

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/charmbracelet/x/term"

	"github.com/rezzminator/professor/pfm/internal/action"
	pfmchat "github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/clock"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/link"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// runLink is `pfm link`, over the machine config's links.
func runLink(args []string, stdout, stderr io.Writer, runtime commandRuntime) int {
	return link.Main(context.Background(), args, stdout, stderr, link.Deps{
		Config: runtime.Config, Client: link.NewClient(commandRunner), Env: paths.OSEnv{}, Clock: clock.Real,
		Terminal: term.IsTerminal(os.Stdin.Fd()), Stdin: os.Stdin,
	})
}

// runLinkAnswer is `pfm internal link`, the side of a link another machine's pfm calls over ssh.
func runLinkAnswer(args []string, stdout, stderr io.Writer, runtime commandRuntime) int {
	self, err := link.SelfName(runtime.Config.LinkConfig, paths.OSEnv{})
	if err != nil {
		fmt.Fprintf(stderr, "pfm internal link: %v\n", err)
	}
	return link.Answer(args, stdout, stderr, link.Handlers{
		Version: runtime.Version,
		Self:    self,
		List: func(repoName string, stderr io.Writer) ([]link.Chat, error) {
			request := chatrouter.ChatsRequest{RepoName: repoName, Lost: true}
			rows, _, err := listLocalChats(context.Background(), &runtime, request, stderr)
			return rows, err
		},
		Chat: func(args []string, origin link.Origin, stdout, stderr io.Writer) int {
			ctx := context.Background()
			if origin.Machine != "" {
				ctx = link.WithOrigin(ctx, origin)
			}
			return runChatWithRuntime(args, strings.NewReader(""), stdout, stderr, runtime, ctx)
		},
		Update: remoteUpdater(runtime, stderr).Update,
	})
}

// runRemoteChat runs `pfm chat {verb} {args…}` on address's machine and relays its streams and exit status.
// A call or ask carries this chat's identity (callOrigin; a sender pinned on ctx first), so the
// receiver signs it as the sender.
func runRemoteChat(
	ctx context.Context,
	verb string,
	address link.Address,
	args []string,
	stdout, stderr io.Writer,
	runtimes []commandRuntime,
) int {
	client := link.NewClient(commandRunner)
	words := append([]string{verb}, link.WithCWD(verb, args, runtimes[0].Paths.HomeRelativeCWD())...)
	var response link.Response
	var err error
	if verb == callVerb || verb == askAction {
		response, err = client.ChatFrom(ctx, address.Link, address.Remote, callOrigin(ctx, runtimes, stderr), words...)
	} else {
		response, err = client.Chat(ctx, address.Link, address.Remote, words...)
	}
	if err != nil {
		fmt.Fprintf(stderr, "pfm chat %s: %v\n", verb, err)
		return 1
	}
	fmt.Fprint(stdout, response.Stdout)
	fmt.Fprint(stderr, response.Stderr)
	return response.Exit
}

func resolveChatTarget(verb, target string, stderr io.Writer, runtimes []commandRuntime) (link.Address, int, bool) {
	address, err := link.ParseAddress(runtimeLinks(firstRuntime(runtimes)), target)
	if err == nil {
		return address, 0, true
	}
	fmt.Fprintf(stderr, "pfm chat %s: %v\n", verb, err)
	return address, 2, false
}

// callOrigin is who a message sent over a link signs as on the other machine: this chat's label and
// session id, with this machine's self name. A chat with no derivable identity sends the machine
// alone, and the receiver says so in its footer.
func callOrigin(ctx context.Context, runtimes []commandRuntime, stderr io.Writer) link.Origin {
	runtime, err := pfmconfig.OptionalRuntime(runtimes)
	if err != nil {
		fmt.Fprintf(stderr, "pfm chat: sender identity for the link: %v\n", err)
		return link.Origin{}
	}
	machine, err := link.SelfName(runtime.Config.LinkConfig, paths.OSEnv{})
	if err != nil || machine == "" {
		fmt.Fprintf(stderr, "pfm chat: no self name for the link (%v); the message goes unsigned\n", err)
		return link.Origin{}
	}
	engine, err := pfmchat.NewCallEngine(&runtime)
	if err != nil {
		fmt.Fprintf(
			stderr,
			"pfm chat: sender label and sid for the link: %v; the message names this machine only\n",
			err,
		)
		return link.Origin{Machine: machine}
	}
	sender := engine.OutgoingSender(ctx)
	return link.Origin{Machine: machine, Label: sender.Label, ID: sender.UUID}
}

// messageSender is who a message is from: the chat an MCP request pinned, the sender an answering pfm
// received over a link, or this process's own chat.
func messageSender(ctx context.Context, runtimes []commandRuntime) pfmchat.CallSender {
	if self, ok := pfmchat.ScopedSelf(ctx); ok && self.ID != "" {
		return pfmchat.CallSender{Session: self.ID}
	}
	origin, ok := link.OriginFrom(ctx)
	if !ok {
		return pfmchat.CallSender{Ambient: true}
	}
	from := cmp.Or(link.BackLink(runtimeLinks(firstRuntime(runtimes)), origin.Machine), origin.Machine)
	if chat := cmp.Or(origin.Label, origin.ID); chat != "" {
		from += ":" + chat
	}
	return pfmchat.CallSender{ReplyVia: from}
}

// openAcrossLink is `pfm chat open {link}:{chat}`: the K1 line that attaches this terminal to that
// chat over ssh, through the same dispatch a local open ends in. handled is false for a local target,
// returned as the chat it names here.
func openAcrossLink(target string, stdout, stderr io.Writer, runtime commandRuntime) (int, bool, string) {
	address, code, ok := resolveChatTarget("open", target, stderr, []commandRuntime{runtime})
	if !ok {
		return code, true, ""
	}
	if !address.IsRemote() {
		return 0, false, address.Chat
	}
	line, err := link.NewClient(commandRunner).AttachLine(address.Remote, "open", address.Chat)
	if err == nil {
		err = action.Dispatch(stdout, line)
	}
	if err != nil {
		fmt.Fprintf(stderr, "pfm chat open: %s: %v\n", address.Link, err)
		return 1, true, ""
	}
	return 0, true, ""
}
