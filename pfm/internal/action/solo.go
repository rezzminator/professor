package action

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/filelock"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/obs"
)

// Solo closes every competing tmux host and stray Claude process for a
// transcript while preserving the requested live socket and its ttys.
func (executor *Executor) Solo(
	ctx context.Context,
	id string,
) (returnErr error) {
	trail := obs.NewTrail(ctx, "action", "multi")
	var kills soloKills
	// The cause names what this pass closed, never a fixed label: a pass that
	// found nothing says so, and an aborted pass reaches no state at all.
	defer func() {
		if returnErr == nil {
			trail.Reach("solo", kills.cause())
		}
		trail.End(returnErr)
	}()
	if id == "" {
		return nil
	}
	if err := os.MkdirAll(executor.sidDir, 0o700); err != nil {
		return fmt.Errorf("create solo lock directory: %w", err)
	}
	sum := sha256.Sum256([]byte(id))
	lockPath := filepath.Join(
		executor.sidDir,
		fmt.Sprintf(".solo-%x.lock", sum[:12]),
	)
	lockFile, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return fmt.Errorf("open solo lock: %w", err)
	}
	defer func() {
		if err := lockFile.Close(); err != nil {
			returnErr = errors.Join(returnErr, fmt.Errorf("close solo lock %s: %w", lockPath, err))
		}
	}()
	lockErr, waitErr := filelock.LockPolling(ctx, clock.Real, lockFile, 10*time.Millisecond)
	if lockErr != nil {
		return fmt.Errorf("lock solo operation: %w", lockErr)
	}
	if waitErr != nil {
		return waitErr
	}
	defer func() {
		if err := filelock.Unlock(lockFile); err != nil {
			returnErr = errors.Join(returnErr, fmt.Errorf("unlock solo lock %s: %w", lockPath, err))
		}
	}()

	entries, err := os.ReadDir(executor.sidDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read solo crumbs: %w", err)
	}
	paneCrumbs := make(map[string]int)
	for _, entry := range entries {
		socket, paneID, ok := gather.ParseCrumbName(entry.Name())
		if ok && paneID != "" {
			paneCrumbs[socket]++
		}
	}
	for _, entry := range entries {
		socket, paneID, ok := gather.ParseCrumbName(entry.Name())
		engineID, known := pfmengine.FromSocket(socket)
		if !ok || !known || engineID != pfmengine.Claude {
			continue
		}
		crumbPath := filepath.Join(executor.sidDir, entry.Name())
		content, err := os.ReadFile(crumbPath)
		if errors.Is(err, fs.ErrNotExist) {
			// Removed since the listing: nothing left to judge.
			continue
		}
		if err != nil {
			// Unread is not "another chat's": its crumb stays for a later pass.
			fmt.Fprintf(executor.stderr, "cc: solo — read crumb %s failed; leaving it: %v\n", crumbPath, err)
			continue
		}
		if !strings.HasSuffix(
			strings.TrimRight(string(content), "\r\n"),
			"/"+id+".jsonl",
		) {
			continue
		}
		panes, err := executor.tmux.ListPanes(ctx, socket)
		if errors.Is(err, gather.ErrServerGone) {
			// No server behind the socket: that chat ended, as an empty one did.
			panes, err = nil, nil
		}
		if err != nil {
			// A failed probe is not an empty server. The socket may still be
			// live but temporarily unreadable; leave its crumb so a later
			// pass does not mistake a working chat for an unowned one.
			fmt.Fprintf(
				executor.stderr,
				"cc: solo — pane probe on %s failed; leaving its crumb: %v\n",
				socket,
				err,
			)
			continue
		}
		if len(panes) == 0 {
			if err := removeFile(crumbPath); err != nil {
				return err
			}
			continue
		}
		if paneID != "" {
			if paneExists(panes, paneID) {
				fmt.Fprintf(
					executor.stderr,
					"cc: solo — closing duplicate of this chat on %s %s\n",
					socket,
					paneID,
				)
				kills.recordPane(ctx, "solo.kill_pane", executor.tmux.KillPane(ctx, socket, paneID), socket, paneID)
			}
		} else if paneCrumbs[socket] == 0 && len(panes) == 1 {
			fmt.Fprintf(
				executor.stderr,
				"cc: solo — closing duplicate of this chat on %s\n",
				socket,
			)
			kills.recordPane(ctx, "solo.kill_server", executor.tmux.KillServer(ctx, socket), socket, "")
		}
		if err := removeFile(crumbPath); err != nil {
			return err
		}
	}
	return nil
}

// soloKills counts what one Solo pass actually closed.
type soloKills struct{ panes int }

// recordPane logs one duplicate-pane (or duplicate-server) close through the
// observability logger, not only the stderr notice, and counts it when it landed.
func (kills *soloKills) recordPane(ctx context.Context, message string, err error, socket, paneID string) {
	if err != nil {
		obs.Logger(ctx).Warn(message+"_failed", "socket", socket, "pane", paneID, "err", err.Error())
		return
	}
	kills.panes++
	obs.Logger(ctx).Info(message, "socket", socket, "pane", paneID)
}

// cause is the transition cause the trail records for the pass.
func (kills soloKills) cause() string {
	if kills.panes == 0 {
		return "no duplicates"
	}
	return fmt.Sprintf("closed %d duplicate panes", kills.panes)
}

func removeFile(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove solo crumb %q: %w", path, err)
	}
	return nil
}

func paneExists(panes []ActionPane, paneID string) bool {
	for _, pane := range panes {
		if pane.PaneID == paneID {
			return true
		}
	}
	return false
}
