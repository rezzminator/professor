package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	pfmchat "github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/cli"
)

// runChatModal denies a dialog: down to its choice, then Enter.
func runChatModal(args []string, stdout, stderr io.Writer, runtimes ...commandRuntime) int {
	const usage = "usage: pfm chat modal <target> deny <down-count>"
	if len(args) == 1 && cli.IsHelpFlag(args[0]) {
		fmt.Fprintln(stdout, usage)
		fmt.Fprintln(stdout, "Press Down the given number of times, then Enter.")
		return 0
	}
	if len(args) != 3 || args[1] != "deny" {
		fmt.Fprintln(stderr, usage)
		return 2
	}
	count, err := strconv.Atoi(args[2])
	if err != nil || count < 0 {
		fmt.Fprintln(stderr, "pfm chat modal: down-count must be a non-negative integer")
		fmt.Fprintln(stderr, usage)
		return 2
	}
	const modalKeyDelay = 200 * time.Millisecond // let the dialog redraw its choice
	keys := pfmchat.KeysRequest{Keys: append(slices.Repeat([]string{"Down"}, count), "Enter"), Delay: modalKeyDelay}
	if _, err := chatVerbs(firstRuntime(runtimes)).Keys(context.Background(), args[0], keys); err != nil {
		return reportChatRefusal("modal", err, args[0], stdout, stderr)
	}
	fmt.Fprintf(stdout, "modal denied on %s\n", args[0])
	return 0
}

const chatKeysUsage = "usage: pfm chat keys [--delay DURATION] [--literal] [--capture] <target> <key>..."

func runChatKeys(args []string, stdout, stderr io.Writer, runtimes ...commandRuntime) int {
	flags := cli.NewFlagSet("chat keys", chatKeysUsage, stderr)
	delay := flags.Duration(
		"delay", pfmchat.KeysDefaultDelay, "pause between keys (e.g. 250ms)",
	)
	literal := flags.Bool(
		"literal", false, "type the arguments as text instead of pressing them",
	)
	capture := flags.Bool(
		"capture", false, "print the pane after the keys land",
	)
	rest, code, ok := cli.ParseFlagsAnywhere(flags, args)
	if !ok {
		return code
	}
	if len(rest) < 2 {
		flags.Usage()
		return 2
	}
	target := rest[0]
	keys := pfmchat.KeysRequest{
		Keys: rest[1:], Literal: *literal, Delay: *delay, Capture: *capture,
	}
	if err := keys.Validate(); err != nil {
		fmt.Fprintf(stderr, "pfm chat keys: %v\n", err)
		return 2
	}

	keyed, err := chatVerbs(firstRuntime(runtimes)).Keys(context.Background(), target, keys)
	if !keyed.Landed {
		return reportChatRefusal("keys", err, target, stdout, stderr)
	}
	fmt.Fprintf(stdout, "%s\t%d key(s)\t%s\n", keyed.Chat.Name, keyed.Sent.Count, strings.Join(keys.Keys, " "))
	if err != nil {
		return reportChatRefusal("keys", err, target, stdout, stderr)
	}
	fmt.Fprint(stdout, keyed.Sent.Screen)
	return 0
}

// reportChatRefusal renders a chat function's failure at the CLI door: a target scan that could not look as
// reportTargetError, an unknown chat as its missing row (renderNoSuchChat), any other refusal (pfmchat.Refusal)
// as the verb's stderr line exiting its code; an error that is no refusal means a step could not run (exit 1).
func reportChatRefusal(verb string, err error, name string, stdout, stderr io.Writer) int {
	var target *pfmchat.TargetError
	var refusal pfmchat.Refusal
	switch {
	case errors.As(err, &target):
		return reportTargetError(err, name, stdout, stderr, false)
	case errors.As(err, &refusal) && refusal.Code == pfmcall.CodeUnknown:
		return renderNoSuchChat(name, stdout, stderr, false)
	case errors.As(err, &refusal) && refusal.Code == pfmcall.CodeAmbiguous:
		fmt.Fprintf(stderr, "pfm chat: %s\n", refusal.Message)
		return refusal.Code
	case errors.As(err, &refusal):
		fmt.Fprintf(stderr, "pfm chat %s: %s\n", verb, refusal.Message)
		return refusal.Code
	}
	fmt.Fprintf(stderr, "pfm chat %s: %v\n", verb, err)
	return 1
}
