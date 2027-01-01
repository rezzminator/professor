// Package source is the status-line source daemon: one process per user that
// fetches what the status line draws (a repository's git counts), so every
// chat's render shares one fetch per source and key, and no render waits on one.
//
// Entry points: a Source is one registration (its name, TTL, timeout and
// Fetch); NewDaemon builds the Daemon that serves them, Server.Run serves it on the
// user's socket until it must leave; a render asks through Reader.Ask, which
// starts the daemon through a Starter where no service manager runs it.
//
// This file holds the names a service installs it under, the Source and the
// wire: one JSON Request line in, one JSON Answer line out. The other files:
//   - daemon.go: Daemon, the values in memory: leases, single-flight, the fetch cap, TTL, backoff, forgetting.
//   - server.go: Server, the socket, the single-instance lock and the reasons the daemon leaves.
//   - handover.go: Continue and Inherited, the socket passed to the installed build this process goes on as.
//   - reader.go: Reader, the asking side, told once when the daemon is down.
//   - starter.go: Managed, whether a service runs the daemon here, and Starter, its detached start where none does.
package source

import (
	"context"
	"encoding/json"
	"path/filepath"
	"time"

	"github.com/rezzminator/professor/pfm/internal/paths"
)

// The daemon's names: its `pfm internal` verb and the flag of a start no
// service made, its launchd label and its systemd user unit.
const (
	Verb         = "statusline-source"
	DetachedFlag = "detached"
	LaunchdLabel = "com.professor.pfm.statusline"
	SystemdUnit  = "pfm-statusline.service"
)

// Socket is the daemon's unix socket, mode 0600, in pfm's state directory.
func Socket(home string) string {
	return filepath.Join(filepath.Dir(paths.DefaultStateDB(home)), "statusline-source.sock")
}

// Source is one kind of value the daemon fetches. Registering one is adding it
// to the list NewDaemon is given.
type Source struct {
	Name string
	// TTL is how long a fetched value stands before a leased key is fetched again.
	TTL time.Duration
	// Timeout bounds one fetch; Fetch must return once its context ends.
	Timeout time.Duration
	// Command marks a configured command: at most commandCap of them run at once.
	Command bool
	// Fetch reads one key's value, anything encoding/json encodes. The daemon
	// prefixes its error with the source's name and says a timeout itself.
	Fetch func(ctx context.Context, key string) (any, error)
}

// Request is one line a render sends: it leases the key and asks its value.
type Request struct {
	Source string `json:"source"`
	Key    string `json:"key"`
}

// Answer is what the daemon holds for a key. Value is null until a fetch
// succeeded and keeps the last good one while Error says why the newest fetch
// failed; with neither, the first fetch is still running.
type Answer struct {
	Source string          `json:"source"`
	Key    string          `json:"key"`
	Value  json.RawMessage `json:"value"`
	Error  string          `json:"error"`
	// FetchedAt is when the newest fetch ended, GoodAt when the newest good one did.
	FetchedAt time.Time `json:"fetchedAt,omitzero"`
	GoodAt    time.Time `json:"goodAt,omitzero"`
	TookMs    int64     `json:"tookMs"`
	// Fails counts the failed fetches since the last good one.
	Fails int `json:"fails"`
	// RetryAt is the earliest next fetch: a TTL after a success, a backoff after a failure.
	RetryAt time.Time `json:"retryAt,omitzero"`
}

// Decode reads the value into target; false when no fetch has succeeded yet.
func (answer Answer) Decode(target any) (bool, error) {
	if len(answer.Value) == 0 || string(answer.Value) == "null" {
		return false, nil
	}
	return true, json.Unmarshal(answer.Value, target)
}
