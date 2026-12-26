// archive_kills.go: the killed chats `pfm archive` asks the kill manager for, less those a schedule wakes.

package main

import (
	"context"
	"fmt"
	"io"

	"github.com/rezzminator/professor/pfm/internal/archive"
	"github.com/rezzminator/professor/pfm/internal/kill"
)

// killStoreAdapter exposes the kill manager as the archive's killed-chat
// source. The manager stays the ONE writer of a kill (shared store plus
// carrier file); archive asks it questions and asks it to retire rows, and
// never writes that pair itself.
type killStoreAdapter struct {
	manager *kill.Manager
	// scheduled are the chats a schedule wakes: never archived, each named on kept.
	scheduled map[string]bool
	kept      io.Writer
}

func (adapter killStoreAdapter) Killed(
	ctx context.Context,
) ([]archive.KilledChat, error) {
	rows, err := adapter.manager.Killed(ctx)
	if err != nil {
		return nil, err
	}
	chats := make([]archive.KilledChat, 0, len(rows))
	for _, row := range rows {
		if adapter.scheduled[row.ID] {
			fmt.Fprintf(adapter.kept, "kept   %s: it has a schedule\n", row.ID)
			continue
		}
		chats = append(chats, archive.KilledChat{
			ID:     row.ID,
			Engine: row.Engine,
		})
	}
	return chats, nil
}

func (adapter killStoreAdapter) Unkill(ctx context.Context, id string) error {
	_, err := adapter.manager.Unkill(ctx, id)
	return err
}
