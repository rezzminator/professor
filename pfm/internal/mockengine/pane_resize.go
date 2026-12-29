package mockengine

import (
	"context"
	"io"
	"os"
	"os/signal"
	"sync"
	"syscall"
)

// readPaneKeys is readKeys with a keyResize for every SIGWINCH until ctx ends
// or stdin closes. The mock writes its lines unwrapped, so a terminal that
// narrows cuts them until the frame is drawn again. The signal is taken before
// it returns, so no resize after the first paint is missed.
func readPaneKeys(ctx context.Context, stdin io.Reader) <-chan keyEvent {
	resized := make(chan os.Signal, 1)
	signal.Notify(resized, syscall.SIGWINCH)
	return pumpKeys(ctx, stdin, resized)
}

// repaint draws the screen even when its frame has not changed.
func (loop *paneLoop) repaint() {
	loop.painted = ""
	loop.paint()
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
	return pumpKeys(ctx, stdin, nil)
}

// pumpKeys is readKeys that also turns each signal on resized into a keyResize.
func pumpKeys(ctx context.Context, stdin io.Reader, resized chan os.Signal) <-chan keyEvent {
	keys := make(chan keyEvent, 64)
	// closing keeps a resize from being sent on the closed channel.
	var closing sync.Mutex
	closed, done := false, make(chan struct{})
	if resized != nil {
		go func() {
			defer signal.Stop(resized)
			for {
				select {
				case <-done:
					return
				case <-ctx.Done():
					return
				case <-resized:
				}
				closing.Lock()
				if !closed {
					select {
					case keys <- keyEvent{kind: keyResize}:
					default: // the keys waiting are drawn after the resize anyway
					}
				}
				closing.Unlock()
			}
		}()
	}
	go func() {
		defer func() {
			closing.Lock()
			defer closing.Unlock()
			closed = true
			close(keys)
			close(done)
		}()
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
