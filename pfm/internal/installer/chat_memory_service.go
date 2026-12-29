package installer

import (
	"context"
	"fmt"

	"github.com/rezzminator/professor/pfm/internal/chatmemory"
	"github.com/rezzminator/professor/pfm/internal/servicemanager"
)

const chatMemoryUnitName = "pfm-chat-memory.service"

var chatMemoryService = stampedService{
	unit: chatMemoryUnitName, record: "chat-memory-service.sha256", word: "the chat memory service",
}

// liftChatMemory takes the limit off the chats running now: its service is gone, and a limit nobody reports
// kills without a word.
func (installer *engine) liftChatMemory(ctx context.Context) error {
	return installer.change("take the memory limit off the running chats", func() error {
		runner := commandRun{installer.options.Runner}
		uid, home := servicemanager.UID(), installer.options.Home
		if err := chatmemory.Lift(ctx, runner, installer.options.cgroups, uid, home); err != nil {
			return installer.fail(fmt.Errorf("take the memory limit off the running chats: %w", err))
		}
		return nil
	})
}

// liftForUninstall lifts the limit of the running chats, with or without a unit file: a limit outlives both.
func (installer *engine) liftForUninstall(ctx context.Context) error {
	if !installer.options.jobScheduler().stagesUnits() {
		return nil
	}
	if err := installer.liftChatMemory(ctx); err != nil {
		return fmt.Errorf("%w; the chats keep that limit until they end: run pfm uninstall again to lift it", err)
	}
	return nil
}

// dropChatMemory lifts the limit of a service going away. Its unit file stays until the lift works: it is what
// brings the next install back here.
func (installer *engine) dropChatMemory(ctx context.Context) bool {
	if err := installer.liftChatMemory(ctx); err != nil {
		installer.deferFailure(err)
		return false
	}
	installer.deferFailure(installer.removeServiceStamp(chatMemoryService))
	return true
}
