package chatrouter

import (
	"context"
	"sync"
)

// byServer is what each terminal server answers, by its socket.
type byServer[T any] map[string]func() (T, error)

// ask puts read to the server at socket once, beside every other server asked: a fleet has a tmux server a
// chat. Its entry waits for the answer.
func (servers byServer[T]) ask(ctx context.Context, socket string, read func(context.Context, string) (T, error)) {
	if servers[socket] != nil {
		return
	}
	answer := sync.OnceValues(func() (T, error) { return read(ctx, socket) })
	servers[socket] = answer
	go func() { _, _ = answer() }() // its reader gets the error
}
