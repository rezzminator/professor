package index

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"syscall"

	"github.com/rezzminator/professor/pfm/internal/filelock"
	"github.com/rezzminator/professor/pfm/internal/sqlitedb"
	"github.com/rezzminator/professor/pfm/internal/store"
)

// parserGeneration names one engine's row parser. The index stores the newest
// generation that read every file, and only an older stored generation forces a
// full reparse: a chat's MCP server outlives an update by days, and two pfm
// builds that each demanded their own version would reparse every transcript in
// turn, forever.
type parserGeneration struct {
	key     string
	current int
	// retiredKey is the key pfm up to v0.103 compared for equality with
	// retiredParserVersion. It is left at that value, so those builds find
	// their own version and never start a full pass over newer rows. An engine
	// those builds never read has none.
	retiredKey string
}

const retiredParserVersion = "5"

var (
	claudeParser = parserGeneration{key: "claude_parser_generation", current: 6, retiredKey: "claude_parser_version"}
	codexParser  = parserGeneration{key: "codex_parser_generation", current: 5, retiredKey: "codex_parser_version"}
	ompParser    = parserGeneration{key: "omp_parser_generation", current: 1}
)

// state reports whether rows are older than this parser, and whether the
// generation still has to be stamped once a pass has read every file.
func (parser parserGeneration) state(ctx context.Context, database *store.Store) (stale, unstamped bool, err error) {
	stored, found, err := database.Meta(ctx, parser.key)
	if err != nil {
		return false, false, err
	}
	unstamped = !found
	if !found && parser.retiredKey != "" {
		if stored, _, err = database.Meta(ctx, parser.retiredKey); err != nil {
			return false, false, err
		}
	}
	generation, parseErr := strconv.Atoi(stored)
	stale = parseErr != nil || generation < parser.current
	return stale, unstamped || stale, nil
}

func (parser parserGeneration) stamp(ctx context.Context, database *store.Store) error {
	if err := database.SetMeta(ctx, parser.key, strconv.Itoa(parser.current)); err != nil || parser.retiredKey == "" {
		return err
	}
	return database.SetMeta(ctx, parser.retiredKey, retiredParserVersion)
}

// parserPass is what one sync pass owes its engine's parser: reparse every
// file, and stamp the generation once all of them were read.
type parserPass struct {
	reparse bool
	stamp   bool
	// older is a pass beside another process's reparse: the rows it read are an
	// older parser's, so it writes none of them back. A changed file is parsed
	// whole, never continued from its row.
	older bool
	lock  *os.File
}

// begin decides a pass, before the pass reads any row: rows read first could be
// an older parser's under a generation stamped since. A stale index is reparsed
// by one process at a time; every other pass meanwhile reads only what changed.
func (parser parserGeneration) begin(ctx context.Context, database *store.Store) (parserPass, error) {
	stale, unstamped, err := parser.state(ctx, database)
	if err != nil || !stale {
		return parserPass{stamp: unstamped}, err
	}
	if sqlitedb.InMemory(database.Path()) {
		return parserPass{reparse: true, stamp: true}, nil // no other process shares it
	}
	path := database.Path() + "." + parser.key + ".lock"
	lock, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_CLOEXEC, 0o600)
	if err != nil {
		return parserPass{}, fmt.Errorf("open reparse lock: %w", err)
	}
	if err := filelock.Try(lock); err != nil {
		closeErr := lock.Close()
		if errors.Is(err, filelock.ErrHeld) {
			return parserPass{older: true}, closeErr
		}
		return parserPass{}, errors.Join(fmt.Errorf("lock %s: %w", path, err), closeErr)
	}
	// The process that held the lock before this one may have finished the pass.
	if stale, unstamped, err = parser.state(ctx, database); err != nil {
		return parserPass{}, errors.Join(err, lock.Close())
	}
	return parserPass{reparse: stale, stamp: unstamped, lock: lock}, nil
}

// end releases the reparse lock.
func (pass parserPass) end() error {
	if pass.lock == nil {
		return nil
	}
	if err := pass.lock.Close(); err != nil {
		return fmt.Errorf("release reparse lock: %w", err)
	}
	return nil
}
