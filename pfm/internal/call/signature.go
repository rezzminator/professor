package call

import (
	"context"
)

// PinSender makes sender the identity every footer of one delivery signs with, as a message
// carried over a link names its remote sender instead of this process's own chat.
func PinSender(ctx context.Context, sender Sender) context.Context {
	return context.WithValue(ctx, senderKey{}, sender)
}

// OutgoingSender is who this process's delivery would sign as, for a message sent on to another machine.
func (engine *Engine) OutgoingSender(ctx context.Context) Sender { return engine.sender(ctx) }
