package link

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"sync"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/gitroot"
)

// ListTimeout bounds one link's answer to a listing, so a dead link never holds the others.
const ListTimeout = 15 * time.Second

// Outcome is one link's result of Each.
type Outcome[T any] struct {
	Link  string
	Value T
	Err   error
}

// Each runs call once per link, all at once, each under its own timeout on clk, and returns the
// outcomes in the links' order.
func Each[T any](ctx context.Context, clk clock.Clock, timeout time.Duration, links []Named,
	call func(ctx context.Context, name string, link config.Link) (T, error),
) []Outcome[T] {
	outcomes := make([]Outcome[T], len(links))
	var group sync.WaitGroup
	for index, named := range links {
		group.Add(1)
		go func() {
			defer group.Done()
			bounded, cancel := clock.WithTimeout(ctx, clk, timeout)
			defer cancel()
			value, err := call(bounded, named.Name, named.Link)
			outcomes[index] = Outcome[T]{Link: named.Name, Value: value, Err: err}
		}()
	}
	group.Wait()
	return outcomes
}

// Listing is one link's chat rows plus any warning its own listing printed.
type Listing struct {
	Chats  []Chat
	Stderr string
}

// ListChats asks link for its chats: every one with all, else those whose repo directory is named
// repoName. Each row's Machine is the link's name.
func (c *Client) ListChats(
	ctx context.Context,
	name string,
	link config.Link,
	all bool,
	repoName string,
) (Listing, error) {
	args := []string{"--repo", repoName}
	if all {
		args = []string{"--all"}
	}
	response, err := c.Call(ctx, name, link, VerbLs, args...)
	if err != nil {
		return Listing{}, err
	}
	for index := range response.Chats {
		chat := &response.Chats[index]
		chat.Machine = name
		if chat.Address != "" {
			chat.Address = Address{Link: name, Chat: chat.Address}.String()
		}
	}
	return Listing{Chats: response.Chats, Stderr: response.Stderr}, nil
}

// RepoName is the directory name of the repository holding dir, its main checkout for a worktree:
// how a plain listing matches a link's chats to this repo, the two machines' paths being unrelated.
func RepoName(dir string) string {
	return filepath.Base(gitroot.RepoRoot(dir))
}

// Failure is a link a listing could not read — unreachable, timed out or refusing — never "no chats".
type Failure struct {
	Machine string `json:"machine"`
	Error   string `json:"error"`
}

// WriteListingJSON is `pfm chat ls --json`: the listing's rows, each led by its machine, and its
// failures, as one JSON object on one line.
func WriteListingJSON(w io.Writer, rows []Chat, failures []Failure) error {
	type row struct {
		Machine string `json:"machine"`
		Chat
	}
	listing := struct {
		Chats    []row     `json:"chats"`
		Failures []Failure `json:"failures"`
	}{Chats: make([]row, 0, len(rows)), Failures: append([]Failure{}, failures...)}
	for index := range rows {
		listing.Chats = append(listing.Chats, row{Machine: rows[index].Machine, Chat: rows[index]})
	}
	encoded, err := json.Marshal(listing)
	if err != nil {
		return fmt.Errorf("encode the listing: %w", err)
	}
	_, err = fmt.Fprintf(w, "%s\n", encoded)
	return err
}
