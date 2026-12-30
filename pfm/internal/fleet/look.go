package fleet

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/gather"
	fleetindex "github.com/rezzminator/professor/pfm/internal/index"
	"github.com/rezzminator/professor/pfm/internal/store"
)

// pickedData loads id's own index rows — a Claude chat's continued-in chain, a
// Codex chat's lineage, the OpenCode mirror, the omp sessions — reread where their files changed,
// and what compose reads beside them. They are not enough when id or the chat
// it continued in is unindexed, a file is gone, or a transcript has a copy.
func (look *Look) pickedData(
	ctx context.Context, engine pfmengine.ID, id string,
) (data Data, loaded map[string]int, enough bool, err error) {
	loaded = map[string]int{}
	switch engine {
	case pfmengine.Claude:
		enough, err = look.pickedTranscripts(ctx, id, &data, loaded)
	case pfmengine.Codex:
		enough, err = look.pickedRollouts(ctx, id, &data)
	case pfmengine.OpenCode, pfmengine.OMP:
		var source fleetindex.Source
		if source, err = fleetindex.SourceFor(engine); err == nil {
			// Its sync reads nothing of a store or session file that is unchanged.
			err = source.Sync(ctx, look.database, look.env.Paths.Roots[engine], &fleetindex.Counters{})
		}
		enough = true
	}
	if err != nil || !enough {
		return data, loaded, false, err
	}
	var readErr [5]error
	data.OpenCodeSessions, readErr[0] = look.database.OpenCodeSessions(ctx)
	data.CxNames, readErr[1] = look.database.CxNames(ctx)
	data.Killed, readErr[2] = look.database.KilledChats(ctx)
	data.Spaces, readErr[3] = look.database.ChatSpaces(ctx)
	data.OMPSessions, readErr[4] = look.database.OMPSessions(ctx)
	return data, loaded, true, errors.Join(readErr[:]...)
}

func (look *Look) pickedTranscripts(
	ctx context.Context, id string, data *Data, loaded map[string]int,
) (enough bool, err error) {
	if err := loadChain(ctx, look.database, data, loaded, id); err != nil {
		return false, err
	}
	reread := false
	for index := range data.Transcripts {
		transcript := &data.Transcripts[index]
		if look.copied(transcript) {
			return false, nil
		}
		if unchanged(transcript.Path, transcript.Size, transcript.MTimeNS) {
			continue
		}
		if err := fleetindex.RefreshClaudeTranscript(ctx, look.database, *transcript); err != nil {
			return false, notGone(err)
		}
		reread = true
	}
	if reread {
		clear(loaded)
		data.Transcripts = nil
		if err := loadChain(ctx, look.database, data, loaded, id); err != nil {
			return false, err
		}
	}
	last := len(data.Transcripts) - 1
	if last < 0 {
		return false, nil
	}
	_, ended := loaded[data.Transcripts[last].ContinuedIn]
	return ended || data.Transcripts[last].ContinuedIn == "", nil
}

func (look *Look) pickedRollouts(ctx context.Context, id string, data *Data) (enough bool, err error) {
	if data.Rollouts, err = look.database.RolloutLineage(ctx, id); err != nil || len(data.Rollouts) == 0 {
		return false, err
	}
	for index := range data.Rollouts {
		rollout := &data.Rollouts[index]
		if unchanged(rollout.Path, rollout.Size, rollout.MTimeNS) {
			continue
		}
		if err := fleetindex.RefreshCodexLineage(ctx, look.database, id); err != nil {
			return false, notGone(err)
		}
		data.Rollouts, err = look.database.RolloutLineage(ctx, id)
		return err == nil, err
	}
	return true, nil
}

// notGone is err unless it says a file is gone, which only a full scan judges.
func notGone(err error) error {
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// unchanged reports whether path still is the file its index row was read from.
func unchanged(path string, size, mtimeNS int64) bool {
	info, err := os.Stat(path)
	return err == nil && info.Size() == size && info.ModTime().UnixNano() == mtimeNS
}

// copied reports whether transcript has a second file, in another project
// directory or account root: which one is the newest is the index's to say.
func (look *Look) copied(transcript *store.Transcript) bool {
	own, err := os.Stat(transcript.Path)
	if err != nil {
		return true
	}
	for _, root := range look.env.Paths.Roots[pfmengine.Claude] {
		files, err := filepath.Glob(filepath.Join(root, "*", transcript.UUID+".jsonl"))
		if err != nil {
			return true
		}
		for _, file := range files {
			if other, err := os.Stat(file); err != nil || !os.SameFile(own, other) {
				return true
			}
		}
	}
	return false
}

// pickedSeats probes only the seats id can sit in: a Claude chat's by the chain
// their recorded session leads to (one recording no session is kept), every seat of another engine, whose session
// may be any member of id's lineage. It loads each Claude seat's chain into data.
func (look *Look) pickedSeats(
	ctx context.Context, engine pfmengine.ID, id string, data *Data, loaded map[string]int,
) ([]gather.HerdrSeat, error) {
	durable, err := fleetdb.ReadSeats(ctx, look.env.Paths)
	if err != nil {
		return nil, fmt.Errorf("read durable seats: %w", err)
	}
	kept := durable[:0]
	for index := range durable {
		seat := durable[index]
		if pfmengine.ID(seat.Engine) != engine {
			continue
		}
		if engine == pfmengine.Claude && seat.SessionID != "" {
			if err := loadChain(ctx, look.database, data, loaded, seat.SessionID); err != nil {
				return nil, err
			}
			tail := seat.SessionID
			for seen := map[string]bool{}; !seen[tail]; {
				seen[tail] = true
				if position, found := loaded[tail]; found && data.Transcripts[position].ContinuedIn != "" {
					tail = data.Transcripts[position].ContinuedIn
				}
			}
			if tail != id && seat.SessionID != id {
				continue
			}
		}
		kept = append(kept, seat)
	}
	return probeSeats(ctx, look.env.Paths, kept, true), nil
}
