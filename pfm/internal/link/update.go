package link

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
)

// UpdateTimeout bounds one link's update: a fetch, a build and an install.
const UpdateTimeout = 20 * time.Minute

// shortCommit is how many hex digits of a commit a report line shows.
const shortCommit = 7

// Update asks link to move its Professor clone to commit, rebuild and reinstall.
func (c *Client) Update(ctx context.Context, name string, link config.Link, commit string) (UpdateResult, error) {
	response, err := c.Call(ctx, name, link, VerbUpdate, "--commit", commit)
	if err != nil {
		return UpdateResult{}, err
	}
	if response.Update == nil {
		return UpdateResult{}, &Error{Link: name, Kind: KindFailed, Detail: "the answer carries no update result"}
	}
	return *response.Update, nil
}

// UpdateLine is the one report line of a link's update.
func UpdateLine(name, commit string, result UpdateResult, err error) string {
	short := commit[:min(shortCommit, len(commit))]
	switch {
	case err != nil:
		return "link " + err.Error()
	case result.State == StateUpdated:
		return fmt.Sprintf("link %s: updated to %s", name, short)
	case result.State == StateDirty:
		return fmt.Sprintf("link %s: skipped, uncommitted changes (%d files)", name, result.Files)
	case result.State == StateUnpushed:
		return fmt.Sprintf("link %s: skipped, %s not pushed", name, short)
	}
	return fmt.Sprintf("link %s: failed (unknown update state %q)", name, result.State)
}

// UpdateAll updates every link of cfg to commit at once, printing one line per link in name order,
// and returns how many did not end updated.
func UpdateAll(
	ctx context.Context, clk clock.Clock, client *Client, cfg config.LinkConfig, commit string, out io.Writer,
) int {
	outcomes := Each(ctx, clk, UpdateTimeout, Sorted(cfg),
		func(ctx context.Context, name string, link config.Link) (UpdateResult, error) {
			return client.Update(ctx, name, link, commit)
		})
	notUpdated := 0
	for _, outcome := range outcomes {
		fmt.Fprintln(out, UpdateLine(outcome.Link, commit, outcome.Value, outcome.Err))
		if outcome.Err != nil || outcome.Value.State != StateUpdated {
			notUpdated++
		}
	}
	return notUpdated
}

// LocalCommit is the HEAD of the clone at repo.
func LocalCommit(ctx context.Context, runner deps.Runner, repo string) (string, error) {
	result, err := runner.Run(ctx, []string{gitCommand, "-C", repo, "rev-parse", "HEAD"}, deps.RunOptions{})
	if err != nil {
		return "", fmt.Errorf("git rev-parse HEAD in %s: %w", repo, err)
	}
	if result.ExitCode != 0 {
		return "", fmt.Errorf(
			"git rev-parse HEAD in %s exited %d: %s",
			repo,
			result.ExitCode,
			lastOutputLine(string(result.Stderr)),
		)
	}
	commit := lastOutputLine(string(result.Stdout))
	if !commitPattern.MatchString(commit) {
		return "", fmt.Errorf("git rev-parse HEAD in %s printed %q", repo, commit)
	}
	return commit, nil
}

// UpdateAfterInstall is the last step of a successful `pfm install --yes` in the clone at repo:
// every link of cfg moves to that clone's HEAD, one line each on stdout. A link that does not update
// is a warning on stderr, never a failed install: this machine's own install already succeeded.
func UpdateAfterInstall(
	ctx context.Context, clk clock.Clock, client *Client, cfg config.LinkConfig, repo string, stdout, stderr io.Writer,
) {
	if len(cfg.Links) == 0 {
		return
	}
	if repo == "" {
		fmt.Fprintln(
			stderr,
			"pfm install: links not updated: no Professor clone found (PFM_SOURCE_REPO, the working directory and the source-repo marker name none)",
		)
		return
	}
	commit, err := LocalCommit(ctx, client.Runner, repo)
	if err != nil {
		fmt.Fprintf(stderr, "pfm install: links not updated, this machine's commit is unknown: %v\n", err)
		return
	}
	if notUpdated := UpdateAll(ctx, clk, client, cfg, commit, stdout); notUpdated > 0 {
		fmt.Fprintf(
			stderr,
			"pfm install: %d of %d links not updated; this machine's install succeeded\n",
			notUpdated,
			len(cfg.Links),
		)
	}
}
