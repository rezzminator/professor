package index

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"

	"github.com/rezzminator/professor/pfm/internal/store"
)

// indexedRow returns path's row, an empty one when the index has none.
func indexedRow[T any](byPath map[string]*T, path string) (row *T, found bool) {
	if row, found = byPath[path]; found {
		return row, true
	}
	return new(T), false
}

// SyncClaude runs Claude's complete incremental transcript pass. It is
// exported only so the Claude capability package can implement Source
// without creating an import cycle back into cmd/pfm's composition root.
func SyncClaude(ctx context.Context, database *store.Store, roots []string, counters *Counters) (returnErr error) {
	// The rows are read beside the walk they are compared with.
	var existing []store.Transcript
	var existingErr error
	var reading sync.WaitGroup
	reading.Go(func() { existing, existingErr = database.Transcripts(ctx) })
	files, walkComplete, err := walkClaudeRoots(ctx, roots)
	reading.Wait()
	if err := cmp.Or(err, existingErr); err != nil {
		return err
	}
	files = newestCopies(files)
	files = prioritizeClaudeFiles(files, counters.options.PriorityCWD, existing, counters.options.PriorityOnly)
	counters.FilesSeen += len(files)

	parser, err := claudeParser.begin(ctx, database)
	if err != nil {
		return err
	}
	defer func() { returnErr = errors.Join(returnErr, parser.end()) }()
	forceFull := counters.options.Full || parser.reparse
	byPath := make(map[string]*store.Transcript, len(existing))
	for i := range existing {
		transcript := &existing[i]
		byPath[transcript.Path] = transcript
	}

	updates := make([]store.Transcript, 0)
	presentPaths := make(map[string]struct{}, len(files))
	presentIDs := make(map[string]struct{}, len(files))
	unreadable := 0
	for _, file := range files {
		presentPaths[file.Path] = struct{}{}
		presentIDs[file.ID] = struct{}{}
		previous, found := indexedRow(byPath, file.Path)
		if shouldSkip(file, found, previous.Size, previous.MTimeNS, forceFull) {
			counters.FilesSkipped++
			continue
		}
		start := int64(0)
		base := store.Transcript{}
		if shouldDelta(file, found, previous.Size, previous.ParsedOffset, forceFull) {
			start = previous.ParsedOffset
			base = *previous
			counters.DeltaParsed++
		} else {
			counters.FullParsed++
		}
		transcript, bytesRead, parseErr := parseClaudeTranscriptFile(ctx, file, start, base)
		counters.BytesRead += bytesRead
		if parseErr != nil {
			// Its prior row, if any, stays: the path is present, so no prune.
			warnUnreadable(ctx, "claude transcript", file.Path, parseErr)
			unreadable++
			continue
		}
		updates = append(updates, transcript)
	}

	deletes := make([]string, 0)
	if !counters.options.PriorityOnly && walkComplete {
		for i := range existing {
			transcript := &existing[i]
			_, pathPresent := presentPaths[transcript.Path]
			_, idPresent := presentIDs[transcript.UUID]
			if !pathPresent && !idPresent {
				deletes = append(deletes, transcript.UUID)
			}
		}
	}
	if err := writeTranscriptUpdates(ctx, database, updates); err != nil {
		return err
	}
	if err := deleteTranscripts(ctx, database, deletes); err != nil {
		return err
	}
	counters.Deleted += len(deletes)
	counters.RowsTouched += len(updates) + len(deletes)
	// A file this pass could not read keeps its old-parser row, so the
	// generation is stamped only once every file was read under it.
	if !counters.options.PriorityOnly && walkComplete && unreadable == 0 && parser.stamp {
		if err := claudeParser.stamp(ctx, database); err != nil {
			return err
		}
	}
	// This pass is where a continued-in handoff is recorded, so it is where
	// the chat's schedules follow it into the new session.
	database.CarryContinuedSchedules(ctx)
	return nil
}

// codexHomeRead is what one Codex home holds on disk.
type codexHomeRead struct {
	files        []diskFile
	walkComplete bool
	walkErr      error
	threads      []store.CodexThread
	stateErr     error
}

