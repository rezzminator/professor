package chatrouter

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// StreamRequest is `chat stream`'s flags.
type StreamRequest struct {
	Target, Filter         string
	Margin                 int
	FromStart, Raw, Follow bool
}

// Stream follows the chat's transcript on stdout through crosschat's command line, and returns its exit code.
// A chat that ended is said on stderr.
func (verbs Verbs) Stream(ctx context.Context, request StreamRequest, stdout, stderr io.Writer) (int, error) {
	server, err := verbs.connect(ctx)
	if err != nil {
		return codeFailed, err
	}
	address, err := verbs.located(ctx, server, request.Target)
	server.close()
	if err != nil {
		return codeFailed, err
	}
	flags := map[string]any{}
	if request.Filter != "" {
		flags["filter"] = request.Filter
	}
	if request.Margin > 0 {
		flags["margin"] = strconv.Itoa(request.Margin)
	}
	for name, set := range map[string]bool{"from-start": request.FromStart, "raw": request.Raw, "no-follow": !request.Follow} {
		if set {
			flags[name] = true
		}
	}
	var said strings.Builder
	router := Router{Bin: server.bin, Runner: verbs.Runner}
	code, err := router.Run(ctx, newRequest("stream", flags, address), nil, stdout, &said)
	switch {
	case err != nil:
		return code, err
	case code == codeNotRunning:
		fmt.Fprintf(stderr, "pfm chat stream: %s is gone\n", request.Target)
	case code != 0:
		fmt.Fprintf(stderr, "pfm chat stream: %s\n", failureLine(said.String()))
	case said.Len() > 0:
		fmt.Fprint(stderr, said.String())
	}
	return code, nil
}

// WatchRequest is `chat watch`'s targets and flags, seconds as whole numbers.
type WatchRequest struct {
	Targets                      []string
	Transitions, NoWorking, Once bool
	QuietAfter, IdleAfter, Poll  int
	OnIdle, OnExit               string
}

// Watch runs crosschat's watcher on stdout and returns its exit code. Without Transitions every named target
// is found first, so a name nothing answers to is refused before anything is watched; a glob is never asked.
func (verbs Verbs) Watch(ctx context.Context, request WatchRequest, stdout, stderr io.Writer) (int, string, error) {
	server, err := verbs.connect(ctx)
	if err != nil {
		return codeFailed, "", err
	}
	targets := append([]string(nil), request.Targets...)
	for index, target := range targets {
		if request.Transitions || strings.ContainsAny(target, "*?[") {
			continue
		}
		if targets[index], err = verbs.located(ctx, server, target); err != nil {
			server.close()
			return codeFailed, target, err
		}
	}
	server.close()
	flags := map[string]any{"poll": strconv.Itoa(request.Poll)}
	for name, set := range map[string]bool{"transitions": request.Transitions, "no-working": request.NoWorking, "once": request.Once} {
		if set {
			flags[name] = true
		}
	}
	for name, seconds := range map[string]int{"quiet-after": request.QuietAfter, "idle-after": request.IdleAfter} {
		if seconds > 0 {
			flags[name] = strconv.Itoa(seconds)
		}
	}
	for name, command := range map[string]string{"on-idle": request.OnIdle, "on-exit": request.OnExit} {
		if strings.TrimSpace(command) != "" {
			flags[name] = hookFacts + command
		}
	}
	router := Router{Bin: server.bin, Runner: verbs.Runner}
	code, err := router.Run(ctx, newRequest("watch", flags, targets...), nil, stdout, stderr)
	return code, "", err
}

// hookFacts hands a watch hook crosschat's chat facts under pfm's names.
const hookFacts = `export CC_CHAT_NAME="$CROSSCHAT_CHAT_NAME" CC_CHAT_STATE="$CROSSCHAT_CHAT_STATE" ` +
	`CC_CHAT_ENGINE="$CROSSCHAT_CHAT_ENGINE" CC_CHAT_SESSION_ID="$CROSSCHAT_CHAT_SESSION_ID" ` +
	`CC_CHAT_ERROR="$CROSSCHAT_CHAT_ERROR" CC_CHAT_IDLE_SECONDS="$CROSSCHAT_CHAT_IDLE_SECONDS"
CC_CHAT_SOCKET="${CROSSCHAT_CHAT_TERMINAL#*:}"; CC_CHAT_SOCKET="${CC_CHAT_SOCKET%:*}"
case "$CROSSCHAT_CHAT_TERMINAL" in tmux:*) CC_CHAT_SOCKET="${CC_CHAT_SOCKET##*/}" ;; esac
export CC_CHAT_SOCKET
`
