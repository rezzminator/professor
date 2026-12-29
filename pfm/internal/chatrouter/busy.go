package chatrouter

import "context"

// stateBusy is crosschat's state of a chat with a turn running.
const stateBusy = "busy"

// BusySessions is the session ids of the chats crosschat reads as busy. A
// listing that cannot be had is an error, never an empty set.
func (verbs Verbs) BusySessions(ctx context.Context) (map[string]struct{}, error) {
	server, err := verbs.connect(ctx)
	if err != nil {
		return nil, err
	}
	defer server.close()
	running, err := states(ctx, server)
	if err != nil {
		return nil, err
	}
	busy := map[string]struct{}{}
	for session, state := range running {
		if state == stateBusy {
			busy[session] = struct{}{}
		}
	}
	return busy, nil
}