// SyncCodex runs Codex's complete rollout, state-store, and rename pass.
func SyncCodex(ctx context.Context, database *store.Store, roots []string, counters *Counters) (returnErr error) {
	if counters.options.PriorityOnly {
		return nil
	}
	// Every home's rollout walk and state store is read beside the rows they
	// are compared with.
	homes := make([]codexHomeRead, len(roots))
	var reading sync.WaitGroup
	for position, root := range roots {
		home := &homes[position]
		reading.Go(func() { home.files, home.walkComplete, home.walkErr = walkCodexRollouts(ctx, root) })
		reading.Go(func() { home.threads, home.stateErr = loadIndexedCodexThreads(ctx, database, root) })
	}
	existing, err := database.Rollouts(ctx)
	reading.Wait()
	files := make([]diskFile, 0)
	walkComplete := true
	for position := range homes {
		home := &homes[position]
		if home.walkErr != nil {
			return home.walkErr
		}
		walkComplete = walkComplete && home.walkComplete
		files = append(files, home.files...)
	}
	sort.Slice(files, func(left, right int) bool { return files[left].Path < files[right].Path })
	counters.FilesSeen += len(files)
	if err != nil {
		return err
	}
	parser, err := codexParser.begin(ctx, database)
	if err != nil {
		return err
	}
	defer func() { returnErr = errors.Join(returnErr, parser.end()) }()
	forceFull := counters.options.Full || parser.reparse
	byPath := make(map[string]*store.Rollout, len(existing))
	byID := make(map[string]*store.Rollout, len(existing))
	for i := range existing {
		rollout := &existing[i]
		byPath[rollout.Path] = rollout
		byID[rollout.ID] = rollout
	}

	updates := make([]store.Rollout, 0)
	presentPaths := make(map[string]struct{}, len(files))
	presentIDs := make(map[string]struct{}, len(files))
	unreadable := 0
	for _, file := range files {
		presentPaths[file.Path] = struct{}{}
		previous, found := indexedRow(byPath, file.Path)
		if shouldSkip(file, found, previous.Size, previous.MTimeNS, forceFull) {
			counters.FilesSkipped++
			presentIDs[previous.ID] = struct{}{}
			continue
		}
		start := int64(0)
		base := store.Rollout{}
		if shouldDelta(file, found, previous.Size, previous.ParsedOffset, forceFull) {
			start = previous.ParsedOffset
			base = *previous
			counters.DeltaParsed++
		} else {
			counters.FullParsed++
		}
		rollout, bytesRead, parseErr := parseCodexRolloutFile(ctx, file, start, base)
		counters.BytesRead += bytesRead
		if parseErr != nil {
			// Its prior row, if any, stays present and unpruned.
			warnUnreadable(ctx, "codex rollout", file.Path, parseErr)
			unreadable++
			if found {
				presentIDs[previous.ID] = struct{}{}
			}
			continue
		}
		updates = append(updates, rollout)
		presentIDs[rollout.ID] = struct{}{}
	}

	threads := make([]store.CodexThread, 0)
	stateComplete := true
	for position, root := range roots {
		found, readErr := homes[position].threads, homes[position].stateErr
		if readErr != nil {
			if ctx.Err() != nil {
				return readErr
			}
			// A state store it cannot read costs that home's reconcile only:
			// the rollouts still write, and no row it vouched for is pruned.
			warnUnreadable(ctx, "codex state", root, readErr)
			stateComplete = false
			continue
		}
		threads = append(threads, found...)
		updates = reconcileCodexState(found, root, updates, byID, presentIDs, counters)
	}
	deletes := make([]string, 0)
	for i := range existing {
		rollout := &existing[i]
		_, pathPresent := presentPaths[rollout.Path]
		_, idPresent := presentIDs[rollout.ID]
		if walkComplete && stateComplete && !pathPresent && !idPresent {
			deletes = append(deletes, rollout.ID)
		}
	}
	if err := writeRolloutUpdates(ctx, database, updates); err != nil {
		return err
	}
	if err := deleteRollouts(ctx, database, deletes); err != nil {
		return err
	}
	if err := database.ReconcileCodexLineageRoots(ctx); err != nil {
		return fmt.Errorf("reconcile Codex lineage roots: %w", err)
	}
	counters.Deleted += len(deletes)
	counters.RowsTouched += len(updates) + len(deletes)

	if counters.legacySingleCodexHome && len(roots) == 1 {
		err = reloadCxNames(ctx, database, roots[0], counters)
	} else {
		err = reloadCxNamesFromRoots(ctx, database, roots, counters)
	}
	if err != nil {
		return err
	}
	if err := reconcileCodexNames(ctx, database, threads, counters); err != nil {
		return err
	}
	if walkComplete && unreadable == 0 && parser.stamp {
		if err := codexParser.stamp(ctx, database); err != nil {
			return err
		}
	}
	return nil
}

// SyncOpenCode runs OpenCode's session-mirror pass. A pass whose stores are
// unchanged since the last mirror (openCodeStoreStamp) reads and writes
// nothing: the store's whole-table read is the costly part of a fleet scan.
func SyncOpenCode(ctx context.Context, database *store.Store, roots []string, counters *Counters) error {
	if counters.options.PriorityOnly {
		return nil
	}
	stamp, err := openCodeStoreStamp(roots)
	if err != nil {
		return err
	}
	if !counters.options.Full {
		previous, found, err := database.Meta(ctx, openCodeStoreStampKey)
		if err != nil {
			return err
		}
		if found && previous == stamp {
			return nil
		}
	}
	return syncOpenCodeMirror(ctx, database, roots, stamp, counters)
}
