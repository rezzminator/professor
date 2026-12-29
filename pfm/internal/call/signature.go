package call

import (
	"context"
)

// OutgoingSender is who this process's delivery would sign as, for a message sent on to another machine.
func (engine *Engine) OutgoingSender(ctx context.Context) Sender { return engine.sender(ctx) }
