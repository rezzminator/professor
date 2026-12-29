package chat

import (
	"context"
	"errors"
	"fmt"
	"os"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// NewCallEngine constructs the shared pane door and sender identity.
func NewCallEngine(runtime *config.Runtime) (*pfmcall.Engine, error) {
	dependencies := pfmcall.Dependencies{}
	if runtime != nil {
		dependencies.WarningWriter = os.Stderr
		for _, account := range runtime.Config.Accounts {
			if emoji := runtime.Config.EmojiFor(account.ID); emoji != "" && emoji != "·" {
				dependencies.AccountEmojis = append(dependencies.AccountEmojis, emoji)
			}
		}
	}
	dependencies.Names = NameResolver{Runtime: runtime}
	dependencies.CodexSeats = CodexSeats(runtime)
	return pfmcall.New(dependencies)
}

// CommsRecorder appends one message to the fleet store's comms ledger, which the picker's cosmos view draws.
func CommsRecorder(values paths.Values) func(context.Context, fleetdb.CommsEvent) error {
	return func(ctx context.Context, event fleetdb.CommsEvent) error {
		state := fleetdb.OpenSharedState(ctx, values)
		recordErr := state.RecordComms(ctx, event)
		closeErr := state.Close()
		if closeErr != nil {
			closeErr = fmt.Errorf("close shared state after comms event: %w", closeErr)
		}
		return errors.Join(recordErr, closeErr)
	}
}
