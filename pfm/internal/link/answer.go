package link

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strconv"
)

// Handlers is what Answer needs from the answering pfm.
type Handlers struct {
	Version string
	Self    string
	// List is this machine's chat rows: those whose repo directory is named repoName, every one
	// for ""; a partial failure is written to stderr.
	List func(repoName string, stderr io.Writer) ([]Chat, error)
	// Chat runs `pfm chat {args…}` and returns its exit status.
	// origin is the sending chat's identity when the message comes from another machine's chat.
	Chat func(args []string, origin Origin, stdout, stderr io.Writer) int
	// Update moves this machine's Professor clone to commit and reinstalls.
	Update func(ctx context.Context, commit string) (UpdateResult, error)
}

// AnswerUsage is `pfm internal link`'s usage.
const AnswerUsage = "usage: pfm internal link --protocol N [--from-machine M [--from-label L] [--from-sid S]] {hello | ls [--all | --repo NAME] | chat VERB ARGS… | update --commit SHA}"

// Answer answers one call from another machine's pfm: exactly one JSON Response line on stdout,
// a refusal included, so the asking side never reads a failure as an empty answer. A caller on
// another protocol is refused before anything runs. Only usage it cannot parse exits non-zero.
func Answer(args []string, stdout, stderr io.Writer, h Handlers) int {
	if len(args) < 3 || args[0] != "--protocol" {
		fmt.Fprintln(stderr, AnswerUsage)
		return 2
	}
	response := Response{Protocol: Protocol, Version: h.Version, Self: h.Self}
	caller, err := strconv.Atoi(args[1])
	if err != nil {
		fmt.Fprintln(stderr, AnswerUsage)
		return 2
	}
	origin, rest, ok := parseOrigin(args[2:])
	if !ok || len(rest) == 0 {
		fmt.Fprintln(stderr, AnswerUsage)
		return 2
	}
	verb, rest := rest[0], rest[1:]
	switch {
	case caller != Protocol:
		response.Error = fmt.Sprintf("caller runs link protocol %d, this machine %d", caller, Protocol)
	case verb == VerbHello:
	case verb == VerbLs:
		serveList(rest, &response, h)
	case verb == VerbChat:
		serveChat(rest, origin, &response, h)
	case verb == VerbUpdate:
		serveUpdate(rest, &response, h)
	default:
		response.Error = "unknown link verb " + strconv.Quote(verb)
	}
	encoded, err := json.Marshal(response)
	if err != nil {
		fmt.Fprintf(stderr, "pfm internal link: encode answer: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "%s\n", encoded)
	return 0
}

func serveList(args []string, response *Response, h Handlers) {
	repoName := ""
	switch {
	case len(args) == 1 && args[0] == "--all":
	case len(args) == 2 && args[0] == "--repo" && args[1] != "":
		repoName = args[1]
	default:
		response.Error = "ls takes --all or --repo NAME"
		return
	}
	var warnings bytes.Buffer
	chats, err := h.List(repoName, &warnings)
	response.Stderr = warnings.String()
	if err != nil {
		response.Error = "ls: " + err.Error()
		return
	}
	response.Chats = chats
}

func serveChat(args []string, origin Origin, response *Response, h Handlers) {
	if len(args) == 0 || !slices.Contains(ChatVerbs, args[0]) {
		response.Error = fmt.Sprintf("chat takes one of %v", ChatVerbs)
		return
	}
	var stdout, stderr bytes.Buffer
	response.Exit = h.Chat(args, origin, &stdout, &stderr)
	response.Stdout, response.Stderr = stdout.String(), stderr.String()
}

func serveUpdate(args []string, response *Response, h Handlers) {
	if len(args) != 2 || args[0] != "--commit" {
		response.Error = "update takes --commit SHA"
		return
	}
	result, err := h.Update(context.Background(), args[1])
	if err != nil {
		response.Error = "update: " + err.Error()
		return
	}
	response.Update = &result
}
