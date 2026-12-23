package mockengine

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/x/term"
)

type keyKind int

const (
	keyRune keyKind = iota
	keyEnter
	keyEscape
	keyBackspace
	// keyStash is C-s, which pfm's reload sends to park a real draft before
	// typing /exit (internal/reload/exit_render.go stashDraft). Like Claude
	// Code's, it toggles: an empty composer gets the pending stash back, and so
	// does the next submit.
	keyStash
	// keyLeft is the left arrow, which on an empty Claude composer over
	// running background agents hands the keyboard to the agents panel.
	keyLeft
	// keyDown is the down arrow, which moves a dialog's cursor off its
	// default row.
	keyDown
)

type keyEvent struct {
	kind keyKind
	r    rune
}

// keyDecoder turns raw terminal bytes into key events. CSI sequences (arrows,
// function keys) are swallowed even when a read splits them; a lone ESC that
// ends a read is the Escape key, which is how tmux send-keys Escape arrives.
type keyDecoder struct {
	pending []byte
	inCSI   bool
	// csiParams counts the bytes between a CSI's introducer and its final byte.
	csiParams int
}

func (decoder *keyDecoder) feed(input []byte) []keyEvent {
	events := make([]keyEvent, 0, len(input))
	buffer := append(append([]byte(nil), decoder.pending...), input...)
	decoder.pending = nil
	for index := 0; index < len(buffer); {
		if decoder.inCSI {
			final := buffer[index]
			index++
			if final >= 0x40 && final <= 0x7e {
				decoder.inCSI = false
				if decoder.csiParams == 0 {
					switch final {
					case 'B':
						events = append(events, keyEvent{kind: keyDown})
					case 'D':
						events = append(events, keyEvent{kind: keyLeft})
					}
				}
				continue
			}
			decoder.csiParams++
			continue
		}
		b := buffer[index]
		switch {
		case b == '\r' || b == '\n':
			events = append(events, keyEvent{kind: keyEnter})
			index++
		case b == 0x7f || b == 0x08:
			events = append(events, keyEvent{kind: keyBackspace})
			index++
		case b == 0x13:
			events = append(events, keyEvent{kind: keyStash})
			index++
		case b == 0x1b:
			if index+1 >= len(buffer) {
				events = append(events, keyEvent{kind: keyEscape})
				index++
				continue
			}
			if buffer[index+1] == '[' || buffer[index+1] == 'O' {
				decoder.inCSI, decoder.csiParams = true, 0
				index += 2
				continue
			}
			events = append(events, keyEvent{kind: keyEscape})
			index++
		case b < 0x20:
			index++
		default:
			r, size := utf8.DecodeRune(buffer[index:])
			if r == utf8.RuneError && size <= 1 {
				if !utf8.FullRune(buffer[index:]) {
					decoder.pending = append([]byte(nil), buffer[index:]...)
					return events
				}
				index++
				continue
			}
			events = append(events, keyEvent{kind: keyRune, r: r})
			index += size
		}
	}
	return events
}

// composer is the one-line draft every engine TUI edits.
type composer struct {
	draft   []rune
	stashed string
}

func (draft *composer) apply(event keyEvent) {
	switch event.kind {
	case keyRune:
		draft.draft = append(draft.draft, event.r)
	case keyBackspace:
		if len(draft.draft) > 0 {
			draft.draft = draft.draft[:len(draft.draft)-1]
		}
	case keyStash:
		if len(draft.draft) > 0 {
			draft.stashed = string(draft.draft)
			draft.draft = nil
		} else if draft.stashed != "" {
			draft.draft = []rune(draft.stashed)
			draft.stashed = ""
		}
	case keyEnter, keyEscape:
	}
}

func (draft *composer) text() string { return string(draft.draft) }

// take returns the draft and clears it; an empty draft returns "". Like Claude Code's, a submit
// gives the composer the pending stash back.
func (draft *composer) take() string {
	line := strings.TrimSpace(string(draft.draft))
	draft.draft = nil
	if line != "" && draft.stashed != "" {
		draft.draft, draft.stashed = []rune(draft.stashed), ""
	}
	return line
}

// rawTerminal puts a terminal stdin into raw mode for the life of ctx and
// returns the restore function. A non-terminal stdin (a pipe in a test) is
// left alone: cooked bytes decode the same way.
func rawTerminal(stdin io.Reader, stderr io.Writer) (restore func(), err error) {
	file, ok := stdin.(*os.File)
	if !ok || !term.IsTerminal(file.Fd()) {
		return func() {}, nil
	}
	state, err := term.MakeRaw(file.Fd())
	if err != nil {
		return nil, fmt.Errorf("raw terminal: %w", err)
	}
	return func() {
		if err := term.Restore(file.Fd(), state); err != nil {
			fmt.Fprintf(stderr, "mock-engine: restore terminal: %v\n", err)
		}
	}, nil
}

// readKeys pumps stdin into a channel of key events until stdin closes or ctx
// ends. The channel closes on either, so a TUI can tell "the pane went away".
//
// ctx is honoured BETWEEN reads, never during one: stdin.Read has no deadline
// here (the pane's pty is not a pollable *os.File in every host this mock
// runs on), so the pump leaves at the first byte after cancellation, or at the
// EOF the caller's own close of the write end delivers — whichever comes
// first. Checking ctx only while handing an event over was not enough: a read
// that decodes to NO events (a CSI arrow sequence, a split rune) went straight
// back into Read and the pump outlived its context.
func readKeys(ctx context.Context, stdin io.Reader) <-chan keyEvent {
	keys := make(chan keyEvent, 64)
	go func() {
		defer close(keys)
		var decoder keyDecoder
		buffer := make([]byte, 256)
		for {
			count, err := stdin.Read(buffer)
			if ctx.Err() != nil {
				return
			}
			for _, event := range decoder.feed(buffer[:count]) {
				select {
				case keys <- event:
				case <-ctx.Done():
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	return keys
}
